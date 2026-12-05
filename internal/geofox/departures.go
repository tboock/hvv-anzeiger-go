package geofox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A Station is a stop to list departures for, together with the routes of
// interest there.
type Station struct {
	Name string
	City string
	// ID is the Geofox station ID, such as "Master:82015". It is required
	// for [Client.Departures].
	ID string
	// Label is a short tag that identifies the station on a shared board.
	Label  string
	Routes []Route
}

// A Route selects departures of one line at a [Station].
type Route struct {
	// Line is the line name as displayed, such as "U2".
	Line string
	// Destination selects departures whose direction contains it, or is
	// contained in it. Empty selects every direction. It is ignored when
	// FilterStationIDs is set.
	Destination string
	// LineID is the Geofox line ID. If set, Geofox filters by it, and
	// departures of other lines with the same name are dropped.
	LineID string
	// FilterStationIDs are stations a departure must still reach. With
	// them, Geofox does the selecting and every direction it returns counts.
	FilterStationIDs []string
}

// A DepartureRequest describes one departure listing.
type DepartureRequest struct {
	Stations []Station
	// Now is the time to list departures from. Its seconds are ignored.
	Now time.Time
	// MaxList is the largest number of departures Geofox may return.
	MaxList int
	// MaxTimeOffsetMinutes is how far ahead of Now departures are listed.
	MaxTimeOffsetMinutes int
}

// A Departure is one upcoming departure.
type Departure struct {
	Line        string
	Destination string
	// Time is the expected departure, including the delay, in the
	// timetable's time zone.
	Time         time.Time
	DelaySeconds int
	Cancelled    bool
	// StationLabel is the label of the station the departure belongs to. It
	// is empty if more than one requested station matches.
	StationLabel string
	// Product is the kind of vehicle, such as "UBAHN" or "BUS", or "UNKNOWN".
	// [ProductLabel] turns it into a display name.
	Product string
}

type departureListRequest struct {
	Version       int             `json:"version"`
	Language      string          `json:"language"`
	Time          requestTime     `json:"time"`
	MaxList       int             `json:"maxList"`
	MaxTimeOffset int             `json:"maxTimeOffset"`
	UseRealtime   bool            `json:"useRealtime"`
	Filter        []serviceFilter `json:"filter,omitempty"`
	Station       *stationName    `json:"station,omitempty"`
	Stations      []stationName   `json:"stations,omitzero"`
}

type requestTime struct {
	Date string `json:"date"`
	Time string `json:"time"`
}

type serviceFilter struct {
	ServiceID   string   `json:"serviceID"`
	ServiceName string   `json:"serviceName"`
	StationIDs  []string `json:"stationIDs,omitempty"`
}

// stationName is the GTI "SDName" of a station.
type stationName struct {
	Name string `json:"name"`
	City string `json:"city"`
	ID   string `json:"id,omitempty"`
	Type string `json:"type"`
}

// Departures lists the departures at req.Stations that match one of their
// routes, ordered by departure time.
//
// Entries of the response that are malformed are skipped. An error that is
// not an [*Error] means that a station lacks its ID.
func (c *Client) Departures(ctx context.Context, req DepartureRequest) ([]Departure, error) {
	reference := req.Now.Truncate(time.Minute).In(c.zone)
	payload := departureListRequest{
		Version:  c.version,
		Language: "de",
		Time: requestTime{
			Date: reference.Format("02.01.2006"),
			Time: reference.Format("15:04"),
		},
		MaxList:       req.MaxList,
		MaxTimeOffset: req.MaxTimeOffsetMinutes,
		UseRealtime:   true,
		Filter:        serviceFilters(req.Stations),
	}
	names := make([]stationName, 0, len(req.Stations))
	for _, station := range req.Stations {
		if station.ID == "" {
			return nil, fmt.Errorf("station %q has no Geofox ID", station.Name)
		}
		names = append(names, stationName{Name: station.Name, City: station.City, ID: station.ID, Type: "STATION"})
	}
	if len(names) == 1 {
		payload.Station = &names[0]
	} else {
		payload.Stations = names
	}

	root, err := c.call(ctx, "departureList", payload)
	if err != nil {
		return nil, err
	}
	raw := root["departures"]
	if !isTruthy(raw) {
		return nil, nil
	}
	entries, ok := elements(raw)
	if !ok {
		return nil, &Error{message: "Geofox liefert keine gültige Abfahrtsliste", detail: "departures is not a list"}
	}

	matchers := newStationMatchers(req.Stations)
	byID := make(map[string]*stationMatcher, len(matchers))
	for i := range matchers {
		if id := matchers[i].station.ID; id != "" {
			byID[id] = &matchers[i]
		}
	}
	var departures []Departure
	for _, entry := range entries {
		departure, reason := c.departure(entry, reference, matchers, byID)
		switch reason {
		case "":
			departures = append(departures, departure)
		case skipUnmatched:
		default:
			c.log.Warn("skipping departure", "reason", reason)
		}
	}
	slices.SortStableFunc(departures, func(a, b Departure) int { return a.Time.Compare(b.Time) })
	return departures, nil
}

// Reasons for which departure skips an entry.
const (
	skipUnmatched = "no requested route matches"
	skipNoObject  = "entry is not an object"
	skipNoLine    = "line is not an object"
	skipNoTime    = "time offset or delay is not a number"
)

// departure interprets one entry of the departure list. A non-empty reason
// tells why the entry does not yield a departure.
func (c *Client) departure(entry json.RawMessage, reference time.Time, matchers []stationMatcher, byID map[string]*stationMatcher) (_ Departure, reason string) {
	var raw struct {
		Line       json.RawMessage `json:"line"`
		Station    json.RawMessage `json:"station"`
		TimeOffset json.RawMessage `json:"timeOffset"`
		Delay      json.RawMessage `json:"delay"`
		Cancelled  json.RawMessage `json:"cancelled"`
	}
	if !isObject(entry) || json.Unmarshal(entry, &raw) != nil {
		return Departure{}, skipNoObject
	}
	var line struct {
		ID          json.RawMessage `json:"id"`
		Name        json.RawMessage `json:"name"`
		Direction   json.RawMessage `json:"direction"`
		Type        json.RawMessage `json:"type"`
		VehicleType json.RawMessage `json:"vehicleType"`
	}
	if isTruthy(raw.Line) {
		if !isObject(raw.Line) || json.Unmarshal(raw.Line, &line) != nil {
			return Departure{}, skipNoLine
		}
	}
	name, direction := textOf(line.Name), textOf(line.Direction)
	lineID := ""
	if isTruthy(line.ID) {
		lineID = safeText(textOf(line.ID), 160)
	}
	product := line.Type
	if !isTruthy(product) {
		product = line.VehicleType
	}

	var station struct {
		ID json.RawMessage `json:"id"`
	}
	if isObject(raw.Station) {
		// A malformed station only loses the hint which station is meant.
		json.Unmarshal(raw.Station, &station)
	}
	normalizedName, normalizedDirection := Normalize(name), Normalize(direction)
	var matching []*stationMatcher
	if selected := byID[stringOf(station.ID)]; selected != nil {
		if selected.matches(normalizedName, normalizedDirection, lineID) {
			matching = append(matching, selected)
		}
	} else {
		for i := range matchers {
			if matchers[i].matches(normalizedName, normalizedDirection, lineID) {
				matching = append(matching, &matchers[i])
			}
		}
	}
	if len(matching) == 0 {
		return Departure{}, skipUnmatched
	}

	offset, ok := wholeNumber(raw.TimeOffset)
	if !ok {
		return Departure{}, skipNoTime
	}
	delay := 0
	if isTruthy(raw.Delay) {
		if delay, ok = wholeNumber(raw.Delay); !ok {
			return Departure{}, skipNoTime
		}
	}
	label := ""
	if len(matching) == 1 {
		label = matching[0].station.Label
	}
	return Departure{
		Line:         name,
		Destination:  direction,
		Time:         reference.Add(time.Duration(offset)*time.Minute + time.Duration(delay)*time.Second).In(c.zone),
		DelaySeconds: delay,
		Cancelled:    bytes.Equal(bytes.TrimSpace(raw.Cancelled), []byte("true")),
		StationLabel: label,
		Product:      productOf(product),
	}, ""
}

// stringOf returns the value of a JSON string, or "" for any other value.
func stringOf(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '"' {
		return ""
	}
	return textOf(raw)
}

// maxWholeNumber bounds time offsets and delays so that they can be turned
// into durations without overflow: about four years of minutes.
const maxWholeNumber = 1 << 21

// wholeNumber returns the integer a JSON number stands for; a fraction is
// cut off. It reports false for anything but a number of plausible size.
func wholeNumber(raw json.RawMessage) (int, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || !(raw[0] == '-' || (raw[0] >= '0' && raw[0] <= '9')) {
		return 0, false
	}
	value, err := strconv.ParseFloat(string(raw), 64)
	if err != nil || math.Abs(value) > maxWholeNumber {
		return 0, false
	}
	return int(math.Trunc(value)), true
}

// serviceFilters builds the line filters Geofox applies on its side: one for
// each distinct combination of a line ID and the stations still to reach.
func serviceFilters(stations []Station) []serviceFilter {
	var filters []serviceFilter
	seen := make(map[string]bool)
	for _, station := range stations {
		for _, route := range station.Routes {
			if route.LineID == "" {
				continue
			}
			var key strings.Builder
			for _, part := range append([]string{route.LineID}, route.FilterStationIDs...) {
				key.WriteString(strconv.Quote(part))
			}
			if seen[key.String()] {
				continue
			}
			seen[key.String()] = true
			filters = append(filters, serviceFilter{
				ServiceID:   route.LineID,
				ServiceName: route.Line,
				StationIDs:  route.FilterStationIDs,
			})
		}
	}
	return filters
}

// A stationMatcher decides which departures belong to a station, with the
// names of its routes normalized once.
type stationMatcher struct {
	station *Station
	routes  []normalizedRoute
}

type normalizedRoute struct {
	line        string
	destination string
	lineID      string
	filtered    bool
}

func newStationMatchers(stations []Station) []stationMatcher {
	matchers := make([]stationMatcher, len(stations))
	for i := range stations {
		matchers[i] = stationMatcher{station: &stations[i], routes: normalizeRoutes(stations[i].Routes)}
	}
	return matchers
}

func normalizeRoutes(routes []Route) []normalizedRoute {
	normalized := make([]normalizedRoute, len(routes))
	for i, route := range routes {
		normalized[i] = normalizedRoute{
			line:        Normalize(route.Line),
			destination: Normalize(route.Destination),
			lineID:      route.LineID,
			filtered:    len(route.FilterStationIDs) > 0,
		}
	}
	return normalized
}

// matches reports whether a departure with the given normalized line name
// and direction, and the given line ID if Geofox sent one, belongs to one of
// the station's routes.
func (m *stationMatcher) matches(line, direction, lineID string) bool {
	return routesMatch(m.routes, line, direction, lineID)
}

func routesMatch(routes []normalizedRoute, line, direction, lineID string) bool {
	for _, route := range routes {
		if route.lineID != "" && lineID != "" && route.lineID != lineID {
			continue
		}
		if route.line != line {
			continue
		}
		if route.filtered || route.destination == "" ||
			strings.Contains(direction, route.destination) || strings.Contains(route.destination, direction) {
			return true
		}
	}
	return false
}
