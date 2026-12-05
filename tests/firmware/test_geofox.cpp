#include "../../esphome/hvv_board.h"
#include "../../esphome/hvv_geofox.h"
#include <cassert>
#include <fstream>
#include <iostream>
#include <string>

// check_shared_cases compares the firmware with the cases in the file at
// path, which internal/firmwaretest derives from the request table of the
// backend's Geofox client. The firmware must sign every request body like
// the backend, and it must build the same body for the requests that it can
// express. It returns the number of cases that differ.
static int check_shared_cases(const char *path) {
  std::ifstream input(path);
  JsonDocument cases;
  if (!input || deserializeJson(cases, input)) {
    std::cerr << path << " is not a readable JSON file\n";
    return 1;
  }
  int failures = 0;

  JsonArrayConst signatures = cases["signatures"].as<JsonArrayConst>();
  for (JsonObjectConst c : signatures) {
    const std::string got = hvv::geofox_signature(
        c["body"].as<std::string>(), c["password"].as<std::string>());
    const std::string want = c["want"].as<std::string>();
    if (got != want) {
      std::cerr << "geofox_signature for \"" << c["name"].as<std::string>()
                << "\" = \"" << got << "\", want \"" << want << "\"\n";
      ++failures;
    }
  }

  JsonArrayConst bodies = cases["bodies"].as<JsonArrayConst>();
  for (JsonObjectConst c : bodies) {
    const std::string got = hvv::geofox_request_body(
        c["stations"].as<std::string>(), c["epoch"].as<int64_t>());
    const std::string want = c["want"].as<std::string>();
    if (got != want) {
      std::cerr << "geofox_request_body for \"" << c["name"].as<std::string>()
                << "\" =\n  " << got << "\nwant\n  " << want << "\n";
      ++failures;
    }
  }

  if (signatures.size() == 0 || bodies.size() == 0) {
    std::cerr << path << " holds " << signatures.size() << " signatures and "
              << bodies.size() << " bodies; both lists must have cases\n";
    ++failures;
  }
  return failures;
}

int main(int argc, char **argv) {
  if (argc != 2) {
    std::cerr << "usage: test_geofox <cases.json>\n";
    return 2;
  }
  if (check_shared_cases(argv[1]) != 0) return 1;

  // The firmware sends no request without a station or for more stations
  // than it can show, and none for a station list it cannot read.
  const int64_t noon = 1785146400;  // 2026-07-27T12:00:00+02:00
  assert(hvv::geofox_request_body("[]", noon).empty());
  assert(hvv::geofox_request_body(
             R"json([{"id":"a"},{"id":"b"},{"id":"c"},{"id":"d"},{"id":"e"}])json", noon)
             .empty());
  assert(hvv::geofox_request_body("{}", noon).empty());
  assert(hvv::geofox_request_body("not JSON", noon).empty());

  const std::string stations =
      R"json([{"name":"Station","city":"Hamburg","id":"stop:1","label":"S","routes":[]}])json";
  const std::string response = R"json({"returnCode":"OK","departures":[
    {"line":{"name":"L1","direction":"Destination"},"timeOffset":1,"delay":0},
    {"line":{"name":"L2","direction":"Destination"},"timeOffset":3,"delay":-60},
    {"line":{"name":"L3","direction":"Destination"},"timeOffset":2,"delay":0},
    {"line":{"name":"L4","direction":"Destination"},"timeOffset":10,"delay":-480},
    {"line":{"name":"L5","direction":"Destination"},"timeOffset":5,"delay":0},
    {"line":{"name":"L6","direction":"Destination"},"timeOffset":1,"delay":600}
  ]})json";

  const int64_t request_epoch = 1799999940;
  const int64_t response_epoch = request_epoch + 45;
  std::string snapshot;
  assert(hvv::make_display_snapshot(response, stations, request_epoch,
                                    response_epoch, snapshot));
  JsonDocument parsed;
  assert(!deserializeJson(parsed, snapshot));
  JsonArray rows = parsed["departures"].as<JsonArray>();
  assert(rows.size() == 5);
  const std::string expected_lines[] = {"L1", "L2", "L3", "L4", "L5"};
  const int64_t expected_epochs[] = {
      request_epoch + 60, request_epoch + 120, request_epoch + 120,
      request_epoch + 120, request_epoch + 300};
  for (size_t index = 0; index < rows.size(); ++index) {
    assert(rows[index]["line"].as<std::string>() == expected_lines[index]);
    assert(rows[index]["station"].as<std::string>() == "S");
    assert(rows[index]["station_name"].as<std::string>() == "Station");
    assert(rows[index]["departure_epoch"].as<int64_t>() == expected_epochs[index]);
  }
  assert(parsed["generated_at"].as<int64_t>() == response_epoch);

  const std::string multi_stations = R"json([
    {"name":"Weistritzstraße","id":"Master:82039","label":"W","routes":[
      {"line":"186","destination":"S Othmarschen"}]},
    {"name":"Recknitzstraße","id":"Master:82015","label":"R","routes":[
      {"line":"21","destination":"U Niendorf Nord"}]}
  ])json";
  const std::string stationless_response = R"json({"returnCode":"OK","departures":[
    {"line":{"name":"186","direction":"S Othmarschen"},"timeOffset":5},
    {"line":{"name":"21","direction":"U Niendorf Nord"},"timeOffset":3},
    {"line":{"name":"22","direction":"U Kellinghusenstraße"},"timeOffset":1}
  ]})json";
  assert(hvv::make_display_snapshot(stationless_response, multi_stations,
                                    request_epoch, response_epoch, snapshot));
  assert(!deserializeJson(parsed, snapshot));
  JsonArray matched_rows = parsed["departures"].as<JsonArray>();
  assert(matched_rows.size() == 2);
  assert(matched_rows[0]["line"].as<std::string>() == "21");
  assert(matched_rows[0]["station"].as<std::string>() == "R");
  assert(matched_rows[0]["station_name"].as<std::string>() == "Recknitzstraße");
  assert(matched_rows[1]["line"].as<std::string>() == "186");
  assert(matched_rows[1]["station"].as<std::string>() == "W");
  assert(matched_rows[1]["station_name"].as<std::string>() == "Weistritzstraße");
  assert(hvv_board.accept(parsed.as<JsonObject>(), 1000));
  assert(hvv_board.departure(0)->station_name == "Recknitzstraße");
  assert(!hvv::departure_text(0, 1000).empty());
  assert(hvv::departure_text(0, 302000).empty());

  // Badges follow the backend's rules for the line and the product that its
  // type reports: AKN orange circles, bus red, U3 yellow with black text, the
  // ferry by its vehicle type, a bus by the first non-empty type field.
  const std::string styled_response = R"json({"returnCode":"OK","departures":[
    {"line":{"name":"A1","direction":"Kaltenkirchen",
             "type":{"simpleType":"TRAIN","shortInfo":"A"}},"timeOffset":1},
    {"line":{"name":"21","direction":"Teufelsbrück",
             "type":{"simpleType":"BUS","shortInfo":"Bus"}},"timeOffset":2},
    {"line":{"name":"U3","direction":"Barmbek",
             "type":{"simpleType":"TRAIN","shortInfo":"U"}},"timeOffset":3},
    {"line":{"name":"Fähre","direction":"Finkenwerder","vehicleType":"FAEHRE"},
     "timeOffset":4},
    {"line":{"name":"Shuttle","direction":"Messe",
             "type":{"simpleType":"","vehicleType":"METROBUS"}},"timeOffset":5}
  ]})json";
  assert(hvv::make_display_snapshot(styled_response, stations, request_epoch,
                                    response_epoch, snapshot));
  assert(!deserializeJson(parsed, snapshot));
  JsonArray styled = parsed["departures"].as<JsonArray>();
  assert(styled.size() == 5);
  struct Badge {
    const char *line, *shape;
    uint32_t background, foreground;
  };
  const Badge badges[] = {
      {"A1", "circle", 0xf68712, 0xffffff},    {"21", "pointed", 0xd52b2f, 0xffffff},
      {"U3", "rectangle", 0xf4c20d, 0x090b0d}, {"Fähre", "pointed", 0x007c91, 0xffffff},
      {"Shuttle", "pointed", 0xd52b2f, 0xffffff},
  };
  for (size_t index = 0; index < styled.size(); ++index) {
    assert(styled[index]["line"].as<std::string>() == badges[index].line);
    assert(styled[index]["shape"].as<std::string>() == badges[index].shape);
    assert(styled[index]["background"].as<uint32_t>() == badges[index].background);
    assert(styled[index]["foreground"].as<uint32_t>() == badges[index].foreground);
  }

  // The product comes from the line's type like in the backend.
  JsonDocument line_doc;
  assert(!deserializeJson(line_doc, R"json({"type":{"shortInfo":"Schnell-Bus "}})json"));
  assert(hvv::line_product(line_doc.as<JsonObjectConst>()) == "SCHNELLBUS");
  assert(!deserializeJson(line_doc, R"json({"type":{},"vehicleType":"u-bahn"})json"));
  assert(hvv::line_product(line_doc.as<JsonObjectConst>()) == "UBAHN");
  assert(!deserializeJson(line_doc, R"json({"type":{"simpleType":"SHIP"}})json"));
  assert(hvv::line_product(line_doc.as<JsonObjectConst>()) == "UNKNOWN");
  assert(!deserializeJson(line_doc, R"json({"name":"L1"})json"));
  assert(hvv::line_product(line_doc.as<JsonObjectConst>()) == "UNKNOWN");
}
