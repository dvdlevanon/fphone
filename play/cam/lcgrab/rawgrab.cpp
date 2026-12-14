// rawgrab: save untouched sensor frames (raw Bayer, no ISP processing) through libcamera,
// at fixed manual exposure/gain settings, a burst of frames per setting.
// Usage: rawgrab <camera 1..> <outdir> <frames per setting> <exp_us:gain> [<exp_us:gain> ...]
// Writes <outdir>/NN-<exp>us-g<gain>-<k>.raw (stride*height bytes, 10-bit Bayer = 16-bit BIG-endian
// per pixel, value in the top bits: v = byteswap16(w) >> 6; verified on the data), <outdir>/index.csv
// with the settings the sensor actually used, and <outdir>/info.txt (model, width, height, stride,
// format) for develop. Generic: format = the camera's 10-bit Bayer raw format, size = the largest.
// Build (on the phone): g++ -O2 -std=c++17 rawgrab.cpp -o rawgrab $(pkg-config --cflags --libs libcamera)
#include <libcamera/libcamera.h>

#include <sys/mman.h>
#include <unistd.h>

#include <cmath>
#include <condition_variable>
#include <cstdio>
#include <iostream>
#include <map>
#include <mutex>
#include <string>
#include <vector>

using namespace libcamera;

struct Setting {
	int expUs;
	float gain;
};

static std::shared_ptr<Camera> cam;
static std::map<const FrameBuffer *, std::pair<uint8_t *, size_t>> maps;
static std::vector<Setting> settings;
static std::string outdir;
static unsigned perSetting, cur, saved, stride, width, height;
static bool skipped; // first frame that "matches" a new setting was really taken with the old one
static FILE *idx;
static std::mutex mu;
static std::condition_variable cv;
static bool finished;

static void setControls(Request *req, const Setting &s)
{
	ControlList &c = req->controls();
	c.set(controls::AeEnable, false);
	c.set(controls::ExposureTimeMode, controls::ExposureTimeModeManual);
	c.set(controls::AnalogueGainMode, controls::AnalogueGainModeManual);
	c.set(controls::ExposureTime, s.expUs);
	c.set(controls::AnalogueGain, s.gain);
	int64_t fd = std::max<int64_t>(33333, s.expUs + 3000);
	c.set(controls::FrameDurationLimits, Span<const int64_t, 2>({ fd, fd }));
}

static void done(Request *req)
{
	if (req->status() == Request::RequestCancelled)
		return;
	FrameBuffer *fb = req->buffers().begin()->second;
	const ControlList &md = req->metadata();
	auto e = md.get(controls::ExposureTime);
	auto g = md.get(controls::AnalogueGain);
	if (cur < settings.size() && e && g) {
		const Setting &s = settings[cur];
		// the sensor applies new settings a few frames late: save only frames that match
		bool match = std::abs(*e - s.expUs) <= std::max(100, s.expUs / 20) &&
			     std::abs(*g - s.gain) <= s.gain * 0.05f;
		// metadata is optimistic by one frame (seen in every bracket): drop the first match
		if (match && !skipped) {
			skipped = true;
			match = false;
		}
		if (match) {
			char name[128];
			snprintf(name, sizeof(name), "%02u-%dus-g%.2f-%u.raw", cur + 1, s.expUs, s.gain, saved + 1);
			FILE *f = fopen((outdir + "/" + name).c_str(), "wb");
			auto &[p, len] = maps[fb];
			fwrite(p, 1, (size_t)stride * height, f);
			fclose(f);
			fprintf(idx, "%s,%d,%.3f,%llu\n", name, *e, *g, (unsigned long long)fb->metadata().timestamp);
			fflush(idx);
			std::cerr << "saved " << name << "\n";
			if (++saved == perSetting) {
				saved = 0;
				skipped = false;
				cur++;
			}
		}
	}
	if (cur >= settings.size()) {
		std::lock_guard<std::mutex> l(mu);
		finished = true;
		cv.notify_one();
		return;
	}
	req->reuse(Request::ReuseBuffers);
	setControls(req, settings[cur]);
	cam->queueRequest(req);
}

int main(int argc, char **argv)
{
	if (argc < 5) {
		std::cerr << "usage: rawgrab <camera 1..> <outdir> <frames per setting> <exp_us:gain>...\n";
		return 2;
	}
	unsigned ci = atoi(argv[1]);
	outdir = argv[2];
	perSetting = atoi(argv[3]);
	for (int i = 4; i < argc; i++) {
		Setting s;
		if (sscanf(argv[i], "%d:%f", &s.expUs, &s.gain) != 2)
			return 2;
		settings.push_back(s);
	}

	auto cm = std::make_unique<CameraManager>();
	if (cm->start() || ci < 1 || ci > cm->cameras().size()) {
		std::cerr << "no such camera\n";
		return 1;
	}
	cam = cm->cameras()[ci - 1];
	cam->acquire();

	auto cfg = cam->generateConfiguration({ StreamRole::Raw });
	StreamConfiguration &sc = cfg->at(0);
	for (const PixelFormat &f : sc.formats().pixelformats()) {
		std::string n = f.toString();
		if (n.size() == 7 && n[0] == 'S' && n.substr(5) == "10") {
			sc.pixelFormat = f;
			break;
		}
	}
	for (const Size &z : sc.formats().sizes(sc.pixelFormat))
		if (z.width * z.height > sc.size.width * sc.size.height)
			sc.size = z;
	sc.bufferCount = 4;
	if (cfg->validate() == CameraConfiguration::Invalid || cam->configure(cfg.get())) {
		std::cerr << "configure failed\n";
		return 1;
	}
	width = sc.size.width;
	height = sc.size.height;
	stride = sc.stride;
	std::cerr << "rawgrab: " << sc.toString() << " stride " << stride << "\n";

	idx = fopen((outdir + "/index.csv").c_str(), "w");
	if (!idx) {
		perror(outdir.c_str());
		return 1;
	}
	fprintf(idx, "# camera %s, %ux%u %s (uint16 BIG-endian, value = word >> 6), stride %u bytes\n",
		cam->id().c_str(), width, height, sc.pixelFormat.toString().c_str(), stride);
	fprintf(idx, "file,exposure_us,analogue_gain,timestamp_ns\n");
	{
		FILE *inf = fopen((outdir + "/info.txt").c_str(), "w");
		fprintf(inf, "model %s\nwidth %u\nheight %u\nstride %u\nformat %s\n",
			std::string(cam->properties().get(properties::Model).value_or("unknown")).c_str(), width, height, stride,
			sc.pixelFormat.toString().c_str());
		fclose(inf);
	}

	FrameBufferAllocator alloc(cam);
	if (alloc.allocate(sc.stream()) < 0)
		return 1;
	std::vector<std::unique_ptr<Request>> reqs;
	for (auto &buf : alloc.buffers(sc.stream())) {
		auto &pl = buf->planes()[0];
		void *m = mmap(nullptr, pl.offset + pl.length, PROT_READ, MAP_SHARED, pl.fd.get(), 0);
		if (m == MAP_FAILED) {
			perror("mmap");
			return 1;
		}
		maps[buf.get()] = { static_cast<uint8_t *>(m) + pl.offset, pl.length };
		auto req = cam->createRequest();
		req->addBuffer(sc.stream(), buf.get());
		setControls(req.get(), settings[0]);
		reqs.push_back(std::move(req));
	}
	cam->requestCompleted.connect(done);
	cam->start();
	for (auto &r : reqs)
		cam->queueRequest(r.get());

	std::unique_lock<std::mutex> l(mu);
	cv.wait_for(l, std::chrono::seconds(120), [] { return finished; });
	bool ok = finished;
	l.unlock();
	cam->stop();
	fclose(idx);
	cam->requestCompleted.disconnect(done);
	reqs.clear();
	alloc.free(sc.stream());
	cam->release();
	cam.reset(); // before the CameraManager goes away
	std::cerr << (ok ? "rawgrab: done\n" : "rawgrab: timed out (settings never matched?)\n");
	return ok ? 0 : 1;
}
