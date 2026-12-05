// Package config reads, validates and stores the configuration of the
// departure board.
//
// A configuration lives in a JSON file that the settings page rewrites. The
// same content travels in exported backups and in the private backups that
// [Store] keeps before every change. All of these documents follow one schema,
// [CurrentSchemaVersion], and one reader checks them: a document of another
// schema version, or one with a field the schema does not have, is rejected.
//
// Rejected input is reported as [*ValidationError], whose message is German
// and meant for the user. Everything else is an error of the operating system.
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/atomicfile"
)

// MaxBytes is the largest configuration document, in any representation,
// that is read or written.
const MaxBytes = 262_144

// Config is a validated configuration in the current schema.
//
// Values are normalized: text that the service uses trimmed is stored
// trimmed, and optional identifiers are empty rather than absent.
type Config struct {
	API           API           `json:"api"`
	Display       Display       `json:"display"`
	NightShutdown NightShutdown `json:"night_shutdown"`
	Stations      []Station     `json:"stations"`
}

// API holds how the Geofox service is queried.
type API struct {
	BaseURL               string  `json:"base_url"`
	Version               int     `json:"version"`
	RefreshSeconds        int     `json:"refresh_seconds"`
	RequestTimeoutSeconds float64 `json:"request_timeout_seconds"`
	MaxDepartures         int     `json:"max_departures"`
	MaxTimeOffsetMinutes  int     `json:"max_time_offset_minutes"`
	MaxStaleAgeMinutes    int     `json:"max_stale_age_minutes"`
}

// Display holds how departures are presented.
type Display struct {
	ShowStationLabel bool `json:"show_station_label"`
	// TimeMode is "countdown" or "departure_time".
	TimeMode string `json:"time_mode"`
	// MinuteUnit is "min", "m" or "none".
	MinuteUnit string `json:"minute_unit"`
}

// NightShutdown is the daily window in which displays stay dark and no
// departures are fetched for them.
type NightShutdown struct {
	Enabled bool `json:"enabled"`
	// Start and End are local times of day written as HH:MM. A window whose
	// start is later than its end spans midnight.
	Start string `json:"start"`
	End   string `json:"end"`
}

// Station is a stop whose departures are shown.
type Station struct {
	Name string `json:"name"`
	City string `json:"city"`
	// ID is the Geofox identifier, or empty while it has not been resolved.
	ID string `json:"id"`
	// Label is the one to three upper-case characters that mark the
	// station's departures on a display.
	Label        string   `json:"label"`
	ServiceTypes []string `json:"serviceTypes"`
	Routes       []Route  `json:"routes"`
}

// Route selects the departures of one line at a station.
type Route struct {
	Line        string `json:"line"`
	Destination string `json:"destination"`
	// LineID, Product and FilterMode are empty when not set.
	LineID  string `json:"line_id"`
	Product string `json:"product"`
	// FilterMode is "direction", "destination" or empty. It is set exactly
	// when FilterStationIDs is not empty.
	FilterMode       string   `json:"filter_mode"`
	FilterStationIDs []string `json:"filter_station_ids"`
}

// Parse reads the content of a configuration file.
//
// The content must follow the current schema exactly: a field that the schema
// does not have is rejected like a value of the wrong type.
func Parse(data []byte) (*Config, error) {
	raw, err := decode(data, MaxBytes)
	if err != nil {
		return nil, err
	}
	return parse(raw)
}

// parseActive reads the content of the active configuration file as [Parse]
// does. Unlike Parse it names a field that the schema does not have: the file
// is the operator's own, and the name tells them what to remove.
func parseActive(data []byte) (*Config, error) {
	config, err := Parse(data)
	var rejection *ValidationError
	if errors.As(err, &rejection) && rejection.unknown != "" {
		return nil, invalid(rejection.Field, "Konfigurationsdatei enthält das unbekannte Feld %q; "+
			"Dateien eines früheren Formats wandelt hvv-anzeiger config-convert um", rejection.unknown)
	}
	return config, err
}

// Load reads the active configuration file at path. Symbolic links are
// followed, so the file may be mounted or aliased.
//
// The file is checked as [Parse] checks its content. A missing file is
// reported as a [*ValidationError] wrapping [fs.ErrNotExist].
func Load(path string) (*Config, error) {
	resolved, err := resolve(path)
	if err != nil {
		return nil, err
	}
	data, err := readFile(resolved, MaxBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, &ValidationError{Message: "Konfiguration nicht gefunden: " + path, cause: fs.ErrNotExist}
	}
	if err != nil {
		return nil, err
	}
	return parseActive(data)
}

// Encode validates config and returns the content of a configuration file:
// indented JSON in the field order of the schema.
func Encode(config *Config) ([]byte, error) {
	normalized, err := normalize(config)
	if err != nil {
		return nil, err
	}
	return encodeFile(normalized.tree(), MaxBytes)
}

// Export validates config and returns it as a backup file for download. The
// backup holds settings only, never credentials.
func Export(config *Config) ([]byte, error) {
	normalized, err := normalize(config)
	if err != nil {
		return nil, err
	}
	return export(normalized)
}

// Import reads a backup made by [Export].
//
// A backup of another schema version, and a configuration file that is not
// wrapped as a backup, are rejected with an error wrapping
// [ErrUnsupportedSchema].
func Import(data []byte) (*Config, error) {
	return importDocument(data)
}

// ImportFile reads the backup file at path as [Import] does.
func ImportFile(path string) (*Config, error) {
	data, err := readFile(path, MaxBytes)
	if err != nil {
		return nil, err
	}
	return Import(data)
}

// Revision identifies a document by its content. A change is only applied to
// the revision it was reviewed against.
func Revision(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Active reports whether the shutdown is enabled and now lies inside the
// window. Only the time of day of now, in its own location, is considered.
func (n NightShutdown) Active(now time.Time) bool {
	start, startOK := clockMinutes(n.Start)
	end, endOK := clockMinutes(n.End)
	if !n.Enabled || !startOK || !endOK {
		return false
	}
	hour, minute, _ := now.Clock()
	current := hour*60 + minute
	if start < end {
		return start <= current && current < end
	}
	return current >= start || current < end
}

// MarshalJSON writes the configuration in the field order of the schema.
// Unset optional identifiers become null and lists are never null.
//
// The result is not validated; use [Encode] to produce a configuration file.
func (c Config) MarshalJSON() ([]byte, error) {
	return appendCompact(nil, c.tree()), nil
}

// MarshalJSON writes the station as [Config.MarshalJSON] does.
func (s Station) MarshalJSON() ([]byte, error) {
	return appendCompact(nil, s.tree()), nil
}

// MarshalJSON writes the route as [Config.MarshalJSON] does.
func (r Route) MarshalJSON() ([]byte, error) {
	return appendCompact(nil, r.tree()), nil
}

// tree returns the configuration as a document of the current schema.
func (c Config) tree() node {
	stations := node{kind: kindList}
	for _, station := range c.Stations {
		stations.items = append(stations.items, station.tree())
	}
	return objectNode(
		member{"api", objectNode(
			member{"base_url", stringNode(c.API.BaseURL)},
			member{"version", intNode(c.API.Version)},
			member{"refresh_seconds", intNode(c.API.RefreshSeconds)},
			member{"request_timeout_seconds", floatNode(c.API.RequestTimeoutSeconds)},
			member{"max_departures", intNode(c.API.MaxDepartures)},
			member{"max_time_offset_minutes", intNode(c.API.MaxTimeOffsetMinutes)},
			member{"max_stale_age_minutes", intNode(c.API.MaxStaleAgeMinutes)},
		)},
		member{"display", objectNode(
			member{"show_station_label", boolNode(c.Display.ShowStationLabel)},
			member{"time_mode", stringNode(c.Display.TimeMode)},
			member{"minute_unit", stringNode(c.Display.MinuteUnit)},
		)},
		member{"night_shutdown", objectNode(
			member{"enabled", boolNode(c.NightShutdown.Enabled)},
			member{"start", stringNode(c.NightShutdown.Start)},
			member{"end", stringNode(c.NightShutdown.End)},
		)},
		member{"stations", stations},
	)
}

func (s Station) tree() node {
	routes := node{kind: kindList}
	for _, route := range s.Routes {
		routes.items = append(routes.items, route.tree())
	}
	return objectNode(
		member{"name", stringNode(s.Name)},
		member{"city", stringNode(s.City)},
		member{"id", optionalNode(s.ID)},
		member{"label", stringNode(s.Label)},
		member{"serviceTypes", stringList(s.ServiceTypes)},
		member{"routes", routes},
	)
}

func (r Route) tree() node {
	return objectNode(
		member{"line", stringNode(r.Line)},
		member{"destination", stringNode(r.Destination)},
		member{"line_id", optionalNode(r.LineID)},
		member{"product", optionalNode(r.Product)},
		member{"filter_mode", optionalNode(r.FilterMode)},
		member{"filter_station_ids", stringList(r.FilterStationIDs)},
	)
}

// optionalNode writes an unset identifier as null.
func optionalNode(value string) node {
	if value == "" {
		return node{}
	}
	return stringNode(value)
}

// readFile reads a regular file of at most limit bytes.
func readFile(path string, limit int) ([]byte, error) {
	data, err := atomicfile.ReadLimited(path, int64(limit))
	switch {
	case errors.Is(err, atomicfile.ErrNotRegular):
		return nil, invalid("", msgNotRegular)
	case errors.Is(err, atomicfile.ErrTooLarge):
		return nil, tooLarge(limit)
	}
	return data, err
}

// resolve makes path absolute and follows symbolic links as far as the path
// exists.
func resolve(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return resolved, nil
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(absolute))
	if err != nil {
		return absolute, nil
	}
	return filepath.Join(dir, filepath.Base(absolute)), nil
}
