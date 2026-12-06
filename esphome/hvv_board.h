#pragma once

#include "esphome.h"
#include <algorithm>
#include <array>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <string>

namespace hvv {
struct Row {
  std::string line, destination, station, time, shape;
  // station_name is the full name of the station; empty if the payload has
  // only the short label in station.
  std::string station_name;
  int64_t departure = 0;
  int delay = 0;
  bool cancelled = false;
  uint32_t background = 0, foreground = 0xffffff;
};

// Lateness grades the delay of a departure for the colors of its times:
// from one minute late, and from five minutes very late. An early departure
// counts as on time.
enum class Lateness { kOnTime, kLate, kVeryLate };
constexpr Lateness lateness(int delay_seconds) {
  return delay_seconds >= 300 ? Lateness::kVeryLate
       : delay_seconds >= 60  ? Lateness::kLate
                              : Lateness::kOnTime;
}

// Fonts live in flash; the registry contains only pointers, never a framebuffer.
struct Fonts {
  std::array<esphome::font::Font *, 34> regular{}, bold{};
  // get returns the font of the size, or else the next smaller registered
  // size of the same weight, or else fallback.
  esphome::font::Font *get(int size, bool strong,
                           esphome::font::Font *fallback) const {
    const auto &fonts = strong ? bold : regular;
    for (int s = std::min<int>(size, fonts.size() - 1); s >= 0; --s)
      if (fonts[s]) return fonts[s];
    return fallback;
  }
};
inline Fonts board_fonts;

class Board {
 public:
  const std::string &state() const { return state_; }
  size_t departure_count() const { return count_; }
  const Row *departure(size_t index) const {
    return index < count_ ? &rows_[index] : nullptr;
  }

  bool accept(JsonObject root, uint32_t received) {
    if (!root["schema_version"].is<int>() || root["schema_version"].as<int>() != 1 ||
        !root["generated_at"].is<int64_t>() || !root["state"].is<const char *>() ||
        !root["valid_for_seconds"].is<int>() || !root["departures"].is<JsonArray>()) return false;
    const int64_t generated = root["generated_at"].as<int64_t>();
    const int ttl = root["valid_for_seconds"].as<int>();
    const std::string state = root["state"].as<std::string>();
    const std::string mode = root["time_mode"] | "";
    const std::string unit = root["minute_unit"] | "";
    const int64_t wall = clock_epoch_ ? clock_epoch_ +
        static_cast<uint32_t>(received - clock_tick_) / 1000 : 0;
    const bool previous_from_future = wall && generated_ > wall + 60;
    if (generated <= 0 || (wall && generated > wall + 60) ||
        (generated <= generated_ && !previous_from_future) || ttl < 0 || ttl > 86400 ||
        (state != "ok" && state != "stale" && state != "night" &&
         state != "expired" && state != "unavailable") ||
        (mode != "countdown" && mode != "departure_time") ||
        (unit != "min" && unit != "m" && unit != "none")) return false;
    auto rows = root["departures"].as<JsonArray>();
    if (rows.size() > 5) return false;
    std::array<Row, 5> next{};
    size_t count = 0;
    for (JsonObject item : rows) {
      if (!item["line"].is<const char *>() || !item["destination"].is<const char *>() ||
          !item["station"].is<const char *>() || !item["time"].is<const char *>() ||
          !item["departure_epoch"].is<int64_t>() || !item["cancelled"].is<bool>() ||
          !item["delay_seconds"].is<int>() || !item["background"].is<uint32_t>() ||
          !item["foreground"].is<uint32_t>() || !item["shape"].is<const char *>()) return false;
      Row &r = next[count++];
      r.line = item["line"].as<std::string>();
      r.destination = item["destination"].as<std::string>();
      r.station = item["station"].as<std::string>();
      r.time = item["time"].as<std::string>();
      r.shape = item["shape"].as<std::string>();
      JsonVariant station_name = item["station_name"];
      if (!station_name.isNull() && !station_name.is<const char *>()) return false;
      r.station_name = station_name.isNull() ? "" : station_name.as<std::string>();
      if (r.line.size() > 48 || r.destination.size() > 256 || r.station.size() > 48 ||
          r.station_name.size() > 256 || r.time.size() != 5 || r.shape.size() > 16)
        return false;
      r.departure = item["departure_epoch"].as<int64_t>();
      r.cancelled = item["cancelled"].as<bool>();
      r.delay = item["delay_seconds"].as<int>();
      r.background = item["background"].as<uint32_t>();
      r.foreground = item["foreground"].as<uint32_t>();
    }
    // Commit atomically only after validating every row. Duplicate/replayed
    // snapshots never refresh the lease, including after an HA reconnect.
    rows_ = std::move(next);
    count_ = count;
    state_ = state;
    mode_ = mode;
    unit_ = unit;
    generated_ = generated;
    ttl_ = ttl;
    received_ = received;
    awaiting_ = false;
    return true;
  }

  // await_data tells the board that fresh data is on its way, as after the
  // display woke. Until the next snapshot arrives, for at most one request
  // interval, the board warns neither about old data nor about the
  // connection.
  void await_data(uint32_t now) {
    awaiting_ = true;
    awaited_ = now;
  }
  bool awaiting(uint32_t now) const {
    return awaiting_ && static_cast<uint32_t>(now - awaited_) < kAwaitMillis;
  }

  // request_timer tells the board that the transport's request timer fired
  // at now and fires again after period milliseconds.
  void request_timer(uint32_t now, uint32_t period) {
    request_tick_ = now;
    request_period_ = period;
  }
  // set_requesting tells the board at now whether a request is in flight.
  void set_requesting(bool requesting, uint32_t now) {
    if (requesting == requesting_) return;
    if (requesting) {
      spin_started_ = now;
    } else {
      spun_ += now - spin_started_;
    }
    requesting_ = requesting;
  }
  bool requesting() const { return requesting_; }
  // set_request_failed tells the board whether the last request failed; the
  // gear of the scaled layout is red until a request succeeds again.
  void set_request_failed(bool failed) { request_failed_ = failed; }
  // gear_angle returns in degrees how far the gear of the scaled layout has
  // turned: by 90 degrees per second while requests run, and not in between.
  double gear_angle(uint32_t now) const {
    const uint32_t spun = spun_ + (requesting_ ? now - spin_started_ : 0);
    return (spun % 4000) * 360.0 / 4000;
  }
  // request_progress returns how far the request timer has run towards its
  // next firing, from 0 to 1, or -1 while no timer is known.
  double request_progress(uint32_t now) const {
    if (!request_period_) return -1;
    const uint32_t elapsed = now - request_tick_;
    return std::min(1.0, static_cast<double>(elapsed) / request_period_);
  }

  void tick(uint32_t now, int64_t clock_epoch, const char *local_clock = nullptr) {
    if (clock_epoch > 0) {
      clock_epoch_ = clock_epoch;
      clock_tick_ = now;
      if (local_clock) clock_label_ = local_clock;
    }
  }

  int64_t age(uint32_t now) const {
    const int64_t elapsed = static_cast<uint32_t>(now - received_) / 1000;
    if (!clock_epoch_) return elapsed;
    const int64_t wall = clock_epoch_ + static_cast<uint32_t>(now - clock_tick_) / 1000;
    // A large future timestamp means the backend clock is untrustworthy.
    if (generated_ > wall + 60) return 86401;
    return std::max(elapsed, wall - generated_);
  }

  bool expired(uint32_t now) const { return !generated_ || age(now) >= ttl_; }
  bool night(uint32_t now) const { return state_ == "night" && !expired(now); }
  bool has_problem(uint32_t now) const {
    if (clock_epoch_ && awaiting(now)) return false;
    return !clock_epoch_ || expired(now) ||
           (state_ != "ok" && state_ != "night") ||
           static_cast<uint32_t>(now - received_) > 45000;
  }

  void format_time(const Row &row, uint32_t now, char *buffer, size_t size) const {
    if (size == 0) return;
    if (row.cancelled) {
      std::snprintf(buffer, size, "%s", "AUS");
      return;
    }
    if (mode_ == "departure_time") {
      std::snprintf(buffer, size, "%s", row.time.c_str());
      return;
    }
    const auto seconds = row.departure - (generated_ + age(now));
    const int minutes = static_cast<int>(std::max<int64_t>(0, (seconds + 59) / 60));
    if (minutes == 0) {
      std::snprintf(buffer, size, "%s", "sofort");
      return;
    }
    const bool show_unit = unit_ != "none";
    std::snprintf(buffer, size, "%d%s%s", minutes, show_unit ? " " : "",
                  show_unit ? unit_.c_str() : "");
  }

  // draw paints the board. The layout is laid out for 320x240. With scaled,
  // every length and font size grows by the factor that fits the display, at
  // least 1, the remaining width goes to the destination column, and a row
  // with a full station name shows it under the destination instead of the
  // short label. The scaled layout also has a flat header with a gear that
  // turns while a request runs, red after a failed one, and the clock,
  // separators only between rows, and a thin bar along the bottom that fills
  // up until the next request. The times of a departure turn yellow when it
  // is late and red when it is very late or cancelled.
  void draw(esphome::display::Display &it, esphome::font::Font *font,
            esphome::font::Font *small, uint32_t now, bool enabled,
            bool scaled = false) const {
    using namespace esphome;
    const Color white(255, 255, 255), muted(185, 192, 199), red(213, 43, 47),
        yellow(255, 204, 0);
    it.fill(Color(9, 11, 13));
    if (!enabled || night(now)) { it.fill(Color::BLACK); return; }
    const int w = it.get_width(), h = it.get_height();
    const double scale = scaled ? std::max(1.0, std::min(w / 320.0, h / 240.0)) : 1.0;
    // sc returns a length of the 320x240 layout at the scale of this display.
    auto sc = [scale](int v) { return static_cast<int>(std::lround(v * scale)); };
    // extra is the width that the scaled layout leaves over for the destination.
    const int extra = scaled ? std::max(0, w - sc(320)) : 0;
    auto face = [&](int size, bool bold = false) {
      return board_fonts.get(size, bold, size <= 12 ? small : font);
    };
    auto width = [](font::Font *f, const std::string &text) {
      int w, x, baseline, height;
      f->measure(text.c_str(), &w, &x, &baseline, &height);
      return w;
    };
    auto fit = [&](const std::string &text, int maximum, int size, int minimum,
                   bool bold = false) {
      while (size > minimum && width(face(size, bold), text) > maximum) --size;
      return size;
    };
    auto shorten = [&](std::string text, int maximum, font::Font *f) {
      if (width(f, text) <= maximum) return text;
      while (!text.empty()) {
        size_t end = text.size() - 1;
        while (end && (static_cast<unsigned char>(text[end]) & 0xc0) == 0x80) --end;
        text.resize(end);  // Remove an entire UTF-8 codepoint, never half an umlaut.
        if (width(f, text + "…") <= maximum) return text + "…";
      }
      return std::string("…");
    };
    const int header = scaled ? sc(30) : sc(42);
    const int bar = scaled ? sc(3) : 0;
    it.filled_rectangle(0, 0, w, header, Color(0, 60, 120));
    if (scaled) {
      draw_gear(it, sc(15), header / 2, sc(9), gear_angle(now), request_failed_ ? red : muted,
                Color(0, 60, 120));
      it.print(w - sc(9), sc(3), face(sc(22), true), white, display::TextAlign::TOP_RIGHT,
               clock_label_.c_str());
      draw_request_bar(it, h - bar, w, bar, now);
    } else {
      it.filled_rectangle(0, sc(38), std::min(w, sc(211)), sc(5), Color(29, 117, 184));
      const int title_space = std::max(1, w - sc(30) - width(face(sc(25), true), clock_label_));
      it.print(sc(10), sc(8), face(fit("HVV  ABFAHRT", title_space, sc(19), sc(10), true), true),
               white, "HVV  ABFAHRT");
      it.print(w - sc(9), sc(5), face(sc(25), true), white, display::TextAlign::TOP_RIGHT,
               clock_label_.c_str());
    }
    if (!generated_ || !clock_epoch_ || expired(now)) {
      const char *text = !generated_ ? "Warte auf Abfahrtsdaten" :
          !clock_epoch_ ? "Warte auf Systemzeit" :
          awaiting(now) ? "Warte auf Abfahrtsdaten" : "Letzter Stand zu alt";
      auto *f = face(fit(text, w - sc(16), sc(22), sc(16), true), true);
      it.print(w / 2, std::min(sc(102), h - sc(30)), f, muted,
               display::TextAlign::TOP_CENTER, text);
      return;
    }
    // A scaled row takes its share of the height; inset centres its content,
    // which is laid out for sc(39), in it.
    const int pitch = scaled ? std::max(sc(39), (h - header - bar) / 5) : sc(39);
    const int inset = (pitch - sc(39)) / 2;
    const int shown = std::min<int>(count_, std::min(5, (h - header - bar) / pitch));
    for (int i = 0; i < shown; ++i) {
      const Row &r = rows_[i];
      const int top = header + i * pitch, y = top + inset;
      const Color bg((r.background >> 16) & 255, (r.background >> 8) & 255, r.background & 255);
      const Color fg((r.foreground >> 16) & 255, (r.foreground >> 8) & 255, r.foreground & 255);
      if (r.shape == "circle") {
        // True ellipse, including on drivers without a native ellipse primitive.
        const int height = sc(27), half_width = sc(29);
        const double half_height = height / 2.0;
        for (int dy = 0; dy <= height; ++dy) {
          const double v = (dy - half_height) / half_height;
          const int radius = static_cast<int>(half_width * std::sqrt(std::max(0.0, 1 - v * v)));
          it.horizontal_line(sc(38) - radius, y + sc(6) + dy, 2 * radius + 1, bg);
        }
      } else if (r.shape == "pointed") {
        it.filled_triangle(sc(17), y + sc(6), sc(67), y + sc(6), sc(59), y + sc(33), bg);
        it.filled_triangle(sc(17), y + sc(6), sc(59), y + sc(33), sc(9), y + sc(33), bg);
      } else if (r.shape == "rounded") {
        it.filled_rectangle(sc(14), y + sc(6), sc(49), sc(28), bg);
        it.filled_rectangle(sc(9), y + sc(11), sc(59), sc(18), bg);
        for (int x : {sc(14), sc(62)}) for (int yy : {y + sc(11), y + sc(28)})
          it.filled_circle(x, yy, sc(5), bg);
      } else {
        it.filled_rectangle(sc(9), y + sc(6), sc(59), sc(28), bg);
      }
      const int logo_size =
          fit(r.line, sc(48), r.line.size() <= 3 ? sc(18) : sc(15), sc(10), true);
      auto *logo = face(logo_size, true);
      const auto logo_text = shorten(r.line, sc(48), logo);
      // Font coordinates use the ascender as origin, just like Pillow's default.
      it.start_clipping(sc(9), y + sc(6), sc(68), y + sc(34));
      it.print(sc(38), y + sc(6) + (sc(27) - logo_size * 3 / 4) / 2 - sc(2),
               logo, fg, display::TextAlign::TOP_CENTER, logo_text.c_str());
      it.end_clipping();
      // A scaled board writes the full station name under the destination;
      // otherwise the short label stands in a badge before it.
      const bool named = scaled && !r.station_name.empty();
      const bool badge = !named && !r.station.empty();
      if (badge) {
        const Color station_blue(0, 60, 120);
        it.filled_rectangle(sc(78), y + sc(10), sc(13), sc(18), station_blue);
        it.filled_rectangle(sc(75), y + sc(13), sc(19), sc(12), station_blue);
        for (int xx : {sc(78), sc(90)}) for (int yy : {y + sc(13), y + sc(24)})
          it.filled_circle(xx, yy, sc(3), station_blue);
        auto *sf = face(sc(10), true);
        const auto label = shorten(r.station, sc(16), sf);
        it.print(sc(84), y + sc(14), sf, white, display::TextAlign::TOP_CENTER, label.c_str());
      }
      char time[16];
      format_time(r, now, time, sizeof(time));
      auto *tf = face(r.cancelled ? sc(18) : sc(17), true);
      const int x = badge ? sc(99) : sc(76);
      const int available = std::max(1, std::min((badge ? sc(143) : sc(164)) + extra,
                                                 w - sc(12) - width(tf, time) - x));
      auto *df = face(fit(r.destination, available, sc(18), sc(13)));
      const auto destination = shorten(r.destination, available, df);
      it.start_clipping(x, y, std::max(x + 1, w - sc(8) - width(tf, time)), y + sc(37));
      it.print(x, y + (named ? sc(2) : sc(7)), df, white, destination.c_str());
      if (named) {
        auto *nf = face(sc(11));
        const auto name = shorten(r.station_name, available, nf);
        it.print(x, y + sc(23), nf, muted, name.c_str());
      }
      it.end_clipping();
      // A cancelled departure keeps its red "AUS" and its grey time.
      const Lateness late = r.cancelled ? Lateness::kOnTime : lateness(r.delay);
      auto time_color = [&](Color on_time) {
        return late == Lateness::kVeryLate ? red : late == Lateness::kLate ? yellow : on_time;
      };
      it.print(w - sc(8), y + sc(5), tf, r.cancelled ? red : time_color(white),
               display::TextAlign::TOP_RIGHT, time);
      // departure_epoch/time already include the forecast; never add delay twice.
      if (mode_ == "countdown")
        it.print(w - sc(8), y + sc(25), face(sc(10)), time_color(muted),
                 display::TextAlign::TOP_RIGHT, r.time.c_str());
      const Color separator(72, 81, 90);
      if (!scaled)
        it.horizontal_line(sc(8), y + sc(38), w - sc(16), separator);
      else if (i + 1 < shown)
        it.horizontal_line(sc(8), top + pitch - 1, w - sc(16), separator);
    }
    if (!shown) {
      const char *message = "Keine passenden Abfahrten";
      it.print(w / 2, std::min(sc(102), h - sc(30)),
               face(fit(message, w - sc(24), sc(22), sc(16), true), true),
               white, display::TextAlign::TOP_CENTER, message);
      if (h >= sc(160))
        it.print(sc(42), sc(136), face(sc(14)), muted, "Nächster Versuch automatisch");
    }
    if (has_problem(now)) {
      it.filled_rectangle(0, h - bar - sc(14), w, sc(14), red);
      const char *status = static_cast<uint32_t>(now - received_) > 45000 ?
          "Verbindung fehlt – letzter Stand" : "Veraltete Daten – letzter Stand";
      it.print(sc(7), h - bar - sc(14), face(fit(status, w - sc(14), sc(10), sc(8), true), true),
               white, status);
    }
  }

 private:
  // draw_gear paints a gear of eight teeth around (cx, cy) with the outer
  // radius r, turned clockwise by angle degrees from a tooth pointing up, and
  // a hole in the color of the background.
  static void draw_gear(esphome::display::Display &it, int cx, int cy, int r, double angle,
                        esphome::Color color, esphome::Color hole) {
    constexpr int kTeeth = 8;
    constexpr double kDegree = 3.14159265358979323846 / 180;
    const int body = std::lround(r * 0.75);
    auto point = [&](double degrees, int radius, int &x, int &y) {
      x = cx + static_cast<int>(std::lround(std::sin(degrees * kDegree) * radius));
      y = cy - static_cast<int>(std::lround(std::cos(degrees * kDegree) * radius));
    };
    it.filled_circle(cx, cy, body, color);
    for (int t = 0; t < kTeeth; ++t) {
      // A tooth is a trapezoid, wider at its root than at its tip.
      const double centre = angle + t * 360.0 / kTeeth;
      int x1, y1, x2, y2, x3, y3, x4, y4;
      point(centre - 14, body - 1, x1, y1);
      point(centre - 10, r, x2, y2);
      point(centre + 10, r, x3, y3);
      point(centre + 14, body - 1, x4, y4);
      it.filled_triangle(x1, y1, x2, y2, x3, y3, color);
      it.filled_triangle(x1, y1, x3, y3, x4, y4, color);
    }
    it.filled_circle(cx, cy, std::lround(r / 3.0), hole);
  }

  // draw_request_bar paints, at y over the whole width w, the bar that fills
  // up until the next request, in a dim gradient from dark blue to cobalt
  // that is fixed to the width.
  void draw_request_bar(esphome::display::Display &it, int y, int w, int height,
                        uint32_t now) const {
    using esphome::Color;
    const double progress = request_progress(now);
    if (progress <= 0) return;
    // Half the brightness of dark blue #00205B and cobalt #0047AB.
    const uint32_t from = 0x00102d, to = 0x002355;
    const int end = static_cast<int>(std::lround(progress * w));
    // 24 steps are finer than RGB565 can tell these colors apart.
    constexpr int kSteps = 24;
    for (int i = 0; i < kSteps; ++i) {
      const int left = w * i / kSteps, right = std::min(end, w * (i + 1) / kSteps);
      if (right <= left) break;
      auto channel = [&](int shift) {
        const int a = (from >> shift) & 255, b = (to >> shift) & 255;
        return a + (b - a) * i / (kSteps - 1);
      };
      it.filled_rectangle(left, y, right - left, height,
                          Color(channel(16), channel(8), channel(0)));
    }
  }

  // The Geofox client asks every 15 s; a wait lasts one such interval.
  static constexpr uint32_t kAwaitMillis = 15000;
  std::array<Row, 5> rows_{};
  size_t count_ = 0;
  std::string state_, mode_, unit_, clock_label_ = "--:--";
  int64_t generated_ = 0, clock_epoch_ = 0;
  uint32_t received_ = 0, clock_tick_ = 0, awaited_ = 0;
  uint32_t request_tick_ = 0, request_period_ = 0, spin_started_ = 0, spun_ = 0;
  int ttl_ = 0;
  bool awaiting_ = false, requesting_ = false, request_failed_ = false;
};

// minutes returns the minutes after midnight of the clock time "HH:MM", or -1
// if the text is anything else.
constexpr int minutes(const char *clock) {
  auto digit = [](char c) { return c >= '0' && c <= '9'; };
  // Each test runs only if the characters before it matched, so the check
  // never reads past the end of the text.
  if (!digit(clock[0]) || !digit(clock[1]) || clock[2] != ':' ||
      !digit(clock[3]) || !digit(clock[4]) || clock[5] != '\0') return -1;
  const int hours = (clock[0] - '0') * 10 + (clock[1] - '0');
  const int mins = (clock[3] - '0') * 10 + (clock[4] - '0');
  return hours < 24 && mins < 60 ? hours * 60 + mins : -1;
}

// weekday returns the index of the German two-letter day name at text,
// 0 for "Mo" to 6 for "So", or -1. It reads the second character only if the
// first one matched, so it never passes the end of the text.
constexpr int weekday(const char *text) {
  const char names[] = "MoDiMiDoFrSaSo";
  for (int i = 0; i < 7; ++i)
    if (text[0] == names[2 * i] && text[1] == names[2 * i + 1]) return i;
  return -1;
}

// weekdays parses days as German two-letter names, "Mo" to "So", separated
// by commas, each a single day or a range such as "Mo-Fr"; a range may run
// across the weekend, such as "Fr-Mo". It returns the days as bits, Monday in
// bit 0 and Sunday in bit 6, or -1 if days is not exactly in that form.
constexpr int weekdays(const char *days) {
  int mask = 0;
  for (const char *p = days;; ++p) {
    const int first = weekday(p);
    if (first < 0) return -1;
    p += 2;
    int last = first;
    if (*p == '-') {
      last = weekday(p + 1);
      if (last < 0) return -1;
      p += 3;
    }
    for (int i = first;; i = (i + 1) % 7) {
      mask |= 1 << i;
      if (i == last) break;
    }
    if (*p == '\0') return mask;
    if (*p != ',') return -1;
  }
}

// Schedule decides whether the display sleeps. It is lit on the chosen days
// from on, included, until off, excluded, both in minutes after local
// midnight, and while a touch keeps it woken. A window that ends before it
// starts runs across midnight and belongs to the day it starts on. With on
// equal to off the display is lit all day on the chosen days; without a
// window it never sleeps.
class Schedule {
 public:
  // set_window sets the window and the days, as weekdays returns them.
  void set_window(int on, int off, int days = 0x7f) {
    on_ = on;
    off_ = off;
    days_ = days;
  }
  // set_woken keeps the display lit while woken is true; a woken display
  // stops sleeping at once.
  void set_woken(bool woken) {
    woken_ = woken;
    if (woken) asleep_ = false;
  }
  // update decides whether the display sleeps on weekday, 0 for Monday to 6
  // for Sunday, at minute, the local minute of the day, and returns that.
  // Either is -1 while the time is unknown; the display is lit then.
  bool update(int weekday, int minute) {
    asleep_ = weekday >= 0 && minute >= 0 && !woken_ && !lit(weekday, minute);
    return asleep_;
  }
  // asleep returns what update last decided.
  bool asleep() const { return asleep_; }

 private:
  bool chosen(int weekday) const { return days_ & (1 << weekday); }
  bool lit(int weekday, int minute) const {
    if (on_ == off_) return chosen(weekday);
    if (on_ < off_) return chosen(weekday) && on_ <= minute && minute < off_;
    // After midnight the window still belongs to the day before.
    return (chosen(weekday) && on_ <= minute) || (chosen((weekday + 6) % 7) && minute < off_);
  }
  int on_ = 0, off_ = 0, days_ = 0x7f;
  bool woken_ = false, asleep_ = false;
};
inline Schedule display_schedule;
}  // namespace hvv

inline hvv::Board hvv_board;
