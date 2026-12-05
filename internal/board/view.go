package board

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
	"unicode/utf16"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

// A View is the departure board at one moment, as data. Rendering it as a
// page or as JSON is up to the caller.
type View struct {
	// Rows are the departures to show, soonest first. Rows is empty while
	// the data is too old to show. In a View from a Service it is never
	// nil, so that it encodes as a JSON list.
	Rows []Row
	// Error is a German sentence about the last failed fetch, or empty.
	Error string
	// DataAge is the time since the last successful fetch.
	DataAge Age
	// LastUpdated is the time of the last successful fetch, or zero.
	LastUpdated time.Time
	// LastUpdatedLabel is LastUpdated for display, or a German note that
	// there is no data.
	LastUpdatedLabel string
	// MaxAgeSeconds is the age at which departures are no longer shown.
	MaxAgeSeconds int
	// RetryInSeconds is the time until the next fetch may happen, at
	// least 1.
	RetryInSeconds int
	// Expired reports that the data reached MaxAgeSeconds.
	Expired bool
	// Stale reports that the data is older than expected or that the last
	// fetch failed.
	Stale bool
	// State is a German sentence that sums up freshness and errors.
	State string
	// Signal identifies the delays and cancellations among Rows. Clients
	// compare it with the previous value to notice a change; its content is
	// a JSON list, but only equality matters.
	Signal string
	// ChangeSummary is a German sentence to announce when Signal changed.
	ChangeSummary string
}

// Age is a span of whole seconds that may be unknown.
type Age struct {
	Seconds int
	// Known reports whether Seconds is meaningful.
	Known bool
}

// MarshalJSON writes the seconds, or null if the age is not known.
func (a Age) MarshalJSON() ([]byte, error) {
	if !a.Known {
		return []byte("null"), nil
	}
	return strconv.AppendInt(nil, int64(a.Seconds), 10), nil
}

// A Row is one departure prepared for display.
type Row struct {
	Line string
	// Product is the kind of vehicle, such as "UBAHN", or empty if it is
	// not known.
	Product     string
	Destination string
	// Station is the label of the departure's station, or empty if labels
	// are switched off.
	Station string
	// Time is the departure as HH:MM.
	Time string
	// DepartureTime is the expected departure, including the delay.
	DepartureTime time.Time
	// DisplayTime is the text to show: a countdown such as "5 min", the
	// clock time, "sofort" or, for a cancelled departure, "AUS".
	DisplayTime string
	// Minutes is the countdown in whole minutes, rounded up.
	Minutes int
	// TimeMode is the configured "countdown" or "departure_time".
	TimeMode     string
	DelaySeconds int
	Cancelled    bool
}

// MarshalJSON writes the row with the field names and order of the public
// API. An empty product becomes null, and the departure time is written as
// [Timestamp] does.
func (r Row) MarshalJSON() ([]byte, error) {
	var product *string
	if r.Product != "" {
		product = &r.Product
	}
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	// Whether "<" is escaped is the business of whoever embeds the row.
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(struct {
		Line          string  `json:"line"`
		Product       *string `json:"product"`
		Destination   string  `json:"destination"`
		Station       string  `json:"station"`
		Time          string  `json:"time"`
		DepartureTime string  `json:"departure_time"`
		DisplayTime   string  `json:"display_time"`
		Minutes       int     `json:"minutes"`
		TimeMode      string  `json:"time_mode"`
		DelaySeconds  int     `json:"delay_seconds"`
		Cancelled     bool    `json:"cancelled"`
	}{
		Line:          r.Line,
		Product:       product,
		Destination:   r.Destination,
		Station:       r.Station,
		Time:          r.Time,
		DepartureTime: Timestamp(r.DepartureTime),
		DisplayTime:   r.DisplayTime,
		Minutes:       r.Minutes,
		TimeMode:      r.TimeMode,
		DelaySeconds:  r.DelaySeconds,
		Cancelled:     r.Cancelled,
	})
	if err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// Timestamp formats t as the API writes times: ISO 8601 in t's own location
// with a numeric offset such as "+02:00", and with microseconds only if they
// are not zero.
func Timestamp(t time.Time) string {
	layout := "2006-01-02T15:04:05"
	if t.Nanosecond()/int(time.Microsecond) != 0 {
		layout += ".000000"
	}
	return t.Format(layout + "-07:00")
}

// view describes st at the time now for the configuration cfg.
func (s *Service) view(cfg *config.Config, st *state, now time.Time) View {
	maxAge := cfg.API.MaxStaleAgeMinutes * 60
	v := View{
		Error:            st.errText,
		LastUpdated:      st.lastUpdated,
		LastUpdatedLabel: "Noch kein erfolgreicher Abruf",
		MaxAgeSeconds:    maxAge,
		RetryInSeconds:   retryIn(st.nextFetch, now),
	}
	if !st.lastUpdated.IsZero() {
		v.DataAge = Age{Seconds: ageSeconds(st.lastUpdated, now), Known: true}
		v.LastUpdatedLabel = st.lastUpdated.Format("02.01.2006 15:04:05")
	}
	v.Stale = st.errText != "" || isStale(cfg, v.DataAge)
	v.Expired = v.DataAge.Known && v.DataAge.Seconds >= maxAge
	visible := visibleDepartures(st.departures, now, st.lastUpdated, v.Stale, cfg.API.MaxStaleAgeMinutes)
	if len(visible) > cfg.API.MaxDepartures {
		visible = visible[:cfg.API.MaxDepartures]
	}
	v.Rows = rows(visible, now.Truncate(time.Minute), cfg.Display, s.loc)
	v.State = stateText(v.Stale, v.Error, v.Expired, v.RetryInSeconds)
	v.Signal = signal(v.Rows)
	v.ChangeSummary = changeSummary(v.Rows)
	return v
}

// unavailableView is the board while the configuration cannot be read.
func unavailableView() View {
	const problem = "Konfiguration oder Datenquelle nicht verfügbar."
	return View{
		Rows:             []Row{},
		Error:            problem,
		LastUpdatedLabel: "Kein gültiger Datenstand",
		MaxAgeSeconds:    300,
		RetryInSeconds:   60,
		Stale:            true,
		State:            stateText(true, problem, false, 60),
		Signal:           signal(nil),
		ChangeSummary:    changeSummary(nil),
	}
}

// ageSeconds returns the whole seconds from since until now, never negative.
func ageSeconds(since, now time.Time) int {
	return max(0, int(now.Sub(since)/time.Second))
}

// retryIn returns the whole seconds from now until next, rounded up and at
// least 1.
func retryIn(next, now time.Time) int {
	return max(1, int((next.Sub(now)+time.Second-1)/time.Second))
}

// rows prepares departures for display at the time now, which the caller has
// truncated to the minute so that countdowns do not flicker.
func rows(departures []geofox.Departure, now time.Time, display config.Display, loc *time.Location) []Row {
	// An empty list must encode as a JSON list, not as null.
	result := []Row{}
	for _, d := range departures {
		at := d.Time.In(loc)
		station := ""
		if display.ShowStationLabel {
			station = d.StationLabel
		}
		result = append(result, Row{
			Line:          d.Line,
			Product:       d.Product,
			Destination:   d.Destination,
			Station:       station,
			Time:          at.Format("15:04"),
			DepartureTime: at,
			DisplayTime:   displayTime(at, now, display.TimeMode, display.MinuteUnit, d.Cancelled),
			Minutes:       minutesUntil(at, now),
			TimeMode:      display.TimeMode,
			DelaySeconds:  d.DelaySeconds,
			Cancelled:     d.Cancelled,
		})
	}
	return result
}

// stateText sums up the freshness of the board in one German sentence.
func stateText(stale bool, problem string, expired bool, retryInSeconds int) string {
	switch {
	case expired:
		return fmt.Sprintf("Daten veraltet – letzter Stand zu alt; Abfahrten ausgeblendet. Nächster Versuch in %d Sekunden.", retryInSeconds)
	case stale && problem != "":
		return "Daten veraltet. " + problem
	case stale:
		return "Daten veraltet."
	}
	return "Daten aktuell."
}

// signal lists the delayed and cancelled rows as a JSON list of
// [line, destination, time, delay_seconds, cancelled] entries.
//
// Everything outside printable ASCII is escaped. Clients compare the text
// as a whole, so its form must not change: a display that is open during an
// update would otherwise announce a change that did not happen.
func signal(rows []Row) string {
	b := []byte{'['}
	for _, r := range rows {
		if !r.Cancelled && r.DelaySeconds == 0 {
			continue
		}
		if len(b) > 1 {
			b = append(b, ", "...)
		}
		b = append(b, '[')
		b = appendASCIIString(b, r.Line)
		b = append(b, ", "...)
		b = appendASCIIString(b, r.Destination)
		b = append(b, ", "...)
		b = appendASCIIString(b, r.Time)
		b = append(b, ", "...)
		b = strconv.AppendInt(b, int64(r.DelaySeconds), 10)
		b = append(b, ", "...)
		b = strconv.AppendBool(b, r.Cancelled)
		b = append(b, ']')
	}
	return string(append(b, ']'))
}

// changeSummary counts the cancelled and the delayed rows in a German
// sentence.
func changeSummary(rows []Row) string {
	var cancelled, delayed int
	for _, r := range rows {
		if r.Cancelled {
			cancelled++
		}
		if r.DelaySeconds != 0 {
			delayed++
		}
	}
	return fmt.Sprintf("Abfahrtsstatus geändert: %d Ausfälle, %d Verspätungen.", cancelled, delayed)
}

// appendASCIIString appends s as a JSON string in which every character
// outside printable ASCII is escaped, astral characters as surrogate pairs.
func appendASCIIString(b []byte, s string) []byte {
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
		case ' ' <= r && r <= '~':
			b = append(b, byte(r))
		case r > 0xffff:
			high, low := utf16.EncodeRune(r)
			b = fmt.Appendf(b, `\u%04x\u%04x`, high, low)
		default:
			b = fmt.Appendf(b, `\u%04x`, r)
		}
	}
	return append(b, '"')
}
