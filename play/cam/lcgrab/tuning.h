// tuning.h: the sensor knowledge the recipe needs, read from the same per-sensor tuning file libcamera
// uses (<dir>/rkisp1/<model>.yaml). No sensor constants in code.
//
// Reads (standard libcamera rkisp1 keys only):
//   BlackLevelCorrection  R Gr Gb B          16-bit units; absent -> 4096 (libcamera's own default)
//   LensShadingCorrection sets[ct, r gr gb b] 17x17 gains, 1024 = 1.0; the set nearest 5000 K
//   Ccm                   ccms[ct, ccm]      3x3 on white-balanced linear RGB; absent -> identity
// Search order: $LIBCAMERA_IPA_CONFIG_PATH (colon-separated), /etc/libcamera/ipa, /usr/share/libcamera/ipa.
// Only enough YAML for these keys: lists of numbers in [ ], scalars after "key:".
#pragma once

#include <cctype>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <fstream>
#include <sstream>
#include <string>
#include <vector>

struct Calib {
	std::string path;
	char colour[4];          // CFA colour at position p = (y & 1) * 2 + (x & 1): 'R', 'G' or 'B'
	int posR, posB, posG1, posG2;
	float black[4];          // per CFA position, 10-bit units
	std::vector<float> lsc[4]; // per CFA position, 17x17, 1024 = 1.0
	int lscCt = 0;
	float ccm[3][3] = { { 1, 0, 0 }, { 0, 1, 0 }, { 0, 0, 1 } };
	int ccmCt = 0;
	bool hasBlack = false, hasLsc = false, hasCcm = false;
};

namespace tuning_detail {

// position of "key:" at a word boundary in s[from, to), or npos
inline size_t findKey(const std::string &s, const std::string &key, size_t from = 0, size_t to = std::string::npos)
{
	to = std::min(to, s.size());
	for (size_t i = s.find(key + ":", from); i != std::string::npos && i < to; i = s.find(key + ":", i + 1)) {
		char p = i ? s[i - 1] : ' ';
		if (!(std::isalnum((unsigned char)p) || p == '_'))
			return i;
	}
	return std::string::npos;
}

// numbers after "key:" (a [ ] list, or one scalar)
inline std::vector<double> numbers(const std::string &s, size_t keyPos)
{
	std::vector<double> v;
	size_t i = s.find(':', keyPos) + 1;
	while (i < s.size() && (s[i] == ' ' || s[i] == '\t'))
		i++;
	if (i < s.size() && s[i] == '[') {
		size_t e = s.find(']', i);
		std::string body = s.substr(i + 1, e - i - 1);
		for (char &c : body)
			if (c == ',')
				c = ' ';
		std::istringstream in(body);
		double d;
		while (in >> d)
			v.push_back(d);
	} else {
		char *end;
		double d = strtod(s.c_str() + i, &end);
		if (end != s.c_str() + i)
			v.push_back(d);
	}
	return v;
}

// text of the algorithm block "  - <name>:" up to the next algorithm
inline std::string block(const std::string &s, const std::string &name)
{
	size_t a = s.find("\n  - " + name + ":");
	if (a == std::string::npos)
		return "";
	size_t b = s.find("\n  - ", a + 1);
	return s.substr(a, b == std::string::npos ? std::string::npos : b - a);
}

// sets in a block: each starts at "- ct:"; returns [start, end) ranges
inline std::vector<std::pair<size_t, size_t>> sets(const std::string &b)
{
	std::vector<std::pair<size_t, size_t>> r;
	for (size_t i = b.find("- ct:"); i != std::string::npos;) {
		size_t n = b.find("- ct:", i + 1);
		r.push_back({ i, n == std::string::npos ? b.size() : n });
		i = n;
	}
	return r;
}

} // namespace tuning_detail

inline std::string findTuningFile(const std::string &model)
{
	std::vector<std::string> dirs;
	if (const char *e = getenv("LIBCAMERA_IPA_CONFIG_PATH")) {
		std::string s = e;
		for (size_t a = 0, b; a <= s.size(); a = b + 1) {
			b = s.find(':', a);
			if (b == std::string::npos)
				b = s.size();
			if (b > a)
				dirs.push_back(s.substr(a, b - a));
		}
	}
	dirs.push_back("/etc/libcamera/ipa");
	dirs.push_back("/usr/share/libcamera/ipa");
	for (auto &d : dirs) {
		std::string p = d + "/rkisp1/" + model + ".yaml";
		if (std::ifstream(p).good())
			return p;
	}
	return "";
}

// bayer: the 4-letter CFA order as in libcamera's format name, e.g. "BGGR" from SBGGR10
inline bool loadCalib(const std::string &model, const std::string &bayer, Calib &c)
{
	using namespace tuning_detail;
	if (bayer.size() != 4)
		return false;
	for (int p = 0; p < 4; p++)
		c.colour[p] = bayer[p];
	c.posR = c.posB = c.posG1 = c.posG2 = -1;
	for (int p = 0; p < 4; p++) {
		if (c.colour[p] == 'R')
			c.posR = p;
		else if (c.colour[p] == 'B')
			c.posB = p;
		else if (c.posG1 < 0)
			c.posG1 = p;
		else
			c.posG2 = p;
	}
	if (c.posR < 0 || c.posB < 0 || c.posG2 < 0)
		return false;
	// libcamera's names per position: G in the red row = Gr, in the blue row = Gb
	std::string name[4];
	for (int p = 0; p < 4; p++) {
		char other = c.colour[p ^ 1]; // same row, other column
		name[p] = c.colour[p] == 'R' ? "R" : c.colour[p] == 'B' ? "B" : other == 'R' ? "Gr" : "Gb";
	}

	c.path = findTuningFile(model);
	std::string s;
	if (!c.path.empty()) {
		std::ifstream in(c.path);
		std::stringstream ss;
		ss << in.rdbuf();
		// drop comments
		std::istringstream lines(ss.str());
		for (std::string l; std::getline(lines, l);) {
			size_t h = l.find('#');
			s += (h == std::string::npos ? l : l.substr(0, h)) + "\n";
		}
	}

	// black level
	std::string b = block(s, "BlackLevelCorrection");
	c.hasBlack = true;
	for (int p = 0; p < 4; p++) {
		size_t k = findKey(b, name[p]);
		auto v = k == std::string::npos ? std::vector<double>{} : numbers(b, k);
		if (v.empty())
			c.hasBlack = false;
		c.black[p] = (v.empty() ? 4096 : v[0]) / 64.0f; // 16-bit -> 10-bit
	}

	// lens shading: the set nearest 5000 K
	b = block(s, "LensShadingCorrection");
	const char *lscName[4];
	for (int p = 0; p < 4; p++)
		lscName[p] = name[p] == "R" ? "r" : name[p] == "B" ? "b" : name[p] == "Gr" ? "gr" : "gb";
	int best = 1 << 30;
	for (auto [a, e] : sets(b)) {
		int ct = (int)numbers(b, b.find("ct:", a))[0];
		if (std::abs(ct - 5000) >= std::abs(best - 5000))
			continue;
		std::vector<float> t[4];
		bool ok = true;
		for (int p = 0; p < 4; p++) {
			size_t k = findKey(b, lscName[p], a, e);
			if (k == std::string::npos) {
				ok = false;
				break;
			}
			for (double d : numbers(b, k))
				t[p].push_back((float)d);
			ok = ok && t[p].size() == 289;
		}
		if (!ok)
			continue;
		best = ct;
		for (int p = 0; p < 4; p++)
			c.lsc[p] = t[p];
		c.lscCt = ct;
		c.hasLsc = true;
	}
	if (!c.hasLsc)
		for (int p = 0; p < 4; p++)
			c.lsc[p].assign(289, 1024.f);

	// colour matrix: the set nearest 5000 K
	b = block(s, "Ccm");
	best = 1 << 30;
	for (auto [a, e] : sets(b)) {
		int ct = (int)numbers(b, b.find("ct:", a))[0];
		size_t k = findKey(b, "ccm", a, e);
		if (k == std::string::npos || std::abs(ct - 5000) >= std::abs(best - 5000))
			continue;
		auto v = numbers(b, k);
		if (v.size() != 9)
			continue;
		best = ct;
		for (int i = 0; i < 9; i++)
			c.ccm[i / 3][i % 3] = (float)v[i];
		c.ccmCt = ct;
		c.hasCcm = true;
	}

	fprintf(stderr, "tuning: %s (%s): black %s %.1f %.1f %.1f %.1f, lsc %s %d K, ccm %s %d K\n",
		c.path.empty() ? "no tuning file" : c.path.c_str(), bayer.c_str(),
		c.hasBlack ? "file" : "default", c.black[0], c.black[1], c.black[2], c.black[3],
		c.hasLsc ? "file" : "none", c.lscCt, c.hasCcm ? "file" : "identity", c.ccmCt);
	return true;
}

// lens shading gain (1.0 = no change) at normalised position (u, v) in [0,1), 16x16 equal sectors
inline float lscGain(const std::vector<float> &t, float u, float v)
{
	float gy = v * 16, gx = u * 16;
	int ya = std::min((int)gy, 15), xa = std::min((int)gx, 15);
	float fy = gy - ya, fx = gx - xa;
	return ((t[ya * 17 + xa] * (1 - fx) + t[ya * 17 + xa + 1] * fx) * (1 - fy) +
		(t[(ya + 1) * 17 + xa] * (1 - fx) + t[(ya + 1) * 17 + xa + 1] * fx) * fy) / 1024.f;
}

// CFA order letters from a libcamera raw format name like "SBGGR10" (empty if not Bayer)
inline std::string bayerOrder(const std::string &fmt)
{
	if (fmt.size() >= 5 && fmt[0] == 'S') {
		std::string o = fmt.substr(1, 4);
		for (char ch : o)
			if (ch != 'R' && ch != 'G' && ch != 'B')
				return "";
		return o;
	}
	return "";
}
