// develop: turn one raw frame into a photo, with the recipe David picked blind on the PC
// (camera-raw/PROMPT-for-camera-app-session.md, "b_single02" = #42). Plain C++, no libraries.
// Generic: the sensor's black level, lens shading and colour matrix come from its libcamera tuning
// file (tuning.h); size, stride, CFA order and model from <dir of in.raw>/info.txt (rawgrab writes it).
//
// Usage: develop <in.raw> <exposure ms> <analogue gain> <out.ppm> [wb]
//   in.raw: 16-bit big-endian words, value = word >> 6 (what rawgrab writes)
//   wb:     wall (patch on the right wall: the PC reference; only right for that scene)
//           grey (grey world, default) or R,B gains, e.g. 1.35,1.89
//   out:    1600 pixels wide binary PPM (P6), sensor orientation
// Build: g++ -O2 -std=c++17 -pthread develop.cpp -o develop
#include <algorithm>
#include <chrono>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <fstream>
#include <functional>
#include <string>
#include <thread>
#include <vector>

#include "tuning.h"

static int W, H, OW = 1600, OH;
static Calib cal;
static const float kTarget = 0.34f;  // display median luminance (recipe step 8)
static const float kWhite2 = 16.0f;  // Reinhard white = 4
static const float kFlarePct = 0.3f; // flare floor: 0.3rd percentile of luminance
static const float kSharpen = 0.35f, kSharpenSigma = 1.0f;

using Clock = std::chrono::steady_clock;
static Clock::time_point t0 = Clock::now();
static void lap(const char *what)
{
	auto now = Clock::now();
	fprintf(stderr, "develop: %-14s %5.0f ms\n", what, std::chrono::duration<double, std::milli>(now - t0).count());
	t0 = now;
}

// run f(y0, y1) over [0, n) rows in parallel
static void par(int n, const std::function<void(int, int)> &f)
{
	int nt = std::max(1u, std::thread::hardware_concurrency());
	std::vector<std::thread> ts;
	for (int i = 0; i < nt; i++)
		ts.emplace_back(f, n * i / nt, n * (i + 1) / nt);
	for (auto &t : ts)
		t.join();
}

static inline int reflect(int i, int n) // scipy 'reflect' / OpenCV REFLECT: d c b a | a b c d
{
	if (i < 0)
		i = -i - 1;
	if (i >= n)
		i = 2 * n - i - 1;
	return i;
}
static inline int reflect101(int i, int n) // OpenCV default border: d c b | a b c d
{
	if (i < 0)
		i = -i;
	if (i >= n)
		i = 2 * n - i - 2;
	return i;
}
static inline float lum(const float *p) { return 0.2126f * p[0] + 0.7152f * p[1] + 0.0722f * p[2]; }
static inline float srgbExact(float x)
{
	x = std::min(std::max(x, 0.0f), 1.0f);
	return x <= 0.0031308f ? 12.92f * x : 1.055f * std::pow(x, 1 / 2.4f) - 0.055f;
}
// pow per pixel is slow on the phone: table with linear interpolation (error < 1e-5)
static const int kSrgbN = 1 << 16;
static float srgbTab[kSrgbN + 1];
static struct SrgbInit {
	SrgbInit()
	{
		for (int i = 0; i <= kSrgbN; i++)
			srgbTab[i] = srgbExact((float)i / kSrgbN);
	}
} srgbInit;
static inline float srgb(float x)
{
	x = std::min(std::max(x, 0.0f), 1.0f) * kSrgbN;
	int i = std::min((int)x, kSrgbN - 1);
	return srgbTab[i] + (srgbTab[i + 1] - srgbTab[i]) * (x - i);
}
static float percentile(std::vector<float> v, float pct) // numpy default (linear)
{
	double pos = pct / 100.0 * (v.size() - 1);
	size_t lo = (size_t)pos;
	std::nth_element(v.begin(), v.begin() + lo, v.end());
	float a = v[lo];
	if (lo + 1 >= v.size())
		return a;
	float b = *std::min_element(v.begin() + lo + 1, v.end());
	return a + (b - a) * (float)(pos - lo);
}

// 1D Gaussian kernel the way OpenCV builds it for float images (ksize = round(sigma*8+1)|1)
static std::vector<float> gauss(float sigma)
{
	int k = ((int)std::lround(sigma * 8 + 1)) | 1;
	std::vector<float> g(k);
	double s = 0;
	for (int i = 0; i < k; i++) {
		double x = i - (k - 1) / 2.0;
		g[i] = std::exp(-x * x / (2 * sigma * sigma));
		s += g[i];
	}
	for (auto &v : g)
		v /= s;
	return g;
}
// separable Gaussian blur of a c-channel image, REFLECT_101 border
static void blur(const float *in, float *out, int w, int h, int c, float sigma)
{
	auto g = gauss(sigma);
	int r = g.size() / 2;
	std::vector<float> tmp((size_t)w * h * c);
	par(h, [&](int y0, int y1) {
		for (int y = y0; y < y1; y++)
			for (int x = 0; x < w; x++)
				for (int ch = 0; ch < c; ch++) {
					float s = 0;
					for (int i = -r; i <= r; i++)
						s += g[i + r] * in[((size_t)y * w + reflect101(x + i, w)) * c + ch];
					tmp[((size_t)y * w + x) * c + ch] = s;
				}
	});
	par(h, [&](int y0, int y1) {
		for (int y = y0; y < y1; y++)
			for (int x = 0; x < w; x++)
				for (int ch = 0; ch < c; ch++) {
					float s = 0;
					for (int i = -r; i <= r; i++)
						s += g[i + r] * tmp[((size_t)reflect101(y + i, h) * w + x) * c + ch];
					out[((size_t)y * w + x) * c + ch] = s;
				}
	});
}

// OpenCV INTER_AREA for a downscale: per output index, the source indices and their coverage weights
struct Tap {
	int i;
	float w;
};
static std::vector<std::vector<Tap>> areaTaps(int src, int dst)
{
	double scale = (double)src / dst;
	std::vector<std::vector<Tap>> t(dst);
	for (int d = 0; d < dst; d++) {
		double a = d * scale, b = a + scale;
		for (int s = (int)std::floor(a); s < std::min<double>(std::ceil(b), src); s++) {
			double cov = std::min<double>(b, s + 1) - std::max<double>(a, s);
			if (cov > 1e-9)
				t[d].push_back({ s, (float)(cov / scale) });
		}
	}
	return t;
}

// white balance gains (G = 1): "wall" = median of a patch on the right-hand wall, "grey" = grey world
static void measureWB(const float *rgb, int w, int h, const std::string &mode, float *wb)
{
	int ya = 0, yb = h, xa = 0, xb = w;
	if (mode == "wall")
		ya = (int)(0.25 * h), yb = (int)(0.55 * h), xa = (int)(0.82 * w), xb = (int)(0.95 * w);
	std::vector<float> ch[3];
	double sum[3] = { 0, 0, 0 };
	for (int y = ya; y < yb; y++)
		for (int x = xa; x < xb; x++)
			for (int k = 0; k < 3; k++) {
				float v = rgb[((size_t)y * w + x) * 3 + k];
				if (mode == "wall")
					ch[k].push_back(v);
				else
					sum[k] += v;
			}
	float m[3];
	for (int k = 0; k < 3; k++)
		m[k] = mode == "wall" ? percentile(std::move(ch[k]), 50) : (float)sum[k];
	wb[0] = m[1] / m[0], wb[1] = 1, wb[2] = m[1] / m[2];
}

int main(int argc, char **argv)
{
	if (argc < 5) {
		fprintf(stderr, "usage: develop <in.raw> <exposure ms> <gain> <out.ppm> [wall|grey|R,B]\n");
		return 2;
	}
	float expMs = atof(argv[2]), gain = atof(argv[3]);
	std::string wbMode = argc > 5 ? argv[5] : "grey";

	// ---- load ----
	std::string inPath = argv[1], dir = inPath.substr(0, inPath.rfind('/') + 1), model, fmt;
	int stride = 0;
	{
		std::ifstream info(dir + "info.txt");
		for (std::string k; info >> k;) {
			if (k == "model") info >> model;
			else if (k == "width") info >> W;
			else if (k == "height") info >> H;
			else if (k == "stride") info >> stride;
			else if (k == "format") info >> fmt;
		}
	}
	if (!W || !H || stride < W * 2 || !loadCalib(model, bayerOrder(fmt), cal)) {
		fprintf(stderr, "develop: bad or missing %sinfo.txt\n", dir.c_str());
		return 1;
	}
	OH = (int)std::lround((double)OW * H / W);
	std::vector<uint16_t> raw((size_t)W * H);
	{
		FILE *f = fopen(argv[1], "rb");
		std::vector<uint16_t> row(stride / 2);
		for (int y = 0; y < H; y++) {
			if (!f || fread(row.data(), 1, stride, f) != (size_t)stride) {
				perror(argv[1]);
				return 1;
			}
			memcpy(&raw[(size_t)y * W], row.data(), (size_t)W * 2);
		}
		fclose(f);
	}
	for (auto &v : raw)
		v = (uint16_t)((v >> 8 | v << 8) >> 6); // big-endian, top 10 bits
	lap("load");

	// ---- 1. black level, normalise by exposure ----
	const float *blk = cal.black;
	std::vector<float> cfa((size_t)W * H);
	std::vector<uint8_t> sat((size_t)W * H);
	float norm = 1.0f / (expMs * gain);
	par(H, [&](int y0, int y1) {
		for (int y = y0; y < y1; y++)
			for (int x = 0; x < W; x++) {
				size_t i = (size_t)y * W + x;
				cfa[i] = (raw[i] - blk[(y & 1) * 2 + (x & 1)]) * norm;
				sat[i] = raw[i] >= 1020;
			}
	});

	// ---- 2. saturation mask: 2x2 cell max, dilate 3x3, blur 1.5, bilinear up to full res ----
	const int HW = W / 2, HH = H / 2;
	std::vector<float> m0((size_t)HW * HH), m1((size_t)HW * HH), mask((size_t)W * H);
	for (int y = 0; y < HH; y++)
		for (int x = 0; x < HW; x++) {
			size_t i = (size_t)2 * y * W + 2 * x;
			m0[(size_t)y * HW + x] = (sat[i] | sat[i + 1] | sat[i + W] | sat[i + W + 1]) ? 1.f : 0.f;
		}
	for (int y = 0; y < HH; y++)
		for (int x = 0; x < HW; x++) {
			float v = 0;
			for (int dy = -1; dy <= 1; dy++)
				for (int dx = -1; dx <= 1; dx++) {
					int yy = y + dy, xx = x + dx;
					if (yy >= 0 && yy < HH && xx >= 0 && xx < HW)
						v = std::max(v, m0[(size_t)yy * HW + xx]);
				}
			m1[(size_t)y * HW + x] = v;
		}
	blur(m1.data(), m0.data(), HW, HH, 1, 1.5f); // m0 = half-res mask (used for the preview pass too)
	par(H, [&](int y0, int y1) {
		for (int y = y0; y < y1; y++) {
			float sy = std::max(0.f, (y + 0.5f) * 0.5f - 0.5f);
			int ya = std::min((int)sy, HH - 1), yb = std::min(ya + 1, HH - 1);
			float fy = sy - ya;
			for (int x = 0; x < W; x++) {
				float sx = std::max(0.f, (x + 0.5f) * 0.5f - 0.5f);
				int xa = std::min((int)sx, HW - 1), xb = std::min(xa + 1, HW - 1);
				float fx = sx - xa;
				float a = m0[(size_t)ya * HW + xa] * (1 - fx) + m0[(size_t)ya * HW + xb] * fx;
				float b = m0[(size_t)yb * HW + xa] * (1 - fx) + m0[(size_t)yb * HW + xb] * fx;
				mask[(size_t)y * W + x] = a * (1 - fy) + b * fy;
			}
		}
	});
	lap("black+mask");

	// ---- 3. lens shading: bilinear in the 17x17 table at pixel centres, then clamp >= 0 ----
	par(H, [&](int y0, int y1) {
		for (int y = y0; y < y1; y++) {
			for (int x = 0; x < W; x++) {
				float g = lscGain(cal.lsc[(y & 1) * 2 + (x & 1)], (x + 0.5f) / W, (y + 0.5f) / H);
				size_t i = (size_t)y * W + x;
				cfa[i] = std::max(0.f, cfa[i] * g);
			}
		}
	});
	lap("lens shading");

	// ---- 4. demosaic: Malvar-He-Cutler 2004 (as colour_demosaicing, reflect border) ----
	std::vector<float> rgb((size_t)W * H * 3);
	par(H, [&](int y0, int y1) {
		for (int y = y0; y < y1; y++)
			for (int x = 0; x < W; x++) {
				auto P = [&](int dy, int dx) { return cfa[(size_t)reflect(y + dy, H) * W + reflect(x + dx, W)]; };
				float c = P(0, 0);
				// cross for G at R/B; "horizontal" kernel (4s left/right), its transpose, and the diagonal one
				auto gAtRB = [&] { return (4 * c + 2 * (P(-1, 0) + P(1, 0) + P(0, -1) + P(0, 1)) -
							   (P(-2, 0) + P(2, 0) + P(0, -2) + P(0, 2))) / 8; };
				auto horiz = [&] { return (5 * c + 4 * (P(0, -1) + P(0, 1)) - (P(0, -2) + P(0, 2)) -
							   (P(-1, -1) + P(-1, 1) + P(1, -1) + P(1, 1)) + 0.5f * (P(-2, 0) + P(2, 0))) / 8; };
				auto vert = [&] { return (5 * c + 4 * (P(-1, 0) + P(1, 0)) - (P(-2, 0) + P(2, 0)) -
							  (P(-1, -1) + P(-1, 1) + P(1, -1) + P(1, 1)) + 0.5f * (P(0, -2) + P(0, 2))) / 8; };
				auto diag = [&] { return (6 * c + 2 * (P(-1, -1) + P(-1, 1) + P(1, -1) + P(1, 1)) -
							  1.5f * (P(-2, 0) + P(2, 0) + P(0, -2) + P(0, 2))) / 8; };
				float r, g, b;
				int pos = (y & 1) * 2 + (x & 1);
				char col = cal.colour[pos];
				if (col == 'B') { b = c; g = gAtRB(); r = diag(); }
				else if (col == 'R') { r = c; g = gAtRB(); b = diag(); }
				else if (cal.colour[pos ^ 1] == 'B') { g = c; b = horiz(); r = vert(); } // Gb: blue row
				else { g = c; r = horiz(); b = vert(); }                                  // Gr: red row
				float *o = &rgb[((size_t)y * W + x) * 3];
				o[0] = r, o[1] = g, o[2] = b;
			}
	});
	cfa = {};
	lap("demosaic");

	// ---- 5. white balance + neutral highlights ----
	float wb[3] = { 1, 1, 1 };
	if (wbMode == "wall" || wbMode == "grey") {
		measureWB(rgb.data(), W, H, wbMode, wb);
	} else if (sscanf(wbMode.c_str(), "%f,%f", &wb[0], &wb[2]) != 2) {
		fprintf(stderr, "bad wb\n");
		return 2;
	}
	fprintf(stderr, "develop: wb %s = %.4f 1 %.4f\n", wbMode.c_str(), wb[0], wb[2]);
	// ---- 6. colour matrix ----
	std::vector<float> L((size_t)W * H);
	par(H, [&](int y0, int y1) {
		for (int y = y0; y < y1; y++)
			for (int x = 0; x < W; x++) {
				size_t i = (size_t)y * W + x;
				float *p = &rgb[i * 3];
				float v[3] = { p[0] * wb[0], p[1], p[2] * wb[2] };
				float mx = std::max({ v[0], v[1], v[2] }), m = mask[i];
				for (int k = 0; k < 3; k++)
					v[k] = v[k] * (1 - m) + mx * m;
				for (int k = 0; k < 3; k++)
					p[k] = cal.ccm[k][0] * v[0] + cal.ccm[k][1] * v[1] + cal.ccm[k][2] * v[2];
				L[i] = lum(p);
			}
	});
	mask = {};
	lap("wb+ccm");

	// ---- 7. flare floor ----
	float floor_ = percentile(std::move(L), kFlarePct);
	par(H, [&](int y0, int y1) {
		for (size_t i = (size_t)y0 * W * 3; i < (size_t)y1 * W * 3; i++)
			rgb[i] = std::max(0.f, rgb[i] - floor_);
	});
	lap("flare");

	// ---- 8. exposure: k so that the display median luminance = kTarget (bisection on a
	// superpixel preview, same steps as above; k-independent part computed once) ----
	// superpixel preview (black, LSC, 2x2 cell -> RGB, no interpolation), before WB
	std::vector<float> sp((size_t)HW * HH * 3);
	par(HH, [&](int y0, int y1) {
		for (int y = y0; y < y1; y++)
			for (int x = 0; x < HW; x++) {
				float v4[4];
				for (int k = 0; k < 4; k++) {
					int yy = 2 * y + (k >> 1), xx = 2 * x + (k & 1);
					float g = lscGain(cal.lsc[k], (xx + 0.5f) / W, (yy + 0.5f) / H);
					v4[k] = std::max(0.f, (raw[(size_t)yy * W + xx] - blk[k]) * norm * g);
				}
				float *p = &sp[((size_t)y * HW + x) * 3];
				p[0] = v4[cal.posR], p[1] = 0.5f * (v4[cal.posG1] + v4[cal.posG2]), p[2] = v4[cal.posB];
			}
	});
	// the reference measures WB again on the preview (same mode)
	float swb[3] = { wb[0], 1, wb[2] };
	if (wbMode == "wall" || wbMode == "grey")
		measureWB(sp.data(), HW, HH, wbMode, swb);
	// starting point as the reference: 0.16 / median luminance of the WB'd preview
	std::vector<float> sl((size_t)HW * HH);
	for (size_t i = 0; i < sl.size(); i++) {
		float p[3] = { sp[i * 3] * swb[0], sp[i * 3 + 1], sp[i * 3 + 2] * swb[2] };
		sl[i] = lum(p);
	}
	float base = 0.16f / std::max(percentile(std::move(sl), 50), 1e-6f);
	// k-independent part of the pipeline on the preview: highlights, CCM, flare floor
	std::vector<float> pv((size_t)HW * HH * 3);
	{
		std::vector<float> pl((size_t)HW * HH);
		for (size_t i = 0; i < pl.size(); i++) {
			float v[3] = { sp[i * 3] * swb[0], sp[i * 3 + 1], sp[i * 3 + 2] * swb[2] };
			float mx = std::max({ v[0], v[1], v[2] }), m = m0[i];
			for (int k = 0; k < 3; k++)
				v[k] = v[k] * (1 - m) + mx * m;
			float *p = &pv[i * 3];
			for (int k = 0; k < 3; k++)
				p[k] = cal.ccm[k][0] * v[0] + cal.ccm[k][1] * v[1] + cal.ccm[k][2] * v[2];
			pl[i] = lum(p);
		}
		float pf = percentile(std::move(pl), kFlarePct);
		for (auto &v : pv)
			v = std::max(0.f, v - pf);
	}
	auto toneDisp = [](const float *in, float k, float *out) { // k, Reinhard on luminance, clip, sRGB
		float x[3] = { std::max(0.f, in[0] * k), std::max(0.f, in[1] * k), std::max(0.f, in[2] * k) };
		float l = lum(x) + 1e-6f;
		float s = (l * (1 + l / kWhite2) / (1 + l)) / l;
		for (int c = 0; c < 3; c++)
			out[c] = srgb(std::min(1.f, x[c] * s));
	};
	// every 2nd preview pixel in each direction is plenty for a median (4x faster)
	const int QW = HW / 2, QH = HH / 2;
	auto medianAt = [&](float k) {
		std::vector<float> d((size_t)QW * QH);
		par(QH, [&](int y0, int y1) {
			for (int y = y0; y < y1; y++)
				for (int x = 0; x < QW; x++) {
					float o[3];
					toneDisp(&pv[((size_t)2 * y * HW + 2 * x) * 3], k, o);
					d[(size_t)y * QW + x] = lum(o);
				}
		});
		return percentile(std::move(d), 50);
	};
	float lo = -4, hi = 6;
	for (int i = 0; i < 14; i++) {
		float mid = (lo + hi) / 2;
		if (medianAt(base * std::exp2(mid)) < kTarget)
			lo = mid;
		else
			hi = mid;
	}
	float k = base * std::exp2((lo + hi) / 2);
	fprintf(stderr, "develop: exposure k %.6f\n", k);
	lap("exposure");

	// ---- 9-10. tone + sRGB at full res ----
	par(H, [&](int y0, int y1) {
		for (size_t i = (size_t)y0 * W; i < (size_t)y1 * W; i++)
			toneDisp(&rgb[i * 3], k, &rgb[i * 3]);
	});
	lap("tone");

	// ---- 11. area resize to 1600x1200, unsharp mask ----
	auto tx = areaTaps(W, OW), ty = areaTaps(H, OH);
	std::vector<float> tmp((size_t)OW * H * 3), out((size_t)OW * OH * 3), bl(out.size());
	par(H, [&](int y0, int y1) {
		for (int y = y0; y < y1; y++)
			for (int x = 0; x < OW; x++)
				for (int c = 0; c < 3; c++) {
					float s = 0;
					for (auto &t : tx[x])
						s += t.w * rgb[((size_t)y * W + t.i) * 3 + c];
					tmp[((size_t)y * OW + x) * 3 + c] = s;
				}
	});
	par(OH, [&](int y0, int y1) {
		for (int y = y0; y < y1; y++)
			for (int x = 0; x < OW; x++)
				for (int c = 0; c < 3; c++) {
					float s = 0;
					for (auto &t : ty[y])
						s += t.w * tmp[((size_t)t.i * OW + x) * 3 + c];
					out[((size_t)y * OW + x) * 3 + c] = std::min(1.f, std::max(0.f, s));
				}
	});
	blur(out.data(), bl.data(), OW, OH, 3, kSharpenSigma);
	std::vector<uint8_t> px(out.size());
	for (size_t i = 0; i < out.size(); i++) {
		float v = std::min(1.f, std::max(0.f, out[i] + kSharpen * (out[i] - bl[i])));
		px[i] = (uint8_t)(v * 255 + 0.5f);
	}
	lap("resize+sharpen");

	FILE *f = fopen(argv[4], "wb");
	if (!f) {
		perror(argv[4]);
		return 1;
	}
	fprintf(f, "P6\n%d %d\n255\n", OW, OH);
	fwrite(px.data(), 1, px.size(), f);
	fclose(f);
	return 0;
}
