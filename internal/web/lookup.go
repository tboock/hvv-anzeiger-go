package web

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/board"
	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

// German messages for failures that have no message of their own.
const (
	msgConfigMissing = "Die Konfigurationsdatei fehlt. Eine Sicherung wiederherstellen oder importieren."
	msgLookupFailed  = "Konfiguration oder Datenquelle nicht verfügbar."
)

// geofoxStatus returns the status that tells a client of this server what a
// failed Geofox request means for it.
func geofoxStatus(e *geofox.Error) int {
	switch {
	case e.HTTPStatus == http.StatusTooManyRequests:
		return http.StatusTooManyRequests
	case e.HTTPStatus == http.StatusUnauthorized || e.HTTPStatus == http.StatusForbidden:
		// Not the client's credentials were refused, but ours.
		return http.StatusBadGateway
	case e.Kind == geofox.KindTemporary,
		e.HTTPStatus == http.StatusInternalServerError,
		e.HTTPStatus == http.StatusServiceUnavailable:
		return http.StatusServiceUnavailable
	}
	return http.StatusBadRequest
}

// A failure is how an error of the board is reported to a client.
type failure struct {
	status  int
	message string // German
	// retryAfter is the pause the timetable service asked for, or zero.
	retryAfter time.Duration
}

// lookupFailure translates an error of a board lookup.
func (s *Server) lookupFailure(err error) failure {
	var service *geofox.Error
	var input *board.InputError
	var invalid *config.ValidationError
	switch {
	case errors.As(err, &service):
		return failure{status: geofoxStatus(service), message: service.UserMessage(), retryAfter: service.RetryAfter}
	case errors.As(err, &input):
		return failure{status: http.StatusBadRequest, message: input.Message}
	case errors.Is(err, fs.ErrNotExist):
		// The message of the error names a local path.
		return failure{status: http.StatusBadRequest, message: msgConfigMissing}
	case errors.As(err, &invalid):
		return failure{status: http.StatusBadRequest, message: invalid.Message}
	}
	s.log.Error("board lookup failed", "error", err)
	return failure{status: http.StatusBadRequest, message: msgLookupFailed}
}

// lookupError answers a failed lookup with an empty list under key and the
// message, which is the shape the settings page expects.
func (s *Server) lookupError(w http.ResponseWriter, key string, err error) {
	f := s.lookupFailure(err)
	message, encodeErr := json.Marshal(f.message)
	if encodeErr != nil {
		message = []byte(`""`) // a string always encodes
	}
	setRetryAfter(w, f.retryAfter)
	writeJSONBytes(w, f.status, []byte(`{"`+key+`":[],"error":`+string(message)+`}`))
}

// firstValue returns the first non-empty value of a query parameter.
func firstValue(query url.Values, name string) string {
	for _, value := range query[name] {
		if value != "" {
			return value
		}
	}
	return ""
}

// The JSON forms of the lookups, in the shape the settings page expects.
type (
	stationDocument struct {
		Name         string   `json:"name"`
		City         string   `json:"city"`
		ID           string   `json:"id"`
		CombinedName string   `json:"combinedName"`
		ServiceTypes []string `json:"serviceTypes"`
	}
	lineDocument struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		Product      string `json:"product"`
		ProductLabel string `json:"productLabel"`
		Carrier      string `json:"carrier"`
	}
	stopDocument struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	routeDocument struct {
		Label      string         `json:"label"`
		StationIDs []string       `json:"stationIds"`
		Stations   []stopDocument `json:"stations"`
	}
)

func stopDocuments(stops []geofox.Stop) []stopDocument {
	docs := make([]stopDocument, 0, len(stops))
	for _, stop := range stops {
		docs = append(docs, stopDocument(stop))
	}
	return docs
}

// suggestStations answers the station search of the settings page.
func (s *Server) suggestStations(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	stations, err := s.board.Stations(r.Context(), firstValue(query, "q"), firstValue(query, "city"))
	if err != nil {
		s.lookupError(w, "stations", err)
		return
	}
	docs := make([]stationDocument, 0, len(stations))
	for _, station := range stations {
		doc := stationDocument(station)
		if doc.ServiceTypes == nil {
			doc.ServiceTypes = []string{}
		}
		docs = append(docs, doc)
	}
	s.writeJSON(w, http.StatusOK, struct {
		Stations []stationDocument `json:"stations"`
	}{docs})
}

// suggestLines answers which lines call at a station.
func (s *Server) suggestLines(w http.ResponseWriter, r *http.Request) {
	lines, err := s.board.Lines(r.Context(), firstValue(r.URL.Query(), "station_id"))
	if err != nil {
		s.lookupError(w, "lines", err)
		return
	}
	docs := make([]lineDocument, 0, len(lines))
	for _, line := range lines {
		docs = append(docs, lineDocument(line))
	}
	s.writeJSON(w, http.StatusOK, struct {
		Lines []lineDocument `json:"lines"`
	}{docs})
}

// suggestRoutes answers how a line continues from a station.
func (s *Server) suggestRoutes(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	routes, err := s.board.Routes(r.Context(), firstValue(query, "station_id"), firstValue(query, "line_id"))
	if err != nil {
		s.lookupError(w, "routes", err)
		return
	}
	docs := make([]routeDocument, 0, len(routes))
	for _, route := range routes {
		ids := route.StationIDs
		if ids == nil {
			ids = []string{}
		}
		docs = append(docs, routeDocument{Label: route.Label, StationIDs: ids, Stations: stopDocuments(route.Stations)})
	}
	s.writeJSON(w, http.StatusOK, struct {
		Routes []routeDocument `json:"routes"`
	}{docs})
}

// suggestRouteStations answers which stations a line still reaches from a
// station.
func (s *Server) suggestRouteStations(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	stops, err := s.board.RouteStations(r.Context(), firstValue(query, "station_id"), firstValue(query, "line_id"), firstValue(query, "q"))
	if err != nil {
		s.lookupError(w, "stations", err)
		return
	}
	s.writeJSON(w, http.StatusOK, struct {
		Stations []stopDocument `json:"stations"`
	}{stopDocuments(stops)})
}
