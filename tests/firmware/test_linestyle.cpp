#include "../../esphome/hvv_linestyle.h"
#include <ArduinoJson.h>
#include <cstdio>
#include <fstream>
#include <iostream>
#include <string>

// ascii reports whether text holds no byte outside ASCII. The firmware
// handles other characters differently from the backend on purpose, see
// esphome/hvv_linestyle.h, so the comparison leaves them out.
static bool ascii(const std::string &text) {
  for (unsigned char c : text)
    if (c >= 0x80) return false;
  return true;
}

static std::string hex(uint32_t colour) {
  char buffer[8];
  std::snprintf(buffer, sizeof(buffer), "#%06x", static_cast<unsigned>(colour));
  return buffer;
}

static std::string describe(const std::string &line, const std::string &product) {
  return "line_style(\"" + line + "\", \"" + product + "\")";
}

// main compares the firmware's line styles with the backend's, as recorded in
// internal/linestyle/testdata/styles.json: every style of the catalog, every
// line and product of the matrix, and the special cases.
int main(int argc, char **argv) {
  if (argc != 2) {
    std::cerr << "usage: test_linestyle <styles.json>\n";
    return 2;
  }
  std::ifstream input(argv[1]);
  JsonDocument doc;
  if (!input || deserializeJson(doc, input)) {
    std::cerr << argv[1] << " is not a readable JSON file\n";
    return 1;
  }
  int failures = 0;

  JsonArrayConst styles = doc["styles"].as<JsonArrayConst>();
  const size_t catalog_size = sizeof(hvv::linestyle::kCatalog) / sizeof(hvv::LineStyle);
  if (styles.size() != catalog_size) {
    std::cerr << argv[1] << " lists " << styles.size() << " styles, the firmware "
              << catalog_size << "\n";
    return 1;
  }
  for (size_t i = 0; i < catalog_size; ++i) {
    const hvv::LineStyle &got = hvv::linestyle::kCatalog[i];
    JsonObjectConst want = styles[i];
    if (want["token"].as<std::string>() != got.token ||
        want["shape"].as<std::string>() != got.shape ||
        want["background"].as<std::string>() != hex(got.background) ||
        want["foreground"].as<std::string>() != hex(got.foreground)) {
      std::cerr << "style " << i << " is " << got.token << " " << got.shape << " "
                << hex(got.background) << " " << hex(got.foreground) << ", want "
                << want["token"].as<std::string>() << " " << want["shape"].as<std::string>()
                << " " << want["background"].as<std::string>() << " "
                << want["foreground"].as<std::string>() << "\n";
      ++failures;
    }
  }

  JsonArrayConst lines = doc["lines"].as<JsonArrayConst>();
  JsonArrayConst products = doc["products"].as<JsonArrayConst>();
  JsonArrayConst matrix = doc["matrix"].as<JsonArrayConst>();
  if (matrix.size() != lines.size()) {
    std::cerr << argv[1] << " has " << matrix.size() << " matrix rows for "
              << lines.size() << " lines\n";
    return 1;
  }
  int compared = 0;
  for (size_t i = 0; i < lines.size(); ++i) {
    const std::string line = lines[i].as<std::string>();
    const std::string row = matrix[i].as<std::string>();
    if (row.size() != products.size()) {
      std::cerr << "matrix row " << i << " has " << row.size() << " entries for "
                << products.size() << " products\n";
      return 1;
    }
    if (!ascii(line)) continue;
    for (size_t j = 0; j < products.size(); ++j) {
      const std::string product = products[j].as<std::string>();
      if (!ascii(product)) continue;
      const size_t index = std::stoul(std::string(1, row[j]), nullptr, 16);
      const std::string want = styles[index]["token"].as<std::string>();
      const std::string got = hvv::line_style(line, product).token;
      if (got != want) {
        std::cerr << describe(line, product) << " = " << got << ", want " << want << "\n";
        ++failures;
      }
      ++compared;
    }
  }

  int special = 0;
  for (JsonObjectConst c : doc["special"].as<JsonArrayConst>()) {
    const std::string line = c["line"].as<std::string>();
    const std::string product = c["product"].as<std::string>();
    if (!ascii(line) || !ascii(product)) continue;
    const std::string want = c["token"].as<std::string>();
    const std::string got = hvv::line_style(line, product).token;
    if (got != want) {
      std::cerr << describe(line, product) << " = " << got << ", want " << want << "\n";
      ++failures;
    }
    ++special;
  }

  // Guard against a matrix that silently shrinks to nothing.
  if (compared < 5000) {
    std::cerr << "compared only " << compared << " matrix entries\n";
    ++failures;
  }
  std::cout << "compared " << compared << " matrix entries and " << special
            << " special cases\n";
  return failures == 0 ? 0 : 1;
}
