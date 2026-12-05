package config

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxRouteFilterStations bounds the stop filter of one route.
const maxRouteFilterStations = 200

const msgBaseURL = "api.base_url muss eine HTTPS-URL auf gti.geofox.de ohne " +
	"Zugangsdaten, Query oder Fragment sein"

// build validates a document and returns it as a Config with normalized
// values. The document must come from a schema reader and be projected to the
// current schema: all sections exist, optional settings carry their defaults
// and every value has the JSON kind its field allows.
//
// The checks run in a fixed order, because the first failure is what the user
// gets to see: api, display, night_shutdown, then each station with its
// routes, then the rules across stations.
func build(doc node) (*Config, error) {
	api, _ := doc.lookup("api")
	display, _ := doc.lookup("display")
	night, _ := doc.lookup("night_shutdown")
	stations, _ := doc.lookup("stations")

	var config Config
	if err := buildAPI(api, &config.API); err != nil {
		return nil, err
	}
	if err := buildDisplay(display, &config.Display); err != nil {
		return nil, err
	}
	if err := buildNightShutdown(night, &config.NightShutdown); err != nil {
		return nil, err
	}
	labels := make(map[string]bool)
	for i, raw := range stations.items {
		station, err := buildStation(raw, fmt.Sprintf("stations[%d]", i))
		if err != nil {
			return nil, err
		}
		labels[station.Label] = true
		config.Stations = append(config.Stations, station)
	}
	if len(config.Stations) == 0 {
		return nil, invalid("stations", "Mindestens eine Haltestelle muss konfiguriert sein")
	}
	if len(labels) != len(config.Stations) {
		return nil, invalid("stations", "stations[].label muss pro Haltestelle eindeutig sein")
	}
	return &config, nil
}

func buildAPI(raw node, api *API) error {
	baseURL, ok := raw.lookup("base_url")
	if !ok {
		return invalid("api.base_url", "Pflichtfeld api.base_url fehlt")
	}
	var err error
	if api.BaseURL, err = geofoxBaseURL(baseURL.text); err != nil {
		return err
	}
	for _, field := range []struct {
		name   string
		target *int
	}{
		{"version", &api.Version},
		{"refresh_seconds", &api.RefreshSeconds},
		{"max_departures", &api.MaxDepartures},
		{"max_time_offset_minutes", &api.MaxTimeOffsetMinutes},
		{"max_stale_age_minutes", &api.MaxStaleAgeMinutes},
	} {
		value, _ := raw.lookup(field.name)
		if *field.target, err = strconv.Atoi(value.literal); err != nil {
			// Only reachable with numbers beyond the range of int.
			return invalid("api."+field.name, msgInvalidValues)
		}
	}
	timeout, _ := raw.lookup("request_timeout_seconds")
	api.RequestTimeoutSeconds, err = timeout.number()
	if err != nil && timeout.kind == kindInt {
		// An integer too large for a float64; a fraction that overflows
		// arrives here as infinity and fails the range check below.
		return invalid("api.request_timeout_seconds", msgInvalidValues)
	}
	switch {
	case api.RefreshSeconds < 15:
		return invalid("api.refresh_seconds", "api.refresh_seconds muss mindestens 15 sein")
	case api.MaxDepartures < 1 || api.MaxDepartures > 5:
		return invalid("api.max_departures", "api.max_departures muss zwischen 1 und 5 liegen")
	case math.IsInf(api.RequestTimeoutSeconds, 0) || !(api.RequestTimeoutSeconds > 0):
		return invalid("api.request_timeout_seconds", "api.request_timeout_seconds muss größer als 0 sein")
	case api.MaxTimeOffsetMinutes <= 0:
		return invalid("api.max_time_offset_minutes", "api.max_time_offset_minutes muss größer als 0 sein")
	case api.MaxStaleAgeMinutes <= 0:
		return invalid("api.max_stale_age_minutes", "api.max_stale_age_minutes muss größer als 0 sein")
	}
	return nil
}

func buildDisplay(raw node, display *Display) error {
	showLabel, _ := raw.lookup("show_station_label")
	timeMode, _ := raw.lookup("time_mode")
	minuteUnit, _ := raw.lookup("minute_unit")
	display.ShowStationLabel = showLabel.boolean
	display.TimeMode = trimSpace(timeMode.text)
	display.MinuteUnit = trimSpace(minuteUnit.text)
	switch display.TimeMode {
	case "countdown", "departure_time":
	default:
		return invalid("display.time_mode", "display.time_mode muss countdown oder departure_time sein")
	}
	switch display.MinuteUnit {
	case "min", "m", "none":
	default:
		return invalid("display.minute_unit", "display.minute_unit muss min, m oder none sein")
	}
	return nil
}

func buildNightShutdown(raw node, night *NightShutdown) error {
	enabled, _ := raw.lookup("enabled")
	start, _ := raw.lookup("start")
	end, _ := raw.lookup("end")
	night.Enabled = enabled.boolean
	night.Start, night.End = start.text, end.text
	if _, ok := clockMinutes(night.Start); !ok {
		return invalid("night_shutdown.start", "night_shutdown.start muss als HH:MM angegeben werden")
	}
	if _, ok := clockMinutes(night.End); !ok {
		return invalid("night_shutdown.end", "night_shutdown.end muss als HH:MM angegeben werden")
	}
	if night.Start == night.End {
		return invalid("night_shutdown.end", "night_shutdown.start und night_shutdown.end müssen verschieden sein")
	}
	return nil
}

// clockMinutes parses a time of day written as HH:MM and returns the minutes
// since midnight.
func clockMinutes(s string) (int, bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	for _, i := range []int{0, 1, 3, 4} {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	hours := int(s[0]-'0')*10 + int(s[1]-'0')
	minutes := int(s[3]-'0')*10 + int(s[4]-'0')
	if hours > 23 || minutes > 59 {
		return 0, false
	}
	return hours*60 + minutes, true
}

func buildStation(raw node, path string) (Station, error) {
	var station Station
	name, ok := raw.lookup("name")
	if !ok {
		return station, invalid(path+".name", "Pflichtfeld %s.name fehlt", path)
	}
	station.Name = name.text
	label, _ := raw.lookup("label")
	if label.text == "" {
		label.text = firstRune(station.Name)
	}
	station.Label = labelText(label.text)
	if n := utf8.RuneCountInString(station.Label); n < 1 || n > 3 {
		return station, invalid(path+".label", "%s.label muss zwischen 1 und 3 Zeichen lang sein", path)
	}
	routes, _ := raw.lookup("routes")
	for _, rawRoute := range routes.items {
		route, err := buildRoute(rawRoute, path+".routes")
		if err != nil {
			return station, err
		}
		station.Routes = append(station.Routes, route)
	}
	if len(station.Routes) == 0 {
		return station, invalid(path+".routes", "%s.routes darf nicht leer sein", path)
	}
	city, _ := raw.lookup("city")
	id, _ := raw.lookup("id")
	types, _ := raw.lookup("serviceTypes")
	station.City = city.text
	station.ID = id.text
	for _, item := range types.items {
		station.ServiceTypes = append(station.ServiceTypes, item.text)
	}
	return station, nil
}

func buildRoute(raw node, path string) (Route, error) {
	var route Route
	line, ok := raw.lookup("line")
	if !ok {
		return route, invalid(path+".line", "Pflichtfeld %s.line fehlt", path)
	}
	destination, _ := raw.lookup("destination")
	lineID, _ := raw.lookup("line_id")
	product, _ := raw.lookup("product")
	filterMode, _ := raw.lookup("filter_mode")
	filterIDs, _ := raw.lookup("filter_station_ids")
	route.Line = trimSpace(line.text)
	route.Destination = trimSpace(destination.text)
	route.LineID = trimSpace(lineID.text)
	route.Product = trimSpace(product.text)
	route.FilterMode = trimSpace(filterMode.text)
	if route.Line == "" || (route.Destination == "" && route.LineID == "") {
		return route, invalid(path+".destination", "%s.destination oder line_id muss gesetzt sein", path)
	}
	switch route.FilterMode {
	case "", "direction", "destination":
	default:
		return route, invalid(path+".filter_mode", "%s.filter_mode muss direction oder destination sein", path)
	}
	if len(filterIDs.items) > maxRouteFilterStations {
		return route, invalid(path+".filter_station_ids", "%s.filter_station_ids enthält zu viele Haltestellen", path)
	}
	for _, item := range filterIDs.items {
		if id := trimSpace(item.text); id != "" {
			route.FilterStationIDs = append(route.FilterStationIDs, id)
		}
	}
	if route.FilterMode != "" && len(route.FilterStationIDs) == 0 {
		return route, invalid(path+".filter_station_ids", "%s.filter_station_ids muss für einen Filter gesetzt sein", path)
	}
	if len(route.FilterStationIDs) > 0 && route.FilterMode == "" {
		return route, invalid(path+".filter_mode", "%s.filter_mode muss für filter_station_ids gesetzt sein", path)
	}
	return route, nil
}

// geofoxBaseURL checks that value names the official Geofox endpoint over
// HTTPS and returns it without trailing slashes.
//
// The URL is taken apart by hand instead of with net/url: which message the
// user sees depends on distinctions (an unparsable port versus a wrong one)
// that net/url only exposes in its error text.
func geofoxBaseURL(value string) (string, error) {
	const field = "api.base_url"
	base := strings.TrimRight(value, "/")
	rest := base
	// White space and control characters are never part of a usable URL.
	for i := 0; i < len(rest); i++ {
		if rest[i] <= ' ' || rest[i] == 0x7f {
			return "", invalid(field, msgBaseURL)
		}
	}
	scheme := ""
	if i := strings.IndexByte(rest, ':'); i > 0 && isScheme(rest[:i]) {
		scheme, rest = strings.ToLower(rest[:i]), rest[i+1:]
	}
	authority := ""
	if strings.HasPrefix(rest, "//") {
		authority, rest = rest[2:], ""
		if i := strings.IndexAny(authority, "/?#"); i >= 0 {
			authority, rest = authority[:i], authority[i:]
		}
	}
	if strings.ContainsAny(authority, "[]") {
		return "", invalid(field, "api.base_url ist keine gültige URL")
	}
	_, hostPort, hasUser := cutLast(authority, "@")
	host, port, _ := strings.Cut(hostPort, ":")
	portNumber := 443
	if port != "" {
		var err error
		portNumber, err = strconv.Atoi(port)
		if err != nil || !isDigits(port) || portNumber > 65535 {
			return "", invalid(field, "api.base_url ist keine gültige URL")
		}
	}
	if scheme != "https" || !strings.EqualFold(host, "gti.geofox.de") || portNumber != 443 ||
		hasUser || strings.ContainsAny(rest, "?#") {
		return "", invalid(field, msgBaseURL)
	}
	return base, nil
}

// cutLast splits s around the last occurrence of sep. Without sep, after is
// all of s, as needed to separate optional user information from a host.
func cutLast(s, sep string) (before, after string, found bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return "", s, false
	}
	return s[:i], s[i+len(sep):], true
}

func isScheme(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !letter && (i == 0 || !strings.ContainsRune("0123456789+-.", rune(c))) {
			return false
		}
	}
	return true
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
