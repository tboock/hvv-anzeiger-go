#include "../../esphome/hvv_board.h"
#include <fstream>
#include <iostream>
int main(int argc, char **argv) {
  assert(argc == 2);
  std::ifstream input(argv[1]);
  JsonDocument doc;
  assert(!deserializeJson(doc, input));
  // Every font with measured glyph advances is registered, under the key
  // "<bold 0|1>:<size>" of the metrics.
  constexpr int kSizes = 34;
  std::array<esphome::font::Font, 2 * kSizes> fonts;
  for (JsonPair entry : doc["metrics"].as<JsonObject>()) {
    const std::string key = entry.key().c_str();
    const int bold = key[0] == '1';
    const int size = std::stoi(key.substr(2));
    assert(size > 0 && size < kSizes);
    auto &f = fonts[bold * kSizes + size];
    f.size = size; f.bold = bold;
    f.metrics = entry.value().as<JsonObject>();
    (bold ? hvv::board_fonts.bold : hvv::board_fonts.regular)[size] = &f;
  }
  hvv::Board board;
  const auto epoch = doc["payload"]["generated_at"].as<int64_t>();
  if (!doc["no_clock"].as<bool>()) board.tick(0, epoch, doc["clock"] | "12:08");
  if (!doc["no_data"].as<bool>()) assert(board.accept(doc["payload"].as<JsonObject>(), 0));
  esphome::display::Display display;
  display.width = doc["width"] | 320;
  display.height = doc["height"] | 240;
  board.draw(display, &fonts[18], &fonts[10], doc["elapsed"] | 0, !(doc["disabled"] | false),
             doc["scaled"] | false);
  serializeJson(display.operations, std::cout);
}
