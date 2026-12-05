package board

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

// Limits for what a person may enter on the settings page, in characters.
const (
	maxQueryLength = 120
	maxCityLength  = 80
	maxIDLength    = 160

	defaultCity = "Hamburg"
)

// An InputError rejects a search term or an identifier that a person
// entered, before Geofox is asked.
type InputError struct {
	// Message explains the rejection in German and is meant to be shown.
	Message string
}

func (e *InputError) Error() string { return e.Message }

// Stations returns up to ten stations that Geofox suggests for query in
// city. An empty city means Hamburg.
//
// A query of fewer than two characters and overlong input are rejected with
// an [*InputError]. A configuration that cannot be read is reported as a
// [*config.ValidationError] and a failure of Geofox as a [*geofox.Error];
// the other lookups report these likewise.
func (s *Service) Stations(ctx context.Context, query, city string) ([]geofox.StationCandidate, error) {
	query = strings.TrimSpace(query)
	city = strings.TrimSpace(city)
	if city == "" {
		city = defaultCity
	}
	if utf8.RuneCountInString(query) < 2 {
		return nil, &InputError{Message: "Bitte mindestens zwei Zeichen eingeben"}
	}
	if utf8.RuneCountInString(query) > maxQueryLength || utf8.RuneCountInString(city) > maxCityLength {
		return nil, &InputError{Message: "Suchbegriff oder Stadt ist zu lang"}
	}
	client, err := s.Client(geofox.Credentials{})
	if err != nil {
		return nil, err
	}
	return client.FindStations(ctx, query, city)
}

// Lines returns the lines that call at the station with the given Geofox ID.
//
// The first lookup downloads the line catalog of the whole network, which
// takes a few seconds; the catalog then stays in memory until it has not
// been used for fifteen minutes.
func (s *Service) Lines(ctx context.Context, stationID string) ([]geofox.LineOption, error) {
	stationID, err := checkID(stationID, "Geofox-ID")
	if err != nil {
		return nil, err
	}
	catalog, err := s.catalogFor(ctx, geofox.Credentials{})
	if err != nil {
		return nil, err
	}
	return catalog.LinesAt(stationID), nil
}

// Routes returns the ways the line with the given ID continues from the
// station. A line that does not call at the station is rejected with an
// [*InputError].
func (s *Service) Routes(ctx context.Context, stationID, lineID string) ([]geofox.RouteOption, error) {
	stationID, err := checkID(stationID, "Geofox-ID")
	if err != nil {
		return nil, err
	}
	lineID, err = checkID(lineID, "Linien-ID")
	if err != nil {
		return nil, err
	}
	catalog, err := s.catalogFor(ctx, geofox.Credentials{})
	if err != nil {
		return nil, err
	}
	return routeOptions(catalog, stationID, lineID)
}

// RouteStations returns the stations the line still reaches from the
// station, at most 80. A non-empty query keeps the stations whose name
// contains it.
func (s *Service) RouteStations(ctx context.Context, stationID, lineID, query string) ([]geofox.Stop, error) {
	stationID, err := checkID(stationID, "Geofox-ID")
	if err != nil {
		return nil, err
	}
	lineID, err = checkID(lineID, "Linien-ID")
	if err != nil {
		return nil, err
	}
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) > maxQueryLength {
		return nil, &InputError{Message: "Suchbegriff ist zu lang"}
	}
	catalog, err := s.catalogFor(ctx, geofox.Credentials{})
	if err != nil {
		return nil, err
	}
	options, err := routeOptions(catalog, stationID, lineID)
	if err != nil {
		return nil, err
	}
	return geofox.RouteStations(options, query), nil
}

// routeOptions returns the route options of a line that calls at the
// station.
func routeOptions(catalog *geofox.Catalog, stationID, lineID string) ([]geofox.RouteOption, error) {
	serves := slices.ContainsFunc(catalog.LinesAt(stationID), func(line geofox.LineOption) bool {
		return line.ID == lineID
	})
	if !serves {
		return nil, &InputError{Message: "Linie ist an dieser Haltestelle nicht verfügbar"}
	}
	return catalog.RouteOptions(stationID, lineID), nil
}

// checkID returns the trimmed identifier, or an InputError that names it
// with label if it is empty, overlong or contains a line break.
func checkID(value, label string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || utf8.RuneCountInString(value) > maxIDLength || strings.ContainsAny(value, "\r\n\x00") {
		return "", &InputError{Message: label + " ist ungültig"}
	}
	return value, nil
}

// catalogFor returns the line catalog, downloading it if it is not in
// memory. creds is passed to [Service.Client].
//
// The configuration and the credentials are checked even if the catalog is
// already loaded, so that a lookup never succeeds with a setup that could
// not have produced it.
func (s *Service) catalogFor(ctx context.Context, creds geofox.Credentials) (*geofox.Catalog, error) {
	client, err := s.Client(creds)
	if err != nil {
		return nil, err
	}
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	if s.catalog == nil {
		// Everyone waiting for the lock benefits from the download, so it
		// must not end with the request that happened to start it.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), catalogBudget)
		defer cancel()
		catalog, err := client.Lines(ctx)
		if err != nil {
			return nil, err
		}
		s.catalog = catalog
	}
	s.catalogUsed = time.Now()
	if s.catalogTimer == nil {
		s.catalogTimer = time.AfterFunc(catalogIdle, s.dropIdleCatalog)
	} else {
		s.catalogTimer.Reset(catalogIdle)
	}
	return s.catalog, nil
}

// dropIdleCatalog releases the catalog if it was not used for catalogIdle.
func (s *Service) dropIdleCatalog() {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	if time.Since(s.catalogUsed) >= catalogIdle {
		s.catalog = nil
	}
}
