#pragma once

#include <cstddef>
#include <cstdint>
#include <string>

namespace hvv {

// LineStyle describes the badge of a line in the display payload.
struct LineStyle {
  const char *token;
  // shape is "pointed", "rectangle", "circle" or "rounded".
  const char *shape;
  // background and foreground are colours in 0xRRGGBB form.
  uint32_t background;
  uint32_t foreground;
};

// The catalog and the rules are a port of internal/linestyle/linestyle.go, so
// that the standalone firmware draws the same badges as the backend.
// tests/firmware/test_linestyle.cpp checks them against the backend's matrix
// in internal/linestyle/testdata/styles.json.
//
// One difference is deliberate: the backend reduces text with the Unicode
// tables of Go, which the ESP32 does not have. Here ASCII is handled exactly
// like in the backend, and every other character counts as a letter that no
// rule accepts. Geofox reports line names and products in ASCII.
namespace linestyle {

enum Index {
  kBus,
  kU1,
  kU2,
  kU3,
  kU4,
  kSBahn,
  kS2,
  kS3,
  kS5,
  kS7,
  kAkn,
  kRegional,
  kXpress,
  kNight,
  kFerry,
  kNeutral,
};

constexpr uint32_t kRed = 0xd52b2f, kWhite = 0xffffff, kBlack = 0x090b0d;

inline const LineStyle kCatalog[] = {
    {"bus", "pointed", kRed, kWhite},
    {"u1", "rectangle", 0x1d75b8, kWhite},
    {"u2", "rectangle", kRed, kWhite},
    {"u3", "rectangle", 0xf4c20d, kBlack},
    {"u4", "rectangle", 0x00a6d6, kWhite},
    {"sbahn", "circle", 0x168447, kWhite},
    {"s2", "circle", 0xc2188b, kWhite},
    {"s3", "circle", 0x7b3f98, kWhite},
    {"s5", "circle", 0x154273, kWhite},
    {"s7", "circle", 0xe87511, kWhite},
    {"akn", "circle", 0xf68712, kWhite},
    {"regional", "rectangle", 0x59636e, kWhite},
    {"xpress", "pointed", 0x006a9b, kWhite},
    {"night", "pointed", 0x473b8f, kWhite},
    {"ferry", "pointed", 0x007c91, kWhite},
    {"neutral", "rounded", 0x59636e, kWhite},
};

// kOther stands for a character outside ASCII in a reduced text. It is
// neither a digit nor a letter from A to Z, so no rule accepts it.
constexpr char kOther = '\x80';

// key reduces text to the form the rules compare against: upper case, with
// everything but letters and digits removed.
inline std::string key(const std::string &text) {
  std::string reduced;
  reduced.reserve(text.size());
  for (size_t i = 0; i < text.size(); ++i) {
    const unsigned char c = static_cast<unsigned char>(text[i]);
    if (c >= 0x80) {
      // Skip the continuation bytes of a UTF-8 sequence.
      if ((c & 0xc0) != 0x80) reduced += kOther;
    } else if (c >= 'a' && c <= 'z') {
      reduced += static_cast<char>(c - 'a' + 'A');
    } else if ((c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
      reduced += static_cast<char>(c);
    }
  }
  return reduced;
}

// count_digits returns the number of characters in s if all of them are
// decimal digits, and -1 otherwise.
inline int count_digits(const std::string &s, size_t from) {
  int n = 0;
  for (size_t i = from; i < s.size(); ++i) {
    if (s[i] < '0' || s[i] > '9') return -1;
    ++n;
  }
  return n;
}

// numbered reports whether s is prefix followed by nothing but decimal digits,
// and by at least min_digits of them.
inline bool numbered(const std::string &s, const char *prefix, int min_digits) {
  const std::string p(prefix);
  if (s.compare(0, p.size(), p) != 0) return false;
  return count_digits(s, p.size()) >= min_digits;
}

// bus_number reports whether s is a bus line: an optional "M", one to four
// decimal digits and an optional letter from A to Z, as in "M5", "184" or
// "17A".
inline bool bus_number(std::string s) {
  if (!s.empty() && s[0] == 'M') s.erase(0, 1);
  if (!s.empty() && s.back() >= 'A' && s.back() <= 'Z') s.pop_back();
  const int n = count_digits(s, 0);
  return n >= 1 && n <= 4;
}

// match returns the catalog position for a line and a product that were both
// reduced with key. The first matching rule wins, so the order matters.
inline Index match(const std::string &line, const std::string &product) {
  if (line.empty()) return kNeutral;
  if (line == "U1") return kU1;
  if (line == "U2") return kU2;
  if (line == "U3") return kU3;
  if (line == "U4") return kU4;
  if (line == "S2") return kS2;
  if (line == "S3") return kS3;
  if (line == "S5") return kS5;
  if (line == "S7") return kS7;
  if (numbered(line, "U", 1) || product == "U" || product == "UBAHN" || product == "SUBWAY")
    return kU1;
  if (numbered(line, "S", 1) || product == "S" || product == "SBAHN" || product == "SBAN")
    return kSBahn;
  if (numbered(line, "A", 1) || product == "A" || product == "AKN") return kAkn;
  if (numbered(line, "RE", 0) || numbered(line, "RB", 0) || product == "RE" ||
      product == "RB" || product == "REGIONAL" || product == "REGIONALBAHN")
    return kRegional;
  if (product == "FAEHRE" || product == "FAHRE" || product == "FERRY" ||
      product == "HAFENFAEHRE")
    return kFerry;
  if (product == "XPRESS" || product == "XPRESSBUS" || product == "XBUS" ||
      numbered(line, "X", 1))
    return kXpress;
  if (product == "NACHT" || product == "NACHTBUS" || product == "NIGHTBUS" ||
      numbered(line, "N", 1))
    return kNight;
  if (product == "BUS" || product == "METROBUS" || bus_number(line)) return kBus;
  return kNeutral;
}

}  // namespace linestyle

// line_style returns the badge for a line name such as "U3" or "X35" and the
// product code reported with it, such as "METROBUS". The product may be empty.
inline const LineStyle &line_style(const std::string &line, const std::string &product) {
  return linestyle::kCatalog[linestyle::match(linestyle::key(line), linestyle::key(product))];
}

}  // namespace hvv
