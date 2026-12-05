// Package smarthome builds the versioned snapshot of the departure board
// that Home Assistant and ESP32 displays consume.
//
// The snapshot comes in two layers. The outer [Payload] is what Home
// Assistant reads. Its DisplayPayload is a compact JSON document of at most
// [MaxDisplayBytes] bytes, bounded in every field, that display firmware
// accepts as is; Home Assistant passes it on to displays unchanged.
//
// Only display data is exported: never credentials, file paths or raw
// errors of the timetable service.
package smarthome

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/tboock/hvv-anzeiger-go/internal/board"
	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/linestyle"
)

// SchemaVersion is the version of both layers of the snapshot. Display
// firmware rejects every other version.
const SchemaVersion = 1

// MaxDisplayBytes is the largest display payload, in UTF-8 bytes, that
// display firmware accepts.
const MaxDisplayBytes = 8192

// Limits of the display payload. Text is cut after this many characters.
const (
	maxRows        = 5
	maxLine        = 12
	maxDestination = 64
	maxStation     = 12

	// Without a configuration, data counts as valid for this long.
	defaultMaxAge = 300 * time.Second
	// nightLease is how long a display trusts the night state before it
	// asks again.
	nightLease = 60 * time.Second
	// maxLease bounds every lease, whatever the configuration says.
	maxLease = 24 * time.Hour
)

// The states of a snapshot.
const (
	// StateOK means the departures are current.
	StateOK = "ok"
	// StateStale means the departures are older than expected or the last
	// fetch failed, but they may still be shown.
	StateStale = "stale"
	// StateExpired means the departures are too old to show.
	StateExpired = "expired"
	// StateNight means the configured night window is active.
	StateNight = "night"
	// StateUnavailable means there is no configuration or no data at all.
	StateUnavailable = "unavailable"
)

// A Payload is one snapshot of the board for Home Assistant.
type Payload struct {
	// State is one of the State constants.
	State string
	// GeneratedAt is when the snapshot was built.
	GeneratedAt time.Time
	// LastUpdated is when the departures were fetched, or zero.
	LastUpdated time.Time
	// DataAge is the age of the departures.
	DataAge board.Age
	// Stale reports that the departures are not current: the state is
	// stale, expired or unavailable.
	Stale bool
	// NightShutdown reports that the night window is active.
	NightShutdown bool
	// Departures are all rows of the board, or none if the display payload
	// shows none.
	Departures []board.Row
	// DisplayPayload is the JSON document for display firmware.
	DisplayPayload string
}

// MarshalJSON writes the snapshot in its published form: the schema version
// first, times as [board.Timestamp] writes them, unknown values as null and
// the departures as a list even if there are none.
func (p Payload) MarshalJSON() ([]byte, error) {
	var lastUpdated *string
	if !p.LastUpdated.IsZero() {
		formatted := board.Timestamp(p.LastUpdated)
		lastUpdated = &formatted
	}
	departures := p.Departures
	if departures == nil {
		departures = []board.Row{}
	}
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	// Whether "<" is escaped is the business of whoever embeds the payload.
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(struct {
		SchemaVersion  int         `json:"schema_version"`
		State          string      `json:"state"`
		GeneratedAt    string      `json:"generated_at"`
		LastUpdated    *string     `json:"last_updated"`
		DataAgeSeconds board.Age   `json:"data_age_seconds"`
		Stale          bool        `json:"stale"`
		NightShutdown  bool        `json:"night_shutdown"`
		Departures     []board.Row `json:"departures"`
		DisplayPayload string      `json:"display_payload"`
	}{
		SchemaVersion:  SchemaVersion,
		State:          p.State,
		GeneratedAt:    board.Timestamp(p.GeneratedAt),
		LastUpdated:    lastUpdated,
		DataAgeSeconds: p.DataAge,
		Stale:          p.Stale,
		NightShutdown:  p.NightShutdown,
		Departures:     departures,
		DisplayPayload: p.DisplayPayload,
	})
	if err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// Build assembles the snapshot of view at the time now.
//
// cfg may be nil if the configuration cannot be read; the snapshot is then
// unavailable. night reports that the night window is active: the snapshot
// then shows no departures and asks displays to come back in a minute.
// Callers pass the zero View at night, because nothing is fetched then.
//
// The display payload carries a lease, valid_for_seconds, that counts down
// from the maximum age of the data. Asking again while Geofox is down
// therefore never extends the life of old departures.
//
// Build fails only if the display payload would exceed [MaxDisplayBytes],
// which the limits on rows and text rule out for real departures.
func Build(view board.View, cfg *config.Config, now time.Time, night bool) (Payload, error) {
	return build(view, cfg, now, night, MaxDisplayBytes)
}

func build(view board.View, cfg *config.Config, now time.Time, night bool, limit int) (Payload, error) {
	maxAge := defaultMaxAge
	timeMode, minuteUnit := "countdown", "min"
	if cfg != nil {
		maxAge = time.Duration(cfg.API.MaxStaleAgeMinutes) * time.Minute
		timeMode, minuteUnit = cfg.Display.TimeMode, cfg.Display.MinuteUnit
	}
	var lease time.Duration
	if view.DataAge.Known {
		lease = max(0, maxAge-time.Duration(view.DataAge.Seconds)*time.Second)
	}
	var state string
	switch {
	case night:
		state = StateNight
		lease = nightLease
	case cfg == nil || !view.DataAge.Known:
		state = StateUnavailable
	case view.Expired || lease == 0:
		state = StateExpired
	case view.Stale || view.Error != "":
		state = StateStale
	default:
		state = StateOK
	}
	var shown []board.Row
	if state == StateOK || state == StateStale {
		shown = view.Rows[:min(len(view.Rows), maxRows)]
	}

	display := encodeDisplay(displayHeader{
		generatedAt: now.Unix(),
		state:       state,
		validFor:    int(min(lease, maxAge, maxLease) / time.Second),
		timeMode:    timeMode,
		minuteUnit:  minuteUnit,
	}, shown)
	if len(display) > limit {
		return Payload{}, fmt.Errorf("display payload of %d bytes exceeds the protocol limit of %d", len(display), limit)
	}
	payload := Payload{
		State:          state,
		GeneratedAt:    now,
		LastUpdated:    view.LastUpdated,
		DataAge:        view.DataAge,
		Stale:          state == StateStale || state == StateExpired || state == StateUnavailable,
		NightShutdown:  night,
		DisplayPayload: string(display),
	}
	if len(shown) > 0 {
		payload.Departures = view.Rows
	}
	return payload, nil
}

type displayHeader struct {
	generatedAt int64
	state       string
	validFor    int
	timeMode    string
	minuteUnit  string
}

// encodeDisplay writes the display payload.
//
// The document is written by hand rather than with encoding/json because
// its bytes are part of the contract with display firmware: characters
// outside ASCII and the characters "<", ">" and "&" are not escaped.
func encodeDisplay(header displayHeader, rows []board.Row) []byte {
	b := []byte(`{"schema_version":`)
	b = strconv.AppendInt(b, SchemaVersion, 10)
	b = append(b, `,"generated_at":`...)
	b = strconv.AppendInt(b, header.generatedAt, 10)
	b = append(b, `,"state":`...)
	b = appendString(b, header.state)
	b = append(b, `,"valid_for_seconds":`...)
	b = strconv.AppendInt(b, int64(header.validFor), 10)
	b = append(b, `,"time_mode":`...)
	b = appendString(b, header.timeMode)
	b = append(b, `,"minute_unit":`...)
	b = appendString(b, header.minuteUnit)
	b = append(b, `,"departures":[`...)
	for i, row := range rows {
		if i > 0 {
			b = append(b, ',')
		}
		style := linestyle.For(row.Line, row.Product)
		b = append(b, `{"line":`...)
		b = appendString(b, truncate(row.Line, maxLine))
		b = append(b, `,"destination":`...)
		b = appendString(b, truncate(row.Destination, maxDestination))
		b = append(b, `,"station":`...)
		b = appendString(b, truncate(row.Station, maxStation))
		b = append(b, `,"time":`...)
		b = appendString(b, row.Time)
		b = append(b, `,"departure_epoch":`...)
		b = strconv.AppendInt(b, row.DepartureTime.Unix(), 10)
		b = append(b, `,"cancelled":`...)
		b = strconv.AppendBool(b, row.Cancelled)
		b = append(b, `,"delay_seconds":`...)
		b = strconv.AppendInt(b, int64(row.DelaySeconds), 10)
		b = append(b, `,"background":`...)
		b = strconv.AppendUint(b, uint64(style.Background), 10)
		b = append(b, `,"foreground":`...)
		b = strconv.AppendUint(b, uint64(style.Foreground), 10)
		b = append(b, `,"shape":`...)
		b = appendString(b, string(style.Shape))
		b = append(b, '}')
	}
	return append(b, "]}"...)
}

// truncate returns the first limit characters of s.
func truncate(s string, limit int) string {
	n := 0
	for i := range s {
		if n == limit {
			return s[:i]
		}
		n++
	}
	return s
}

// appendString appends s as a JSON string. Only the quote, the backslash
// and control characters are escaped; invalid UTF-8 becomes U+FFFD.
func appendString(b []byte, s string) []byte {
	b = append(b, '"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b = append(b, '\\', byte(r))
		case r == '\n':
			b = append(b, '\\', 'n')
		case r == '\r':
			b = append(b, '\\', 'r')
		case r == '\t':
			b = append(b, '\\', 't')
		case r == '\b':
			b = append(b, '\\', 'b')
		case r == '\f':
			b = append(b, '\\', 'f')
		case r < 0x20:
			b = fmt.Appendf(b, `\u%04x`, r)
		default:
			b = utf8.AppendRune(b, r)
		}
	}
	return append(b, '"')
}
