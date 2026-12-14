// lcgrab: run a camera through libcamera (ISP hardware + libcamera's algorithms, driven by the
// sensor's tuning file) and write NV12 frames to stdout. Generic: knows no sensor.
//
// Two streams: a viewfinder (<width>x<height>) and a full-resolution still stream. A still frame is
// captured only when a line "s" arrives on stdin: the next request also gets a still buffer.
// Each frame on stdout: 24-byte header (u32 magic, u32 width, u32 height, u32 stride, u64 timestamp ns)
// then stride*height Y bytes and stride*height/2 interleaved UV bytes.
// Magic 'LCGR' = viewfinder frame, 'STIL' = full-resolution still, 'INFO' = first record (see main).
//
// Usage: lcgrab <camera index 1..> <width> <height> [ev [max frame ms]]
// Tuning files are found by libcamera (LIBCAMERA_IPA_CONFIG_PATH=<dir> looks in <dir>/rkisp1/<sensor>.yaml).
// Build (on the phone): g++ -O2 -std=c++17 -pthread lcgrab.cpp -o lcgrab $(pkg-config --cflags --libs libcamera)
#include <libcamera/libcamera.h>

#include <sys/mman.h>
#include <unistd.h>

#include <atomic>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <iostream>
#include <map>
#include <memory>
#include <mutex>
#include <string>
#include <vector>

using namespace libcamera;

static std::shared_ptr<Camera> cam;
static Stream *vfStream, *stillStream;
static std::map<const FrameBuffer *, std::vector<std::pair<uint8_t *, size_t>>> maps;
static std::map<Request *, FrameBuffer *> vfBufOf;
static std::vector<FrameBuffer *> freeStill;
static std::mutex mu, outMu;
static std::atomic<bool> wantStill{ false };
static unsigned nframes;

static bool writeAll(const void *p, size_t n)
{
	auto *b = static_cast<const uint8_t *>(p);
	while (n) {
		ssize_t w = write(1, b, n);
		if (w <= 0)
			return false;
		b += w;
		n -= w;
	}
	return true;
}

static void writeFrame(uint32_t magic, const StreamConfiguration &sc, FrameBuffer *fb)
{
	std::lock_guard<std::mutex> l(outMu);
	uint32_t hdr[4] = { magic, sc.size.width, sc.size.height, sc.stride };
	uint64_t ts = fb->metadata().timestamp;
	bool ok = writeAll(hdr, sizeof(hdr)) && writeAll(&ts, sizeof(ts));
	for (auto &[p, len] : maps[fb]) // NV12: one plane (Y then UV) or two
		ok = ok && writeAll(p, len);
	if (!ok)
		_exit(0); // reader went away
}

static void done(Request *req)
{
	if (req->status() == Request::RequestCancelled)
		return;
	const ControlList &md = req->metadata();
	if (nframes++ % 30 == 0) {
		auto e = md.get(controls::ExposureTime);
		auto g = md.get(controls::AnalogueGain);
		auto ct = md.get(controls::ColourTemperature);
		fprintf(stderr, "lcgrab: exp %.1f ms  again %.2f  %u K\n",
			e ? *e / 1000.0 : -1, g ? *g : -1, ct ? *ct : 0);
	}
	for (auto &[stream, fb] : req->buffers()) {
		if (stream == vfStream) {
			writeFrame(0x5247434c, stream->configuration(), fb);
		} else {
			writeFrame(0x4c495453, stream->configuration(), fb);
			fprintf(stderr, "lcgrab: still %ux%u\n", stream->configuration().size.width,
				stream->configuration().size.height);
			std::lock_guard<std::mutex> l(mu);
			freeStill.push_back(fb);
		}
	}
	FrameBuffer *vf = vfBufOf[req];
	req->reuse();
	req->addBuffer(vfStream, vf);
	if (wantStill.load()) {
		std::lock_guard<std::mutex> l(mu);
		if (!freeStill.empty()) {
			req->addBuffer(stillStream, freeStill.back());
			freeStill.pop_back();
			wantStill = false;
		}
	}
	cam->queueRequest(req);
}

static bool mapBuffers(FrameBufferAllocator &alloc, Stream *s)
{
	for (auto &buf : alloc.buffers(s))
		for (auto &pl : buf->planes()) {
			size_t mapLen = pl.offset + pl.length;
			void *m = mmap(nullptr, mapLen, PROT_READ, MAP_SHARED, pl.fd.get(), 0);
			if (m == MAP_FAILED) {
				perror("mmap");
				return false;
			}
			maps[buf.get()].push_back({ static_cast<uint8_t *>(m) + pl.offset, pl.length });
		}
	return true;
}

int main(int argc, char **argv)
{
	if (argc < 4) {
		std::cerr << "usage: lcgrab <camera 1..> <width> <height> [ev [max frame ms]]\n";
		return 2;
	}
	unsigned idx = atoi(argv[1]);
	auto cm = std::make_unique<CameraManager>();
	if (cm->start() || idx < 1 || idx > cm->cameras().size()) {
		std::cerr << "no such camera\n";
		return 1;
	}
	cam = cm->cameras()[idx - 1];
	cam->acquire();
	std::cerr << "lcgrab: camera " << cam->id() << "\n";

	auto cfg = cam->generateConfiguration({ StreamRole::StillCapture, StreamRole::Viewfinder });
	// still first: rkisp1 gives the first stream the main path (full sensor size), the second the self path
	StreamConfiguration &sc = cfg->at(0), &vc = cfg->at(1);
	vc.pixelFormat = formats::NV12;
	vc.size = { (unsigned)atoi(argv[2]), (unsigned)atoi(argv[3]) };
	vc.bufferCount = 4;
	sc.pixelFormat = formats::NV12;
	sc.bufferCount = 2;
	// stills at the largest size this camera offers (libcamera's default may be a binned mode)
	for (const Size &s : sc.formats().sizes(formats::NV12))
		if (s.width * s.height > sc.size.width * sc.size.height)
			sc.size = s;
	if (cfg->validate() == CameraConfiguration::Invalid || cam->configure(cfg.get())) {
		std::cerr << "configure failed\n";
		return 1;
	}
	vfStream = vc.stream();
	stillStream = sc.stream();
	std::cerr << "lcgrab: viewfinder " << vc.toString() << ", still " << sc.toString() << "\n";

	// First record: 'INFO' with w = mounting rotation (degrees, libcamera properties::Rotation),
	// h = location (0 front, 1 back, 2 external), no payload.
	{
		uint32_t rot = cam->properties().get(properties::Rotation).value_or(0);
		uint32_t loc = cam->properties().get(properties::Location).value_or(2);
		uint32_t hdr[4] = { 0x4f464e49, rot, loc, 0 };
		uint64_t ts = 0;
		writeAll(hdr, sizeof(hdr));
		writeAll(&ts, sizeof(ts));
		std::cerr << "lcgrab: rotation " << rot << " location " << loc << "\n";
	}

	FrameBufferAllocator alloc(cam);
	if (alloc.allocate(vfStream) < 0 || alloc.allocate(stillStream) < 0)
		return 1;
	if (!mapBuffers(alloc, vfStream) || !mapBuffers(alloc, stillStream))
		return 1;
	for (auto &b : alloc.buffers(stillStream))
		freeStill.push_back(b.get());

	std::vector<std::unique_ptr<Request>> reqs;
	for (auto &buf : alloc.buffers(vfStream)) {
		auto req = cam->createRequest();
		req->addBuffer(vfStream, buf.get());
		vfBufOf[req.get()] = buf.get();
		reqs.push_back(std::move(req));
	}

	// Optional, a generic app choice (not sensor tuning): exposure bias, and allowing longer frames
	// in the dark (down to 1000/<max frame ms> fps).
	ControlList ctrls(controls::controls);
	float ev = argc > 4 ? atof(argv[4]) : 0.0f;
	int64_t maxUs = (argc > 5 ? atoi(argv[5]) : 66) * 1000;
	ctrls.set(controls::ExposureValue, ev);
	ctrls.set(controls::FrameDurationLimits, Span<const int64_t, 2>({ 33333, maxUs }));

	cam->requestCompleted.connect(done);
	cam->start(&ctrls);
	for (auto &r : reqs)
		cam->queueRequest(r.get());

	// stdin: "s" = take a still with the next request; EOF = parent went away
	std::string line;
	while (std::getline(std::cin, line))
		if (!line.empty() && line[0] == 's')
			wantStill = true;
	_exit(0);
}
