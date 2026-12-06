#include "../../esphome/hvv_board.h"
#include <fstream>
#include <iostream>
#include <tuple>

static bool contains(const esphome::display::Display &d, const std::string &s) {
  return std::find(d.texts.begin(), d.texts.end(), s) != d.texts.end();
}

static std::string formatted_time(const hvv::Board &board, const hvv::Row &row,
                                 uint32_t now) {
  char buffer[16]{};
  board.format_time(row, now, buffer, sizeof(buffer));
  return buffer;
}

static void test_schedule() {
  static_assert(hvv::minutes("06:00") == 360);
  static_assert(hvv::minutes("23:59") == 1439);
  assert(hvv::minutes("00:00") == 0);
  for (const char *wrong : {"", "6:00", "24:00", "06:60", "06:00x", "06-00", "0600"})
    assert(hvv::minutes(wrong) == -1);

  static_assert(hvv::weekdays("Mo-Fr") == 0x1f);
  static_assert(hvv::weekdays("Sa,So") == 0x60);
  static_assert(hvv::weekdays("Mo-So") == 0x7f);
  static_assert(hvv::weekdays("Mi") == 0x04);
  static_assert(hvv::weekdays("Fr-Mo") == 0x71);  // across the weekend
  static_assert(hvv::weekdays("Mo-Mi,Fr") == 0x17);
  for (const char *wrong : {"", "Mo-", "Mx", "Mo,,Di", "mo", "Mo-Fr,", "Mo Di", "-Fr", "M"})
    assert(hvv::weekdays(wrong) == -1);
  // Days of the week as update counts them.
  constexpr int monday = 0, friday = 4, saturday = 5, sunday = 6;

  // Without a window, the display of the other profiles never sleeps.
  hvv::Schedule unset;
  assert(!unset.update(monday, 0) && !unset.update(sunday, 1080) && !unset.asleep());

  hvv::Schedule day;
  day.set_window(360, 1080);
  assert(day.update(monday, 359) && day.asleep());
  assert(!day.update(monday, 360) && !day.update(sunday, 1079));
  assert(day.update(monday, 1080) && day.update(saturday, 0));
  // While the time is unknown the display stays lit.
  assert(!day.update(monday, -1) && !day.update(-1, 0));

  // A touch wakes the display at once and keeps it lit until it lets go.
  assert(day.update(monday, 1200));
  day.set_woken(true);
  assert(!day.asleep());
  assert(!day.update(monday, 1201));
  day.set_woken(false);
  assert(day.asleep() == false && day.update(monday, 1202));

  hvv::Schedule night;
  night.set_window(1320, 360);
  assert(!night.update(monday, 1320) && !night.update(monday, 0) && !night.update(monday, 359));
  assert(night.update(monday, 360) && night.update(monday, 1319));

  // The default of the JC3248W535 ends at midnight.
  hvv::Schedule until_midnight;
  until_midnight.set_window(hvv::minutes("06:00"), hvv::minutes("00:00"));
  assert(until_midnight.update(monday, 0) && until_midnight.update(monday, 359));
  assert(!until_midnight.update(monday, 360) && !until_midnight.update(sunday, 1439));

  hvv::Schedule always;
  always.set_window(360, 360);
  for (int minute : {0, 359, 360, 1439}) assert(!always.update(sunday, minute));

  // Mornings on workdays only.
  hvv::Schedule workdays;
  workdays.set_window(360, 540, hvv::weekdays("Mo-Fr"));
  assert(!workdays.update(monday, 360) && !workdays.update(monday, 539));
  assert(workdays.update(monday, 540) && workdays.update(monday, 359));
  assert(!workdays.update(friday, 420));
  assert(workdays.update(saturday, 420) && workdays.update(sunday, 359));
  assert(!workdays.update(-1, 420));
  // A touch wakes it on a Saturday as on any other day.
  workdays.set_woken(true);
  assert(!workdays.update(saturday, 420));
  workdays.set_woken(false);
  assert(workdays.update(saturday, 421));

  // A window across midnight belongs to the day it starts on.
  hvv::Schedule friday_night;
  friday_night.set_window(1320, 360, hvv::weekdays("Fr"));
  assert(!friday_night.update(friday, 1380) && !friday_night.update(saturday, 300));
  assert(friday_night.update(saturday, 1380) && friday_night.update(friday, 300));

  // Equal times light the chosen days all day.
  hvv::Schedule weekend;
  weekend.set_window(0, 0, hvv::weekdays("Sa,So"));
  assert(!weekend.update(saturday, 0) && !weekend.update(sunday, 1439));
  assert(weekend.update(friday, 1439) && weekend.update(monday, 0));
}

int main(int argc, char **argv) {
  assert(argc == 2);
  std::ifstream input(argv[1]);
  JsonDocument source;
  assert(!deserializeJson(source, input));
  auto root = source.as<JsonObject>();
  const int64_t epoch = root["generated_at"].as<int64_t>();
  hvv::Board board;
  esphome::display::Display display;
  esphome::font::Font font;
  assert(board.expired(0));
  assert(board.accept(root, 0));
  const std::string original_shape = root["departures"][0]["shape"].as<std::string>();
  root["departures"][0]["shape"] = std::string(17, 'x');
  assert(!board.accept(root, 1));
  root["departures"][0]["shape"] = original_shape;
  // The full station name is optional. A wrong type or an oversized name
  // rejects the snapshot like the other fields do.
  assert(board.departure(0)->station_name.empty());
  hvv::Board wrong_type, oversized, named;
  root["departures"][0]["station_name"] = 7;
  assert(!wrong_type.accept(root, 0));
  root["departures"][0]["station_name"] = std::string(257, 'x');
  assert(!oversized.accept(root, 0));
  root["departures"][0]["station_name"] = "Eidelstedter Brook";
  assert(named.accept(root, 0));
  assert(named.departure(0)->station_name == "Eidelstedter Brook");
  root["departures"][0].remove("station_name");
  board.draw(display, &font, &font, 0, true);
  assert(contains(display, "Warte auf Systemzeit"));
  board.tick(0, epoch, "23:59");
  board.draw(display, &font, &font, 0, true);
  assert(contains(display, "23:59"));
  // Local civil time comes from ESPTime, including midnight and DST changes.
  board.tick(0, epoch, "00:00");
  board.tick(0, 0, "invalid");  // A failed time update cannot replace the clock.
  board.draw(display, &font, &font, 0, true);
  assert(contains(display, "00:00"));
  assert(!contains(display, "invalid"));
  assert(contains(display, "sofort"));
  assert(contains(display, "AUS"));
  assert(!board.has_problem(0));
  for (const auto &size : {std::pair<int, int>{240, 135}, {320, 240}, {480, 320}}) {
    display.width = size.first;
    display.height = size.second;
    board.draw(display, &font, &font, 0, true);
    assert(contains(display, "sofort"));
    assert(contains(display, "AUS"));
    // The scaled layout shows the same departures on every display size.
    board.draw(display, &font, &font, 0, true, true);
    assert(contains(display, "sofort"));
    assert(contains(display, "AUS"));
  }
  // Only the scaled layout writes the full station name.
  named.tick(0, epoch, "12:00");
  named.draw(display, &font, &font, 0, true);
  assert(!contains(display, "Eidelstedter Brook"));
  named.draw(display, &font, &font, 0, true, true);
  assert(contains(display, "Eidelstedter Brook"));
  assert(!board.accept(root, 40000));  // Replayed snapshot cannot renew lease.
  assert(board.has_problem(46000));
  assert(!board.expired(299000));
  assert(board.expired(300000));
  board.draw(display, &font, &font, 300000, true);
  assert(contains(display, "Letzter Stand zu alt"));
  assert(!contains(display, "AUS"));

  // A restart followed by HA's old attribute must not resurrect expired data.
  hvv::Board restarted;
  restarted.tick(0, epoch + 301);
  assert(restarted.accept(root, 0));
  assert(restarted.expired(0));

  // All countdown variants, absolute time, and cancellation priority.
  hvv::Row row;
  row.departure = epoch + 120;
  row.time = "12:02";
  row.delay = 120;  // departure is already predicted: do not add another 2 min.
  for (const char *unit : {"min", "m", "none"}) {
    hvv::Board b;
    root["minute_unit"] = unit;
    assert(b.accept(root, 0));
    b.tick(0, epoch);
    assert(formatted_time(b, row, 0) == std::string("2") +
        (std::string(unit) == "none" ? "" : " " + std::string(unit)));
    assert(formatted_time(b, row, 120000) == "sofort");
  }
  root["time_mode"] = "departure_time";
  hvv::Board absolute;
  assert(absolute.accept(root, 0));
  assert(formatted_time(absolute, row, 0) == "12:02");
  row.cancelled = true;
  assert(formatted_time(absolute, row, 0) == "AUS");

  // Reject a partial update without replacing the last complete board.
  root["generated_at"] = epoch + 1;
  root["departures"][0]["line"] = 123;
  assert(!board.accept(root, 1));
  root["schema_version"] = 2;
  assert(!board.accept(root, 1));

  root["schema_version"] = 1;
  root["departures"][0]["line"] = "CHANGED";
  root["departures"][1]["line"] = 123;  // Last row fails after the first parsed.
  assert(!board.accept(root, 1));
  board.draw(display, &font, &font, 1, true);
  assert(!contains(display, "CHANGED"));
  assert(contains(display, "AUS"));

  root["schema_version"] = 1;
  root["state"] = "night";
  root["valid_for_seconds"] = 60;
  root["departures"].to<JsonArray>();
  hvv::Board night;
  assert(night.accept(root, 0));
  night.tick(0, epoch + 1);
  assert(night.night(0));
  night.draw(display, &font, &font, 0, true);
  assert(display.texts.empty());
  assert(!night.night(60000));
  night.draw(display, &font, &font, 60000, false);
  assert(display.texts.empty());

  // A future backend clock fails closed; millis rollover preserves the lease.
  hvv::Board future;
  future.tick(0, epoch - 100);
  assert(!future.accept(root, 0));
  assert(future.expired(0));
  hvv::Board initially_unsynced;
  assert(initially_unsynced.accept(root, 0));
  initially_unsynced.tick(0, epoch - 100);
  root["generated_at"] = epoch - 100;
  assert(initially_unsynced.accept(root, 0));
  root["generated_at"] = epoch + 1;
  hvv::Board rollover;
  assert(rollover.accept(root, UINT32_MAX - 10000));
  rollover.tick(UINT32_MAX - 10000, epoch + 1);
  assert(!rollover.expired(10000));
  assert(rollover.expired(60000));

  // After the display woke, the board waits for fresh data instead of
  // warning about old data or the connection: until the next snapshot, for
  // at most 15 s.
  root["state"] = "ok";
  root["valid_for_seconds"] = 300;
  root["generated_at"] = epoch;
  hvv::Board woken;
  woken.tick(0, epoch);
  assert(woken.accept(root, 0));
  assert(woken.has_problem(100000));
  woken.draw(display, &font, &font, 100000, true);
  assert(contains(display, "Verbindung fehlt – letzter Stand"));
  woken.await_data(100000);
  assert(woken.awaiting(100000) && !woken.has_problem(100000));
  woken.draw(display, &font, &font, 100000, true);
  assert(!contains(display, "Verbindung fehlt – letzter Stand"));
  // The snapshot here has no departures; the board still shows it.
  assert(contains(display, "Keine passenden Abfahrten"));
  assert(!woken.awaiting(115000) && woken.has_problem(115000));
  root["generated_at"] = epoch + 101;
  woken.await_data(101000);
  assert(woken.accept(root, 101000));
  assert(!woken.awaiting(101000));
  // Expired data reads as a wait, not as too old.
  woken.await_data(500000);
  woken.draw(display, &font, &font, 500000, true);
  assert(contains(display, "Warte auf Abfahrtsdaten"));
  assert(!contains(display, "Letzter Stand zu alt"));
  woken.draw(display, &font, &font, 515000, true);
  assert(contains(display, "Letzter Stand zu alt"));

  // The request timer drives the bar of the scaled layout; the layout of
  // 320x240 keeps its title.
  hvv::Board polled;
  assert(polled.request_progress(0) == -1);
  polled.request_timer(0, 15000);
  assert(polled.request_progress(7500) == 0.5);
  assert(polled.request_progress(30000) == 1);
  polled.request_timer(UINT32_MAX - 999, 15000);  // 1000 ms before millis() wraps
  assert(polled.request_progress(6500) == 0.5);
  // The gear turns by 90 degrees per second while requests run and keeps
  // its position in between.
  assert(!polled.requesting() && polled.gear_angle(1000) == 0);
  polled.set_requesting(true, 1000);
  assert(polled.requesting() && polled.gear_angle(1500) == 45);
  polled.set_requesting(false, 2000);
  assert(!polled.requesting() && polled.gear_angle(5000) == 90);
  polled.set_requesting(true, 6000);
  assert(polled.gear_angle(7000) == 180);
  display.width = 320;
  display.height = 240;
  polled.draw(display, &font, &font, 6500, true);
  assert(contains(display, "HVV  ABFAHRT"));
  display.width = 480;
  display.height = 320;
  polled.draw(display, &font, &font, 6500, true, true);
  assert(!contains(display, "HVV  ABFAHRT"));
  // The gear is grey, and red after a failed request until one succeeds.
  auto gear_color = [&display]() {
    for (JsonObject op : display.operations.as<JsonArray>())
      if (op["kind"] == "circle" && op["x"] == 20 && op["y"] == 20 && op["radius"] == 9)
        return op["color"][0].as<int>() * 65536 + op["color"][1].as<int>() * 256 +
               op["color"][2].as<int>();
    return -1;
  };
  assert(gear_color() == 0xb9c0c7);
  polled.set_request_failed(true);
  polled.draw(display, &font, &font, 6500, true, true);
  assert(gear_color() == 0xd52b2f);
  polled.set_request_failed(false);
  polled.draw(display, &font, &font, 6500, true, true);
  assert(gear_color() == 0xb9c0c7);

  // From one minute late both times of a departure turn yellow, from five
  // minutes red; an early departure counts as on time.
  static_assert(hvv::lateness(-120) == hvv::Lateness::kOnTime);
  static_assert(hvv::lateness(0) == hvv::Lateness::kOnTime);
  static_assert(hvv::lateness(59) == hvv::Lateness::kOnTime);
  static_assert(hvv::lateness(60) == hvv::Lateness::kLate);
  static_assert(hvv::lateness(299) == hvv::Lateness::kLate);
  static_assert(hvv::lateness(300) == hvv::Lateness::kVeryLate);
  static_assert(hvv::lateness(3600) == hvv::Lateness::kVeryLate);
  auto text_color = [&display](const char *text) {
    for (JsonObject op : display.operations.as<JsonArray>())
      if (op["kind"] == "text" && op["text"] == text)
        return op["color"][0].as<int>() * 65536 + op["color"][1].as<int>() * 256 +
               op["color"][2].as<int>();
    return -1;
  };
  // In the snapshot the U3 leaves at once and the S3, two minutes late, is
  // cancelled.
  std::ifstream again(argv[1]);
  JsonDocument late_source;
  assert(!deserializeJson(late_source, again));
  auto late_root = late_source.as<JsonObject>();
  for (const auto &[delay, big, small] : {std::tuple{-120, 0xffffff, 0xb9c0c7},
                                          std::tuple{120, 0xffcc00, 0xffcc00},
                                          std::tuple{360, 0xd52b2f, 0xd52b2f}}) {
    late_root["departures"][0]["delay_seconds"] = delay;
    hvv::Board late;
    late.tick(0, epoch, "11:59");  // Not the "12:00" of the U3.
    assert(late.accept(late_root, 0));
    for (bool scaled : {false, true}) {
      late.draw(display, &font, &font, 0, true, scaled);
      assert(text_color("sofort") == big && text_color("12:00") == small);
      assert(text_color("AUS") == 0xd52b2f && text_color("12:05") == 0xb9c0c7);
    }
  }
  test_schedule();
  std::cout << "ESPHome board protocol, rendering, failure and schedule tests passed\n";
}
