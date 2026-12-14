// livegrab: live view with the photo recipe, on the CPU. Raw frames (ISP bypassed) at the camera's
// smallest raw size at least 1280 wide (a binned mode); each frame: black level, lens shading, 2x2 superpixel (816x612), white
// balance (grey world), neutral highlights, colour matrix, flare floor, exposure k (display median
// luminance 0.34, found on a subsample), Reinhard on luminance, sRGB, bilinear to <w>x<h> BGRX.
// Our own auto exposure drives the sensor (exposure time first, then analogue gain).
// Generic: black level, lens shading and colour matrix from the sensor's libcamera tuning file (tuning.h);
// raw format, sizes, gain range, rotation and location from libcamera.
//
// Usage: livegrab <camera 1..> <out w> <out h>
// Writes frames to stdout: 40-byte header (u32 magic 'LIVE', w, h, stride, u64 timestamp ns,
// u32 exposure us, u32 gain*1000, u32 processing us, u32 0) then h*stride bytes BGRX.
// First record: magic 'INFO', w = mounting rotation (degrees, properties::Rotation), h = location
// (0 front, 1 back, 2 external), no payload.
// Build: g++ -O2 -std=c++17 -pthread livegrab.cpp -o livegrab $(pkg-config --cflags --libs libcamera)
#include <libcamera/libcamera.h>

#include <sys/mman.h>
#include <unistd.h>

#include <algorithm>
#include <atomic>
#include <cstring>
#include <chrono>
#include <cmath>
#include <cstdio>
#include <functional>
#include <iostream>
#include <map>
#include <mutex>
#include <thread>
#include <vector>

#include "tuning.h"

using namespace libcamera;

static int RW, RH, SW, SH;
static Calib cal;
static const float kTarget = 0.34f, kWhite2 = 16.0f, kFlarePct = 0.3f;
static const int kMaxExpUs = 66000; // longest exposure before raising gain (15 fps)
static float kMaxGain = 8.0f; // from the camera's AnalogueGain range

static std::shared_ptr<Camera> cam;
static std::map<const FrameBuffer *, uint8_t *> maps;
static unsigned rawStride, outW, outH;
static std::vector<float> lscMap;   // [SH*SW*4] gain per superpixel per CFA site
static std::vector<float> sp;       // [SH*SW*3] linear RGB working image
static std::vector<uint8_t> spSat;  // [SH*SW]
static std::vector<uint8_t> out;    // outH*outW*4
static float srgbTab[4097];
// auto exposure state
static int expUs = 33000;
static float gain = 1.0f;
static unsigned frameNo, lastAeFrame;
// smoothed rendering parameters (log domain for k)
static float kLog = NAN, wbR = NAN, wbB = NAN;

// parallel for over [0, n) in small chunks: the RK3399 has 2 fast + 4 slow cores, so an even
// split would leave the fast ones idle
static void par(int n, const std::function<void(int, int)> &f)
{
	static const int nt = std::max(1u, std::thread::hardware_concurrency());
	const int chunk = std::max(1, n / (nt * 8));
	std::atomic<int> next{ 0 };
	auto work = [&] {
		for (int a; (a = next.fetch_add(chunk)) < n;)
			f(a, std::min(n, a + chunk));
	};
	std::vector<std::thread> ts;
	for (int i = 1; i < nt; i++)
		ts.emplace_back(work);
	work();
	for (auto &t : ts)
		t.join();
}
static inline float lum(const float *p) { return 0.2126f * p[0] + 0.7152f * p[1] + 0.0722f * p[2]; }
static inline float srgb(float x)
{
	x = std::min(std::max(x, 0.0f), 1.0f) * 4096;
	int i = std::min((int)x, 4095);
	return srgbTab[i] + (srgbTab[i + 1] - srgbTab[i]) * (x - i);
}
static float pct(std::vector<float> &v, float p)
{
	size_t i = std::min(v.size() - 1, (size_t)(p / 100.0 * (v.size() - 1)));
	std::nth_element(v.begin(), v.begin() + i, v.end());
	return v[i];
}
static inline void tone(const float *in, float k, float *o)
{
	float x[3] = { std::max(0.f, in[0] * k), std::max(0.f, in[1] * k), std::max(0.f, in[2] * k) };
	float l = lum(x) + 1e-6f;
	float s = (1 + l / kWhite2) / (1 + l);
	for (int c = 0; c < 3; c++)
		o[c] = srgb(std::min(1.f, x[c] * s));
}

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

static void setAE(Request *req)
{
	ControlList &c = req->controls();
	c.set(controls::AeEnable, false);
	c.set(controls::ExposureTimeMode, controls::ExposureTimeModeManual);
	c.set(controls::AnalogueGainMode, controls::AnalogueGainModeManual);
	c.set(controls::ExposureTime, expUs);
	c.set(controls::AnalogueGain, gain);
	int64_t fd = std::max<int64_t>(33333, expUs + 3000);
	c.set(controls::FrameDurationLimits, Span<const int64_t, 2>({ fd, fd }));
}

static void process(const uint8_t *raw, int frameExpUs, float frameGain, uint64_t ts)
{
	auto t0 = std::chrono::steady_clock::now();
	std::vector<double> st;
	auto mark = [&] { st.push_back(std::chrono::duration<double, std::milli>(std::chrono::steady_clock::now() - t0).count()); };
	const float *blk = cal.black;
	// camera buffers are uncached: one sequential copy, then work on cached RAM
	static std::vector<uint8_t> rawCopy((size_t)rawStride * RH);
	memcpy(rawCopy.data(), raw, rawCopy.size());
	raw = rawCopy.data();
	float norm = 1.0f / (frameExpUs / 1000.0f * frameGain);

	// 1. raw -> superpixel RGB (black, LSC), saturation flags, raw highlight statistic for AE
	std::vector<unsigned> hist(1024);
	std::mutex hm;
	par(SH, [&](int y0, int y1) {
		std::vector<unsigned> h(1024);
		for (int y = y0; y < y1; y++) {
			const uint8_t *r0 = raw + (size_t)(2 * y) * rawStride, *r1 = r0 + rawStride;
			for (int x = 0; x < SW; x++) {
				auto rd = [](const uint8_t *p) { return (unsigned)((p[0] << 8 | p[1]) >> 6); };
				unsigned v[4] = { rd(r0 + 4 * x), rd(r0 + 4 * x + 2), rd(r1 + 4 * x), rd(r1 + 4 * x + 2) };
				size_t i = (size_t)y * SW + x;
				const float *g = &lscMap[i * 4];
				float f[4];
				unsigned mx = 0;
				for (int k = 0; k < 4; k++) {
					f[k] = std::max(0.f, (v[k] - blk[k]) * norm * g[k]);
					mx = std::max(mx, v[k]);
				}
				h[mx]++;
				spSat[i] = mx >= 1020;
				float *p = &sp[i * 3];
				p[0] = f[cal.posR], p[1] = 0.5f * (f[cal.posG1] + f[cal.posG2]), p[2] = f[cal.posB];
			}
		}
		std::lock_guard<std::mutex> l(hm);
		for (int i = 0; i < 1024; i++)
			hist[i] += h[i];
	});

	mark();
	// 2. white balance: grey world on this frame, smoothed over time
	double s[3] = { 0, 0, 0 };
	for (size_t i = 0; i < (size_t)SW * SH; i += 7)
		for (int c = 0; c < 3; c++)
			s[c] += sp[i * 3 + c];
	float r = s[1] / std::max(s[0], 1e-9), b = s[1] / std::max(s[2], 1e-9);
	wbR = std::isnan(wbR) ? r : wbR * 0.8f + r * 0.2f;
	wbB = std::isnan(wbB) ? b : wbB * 0.8f + b * 0.2f;

	mark();
	// 3. WB, neutral highlights (hard mask; the photo blurs it), colour matrix
	std::vector<float> L(((size_t)SW * SH + 3) / 4);
	par(SH, [&](int y0, int y1) {
		for (size_t i = (size_t)y0 * SW; i < (size_t)y1 * SW; i++) {
			float *p = &sp[i * 3];
			float v[3] = { p[0] * wbR, p[1], p[2] * wbB };
			if (spSat[i])
				v[0] = v[1] = v[2] = std::max({ v[0], v[1], v[2] });
			for (int k = 0; k < 3; k++)
				p[k] = cal.ccm[k][0] * v[0] + cal.ccm[k][1] * v[1] + cal.ccm[k][2] * v[2];
			if ((i & 3) == 0)
				L[i / 4] = lum(p);
		}
	});
	mark();
	// 4. flare floor (0.3rd percentile of luminance, on every 4th pixel)
	float fl = pct(L, kFlarePct);
	mark();
	// 5. exposure k: bisection so the display median luminance = kTarget (on every 16th pixel)
	std::vector<float> pre, sub;
	for (size_t i = 0; i < (size_t)SW * SH; i += 37) {
		const float *p = &sp[i * 3];
		for (int c = 0; c < 3; c++)
			pre.push_back(std::max(0.f, p[c] - fl));
	}
	sub.resize(pre.size() / 3);
	auto medianAt = [&](float k) {
		for (size_t n = 0; n < sub.size(); n++) {
			float o[3];
			tone(&pre[n * 3], k, o);
			sub[n] = lum(o);
		}
		return pct(sub, 50);
	};
	float lo = -12, hi = 12;
	int iters = 16;
	if (!std::isnan(kLog))
		lo = kLog - 2, hi = kLog + 2, iters = 11;
	for (int it = 0; it < iters; it++) {
		float mid = (lo + hi) / 2;
		if (medianAt(std::exp2(mid)) < kTarget)
			lo = mid;
		else
			hi = mid;
	}
	float kl = (lo + hi) / 2;
	kLog = std::isnan(kLog) ? kl : kLog * 0.7f + kl * 0.3f;
	float k = std::exp2(kLog);

	mark();
	// 6. tone at superpixel resolution (BGRX bytes), then bilinear scale to outW x outH
	static std::vector<uint8_t> spOut((size_t)SW * SH * 4);
	par(SH, [&](int y0, int y1) {
		for (size_t i = (size_t)y0 * SW; i < (size_t)y1 * SW; i++) {
			const float *p = &sp[i * 3];
			float q[3] = { std::max(0.f, p[0] - fl), std::max(0.f, p[1] - fl), std::max(0.f, p[2] - fl) }, d[3];
			tone(q, k, d);
			uint8_t *o = &spOut[i * 4];
			o[0] = (uint8_t)(d[2] * 255 + 0.5f), o[1] = (uint8_t)(d[1] * 255 + 0.5f), o[2] = (uint8_t)(d[0] * 255 + 0.5f), o[3] = 0;
		}
	});
	par(outH, [&](int y0, int y1) {
		for (int y = y0; y < y1; y++) {
			int sy = std::max(0, (int)(((y + 0.5f) * SH / outH - 0.5f) * 256));
			int ya = std::min(sy >> 8, SH - 1), yb = std::min(ya + 1, SH - 1), fy = sy & 255;
			const uint8_t *ra = &spOut[(size_t)ya * SW * 4], *rb = &spOut[(size_t)yb * SW * 4];
			uint8_t *o = &out[(size_t)y * outW * 4];
			for (unsigned x = 0; x < outW; x++) {
				int sx = std::max(0, (int)(((x + 0.5f) * SW / outW - 0.5f) * 256));
				int xa = std::min(sx >> 8, SW - 1), xb = std::min(xa + 1, SW - 1), fx = sx & 255;
				for (int c = 0; c < 3; c++) {
					int a = ra[xa * 4 + c] * (256 - fx) + ra[xb * 4 + c] * fx;
					int b = rb[xa * 4 + c] * (256 - fx) + rb[xb * 4 + c] * fx;
					o[4 * x + c] = (uint8_t)((a * (256 - fy) + b * fy + 32768) >> 16);
				}
				o[4 * x + 3] = 0;
			}
		}
	});
	mark();
	// 7. auto exposure for the next frames: put the 99.5th percentile of raw (max of the 2x2 cell)
	// at ~85% of white, so only small highlights clip. Exposure time first, then gain.
	// The sensor applies settings ~2 frames late: adjust every 3rd frame.
	if (frameNo - lastAeFrame >= 3) {
		lastAeFrame = frameNo;
		size_t total = (size_t)SW * SH, acc = 0;
		int p995 = 1023;
		for (int i = 1023; i >= 0; i--) {
			acc += hist[i];
			if (acc >= total / 200) {
				p995 = i;
				break;
			}
		}
		float blackAvg = (blk[0] + blk[1] + blk[2] + blk[3]) / 4;
		float want = 0.85f * (1023 - blackAvg), have = std::max(1.f, p995 - blackAvg);
		float ratio = p995 >= 1020 ? 0.6f : std::clamp(want / have, 0.5f, 2.0f);
		ratio = std::sqrt(ratio); // damped
		float e = frameExpUs * frameGain * ratio; // total exposure in us*gain
		if (std::fabs(ratio - 1) > 0.03f) {
			expUs = (int)std::clamp(e, 100.f, (float)kMaxExpUs);
			gain = std::clamp(e / expUs, 1.0f, kMaxGain);
		}
	}

	uint32_t dt = std::chrono::duration_cast<std::chrono::microseconds>(std::chrono::steady_clock::now() - t0).count();
	uint32_t hdr[10] = { 0x4556494c, outW, outH, outW * 4, (uint32_t)ts, (uint32_t)(ts >> 32),
			     (uint32_t)frameExpUs, (uint32_t)(frameGain * 1000), dt, 0 };
	if (!writeAll(hdr, sizeof(hdr)) || !writeAll(out.data(), out.size()))
		_exit(0);
	if (frameNo % 30 == 0) {
		fprintf(stderr, "livegrab: stages ms");
		for (double v : st)
			fprintf(stderr, " %.1f", v);
		fprintf(stderr, "\n");
	}
	if (frameNo % 30 == 0)
		fprintf(stderr, "livegrab: exp %.1f ms  gain %.2f  k %.4f  wb %.2f %.2f  flare %.4f  proc %.1f ms\n",
			frameExpUs / 1000.0, frameGain, k, wbR, wbB, fl, dt / 1000.0);
}

static void done(Request *req)
{
	if (req->status() == Request::RequestCancelled)
		return;
	FrameBuffer *fb = req->buffers().begin()->second;
	const ControlList &md = req->metadata();
	auto e = md.get(controls::ExposureTime);
	auto g = md.get(controls::AnalogueGain);
	frameNo++;
	process(maps[fb], e ? *e : expUs, g ? *g : gain, fb->metadata().timestamp);
	req->reuse(Request::ReuseBuffers);
	setAE(req);
	cam->queueRequest(req);
}

int main(int argc, char **argv)
{
	if (argc < 4) {
		std::cerr << "usage: livegrab <camera 1..> <out w> <out h>\n";
		return 2;
	}
	unsigned ci = atoi(argv[1]);
	outW = atoi(argv[2]);
	outH = atoi(argv[3]);
	for (int i = 0; i <= 4096; i++) {
		float x = i / 4096.f;
		srgbTab[i] = x <= 0.0031308f ? 12.92f * x : 1.055f * std::pow(x, 1 / 2.4f) - 0.055f;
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
	for (const PixelFormat &f : sc.formats().pixelformats()) { // the 10-bit Bayer format
		std::string n = f.toString();
		if (n.size() == 7 && n[0] == 'S' && n.substr(5) == "10") {
			sc.pixelFormat = f;
			break;
		}
	}
	Size best;
	for (const Size &z : sc.formats().sizes(sc.pixelFormat)) // smallest at least 1280 wide
		if (z.width >= 1280 && (best.isNull() || z.width * z.height < best.width * best.height))
			best = z;
	if (!best.isNull())
		sc.size = best;
	sc.bufferCount = 4;
	if (cfg->validate() == CameraConfiguration::Invalid || cam->configure(cfg.get())) {
		std::cerr << "configure failed: " << sc.toString() << "\n";
		return 1;
	}
	rawStride = sc.stride;
	RW = sc.size.width & ~1, RH = sc.size.height & ~1, SW = RW / 2, SH = RH / 2;
	std::string model(cam->properties().get(properties::Model).value_or("unknown"));
	if (!loadCalib(model, bayerOrder(sc.pixelFormat.toString()), cal)) {
		std::cerr << "livegrab: not a Bayer raw format: " << sc.toString() << "\n";
		return 1;
	}
	if (auto it = cam->controls().find(&controls::AnalogueGain); it != cam->controls().end())
		kMaxGain = it->second.max().get<float>();
	{
		uint32_t rot = cam->properties().get(properties::Rotation).value_or(0);
		uint32_t loc = cam->properties().get(properties::Location).value_or(2);
		uint32_t hdr[10] = { 0x4f464e49, rot, loc, 0, 0, 0, 0, 0, 0, 0 };
		writeAll(hdr, sizeof(hdr));
		std::cerr << "livegrab: " << model << " rotation " << rot << " location " << loc << " max gain " << kMaxGain << "\n";
	}
	// lens shading gain per superpixel and CFA site (same table, same normalised coordinates)
	lscMap.resize((size_t)SW * SH * 4);
	for (int y = 0; y < SH; y++)
		for (int x = 0; x < SW; x++)
			for (int k = 0; k < 4; k++) {
				int yy = 2 * y + (k >> 1), xx = 2 * x + (k & 1);
				lscMap[((size_t)y * SW + x) * 4 + k] = lscGain(cal.lsc[k], (xx + 0.5f) / RW, (yy + 0.5f) / RH);
			}
	sp.resize((size_t)SW * SH * 3);
	spSat.resize((size_t)SW * SH);
	out.resize((size_t)outW * outH * 4);
	std::cerr << "livegrab: " << sc.toString() << " stride " << rawStride << " -> " << outW << "x" << outH << "\n";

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
		maps[buf.get()] = static_cast<uint8_t *>(m) + pl.offset;
		auto req = cam->createRequest();
		req->addBuffer(sc.stream(), buf.get());
		setAE(req.get());
		reqs.push_back(std::move(req));
	}
	cam->requestCompleted.connect(done);
	cam->start();
	for (auto &r : reqs)
		cam->queueRequest(r.get());
	pause(); // frames are handled on libcamera's thread; we exit when stdout closes
	return 0;
}
