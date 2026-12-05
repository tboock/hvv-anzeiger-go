package board

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

// CheckStations verifies the stations and routes of candidate against Geofox
// and returns a copy completed with what Geofox knows: the canonical name,
// city, ID and service types of every station, the name and product of
// every line that is selected by its ID, and the destination and station
// filter that a chosen direction or target station stands for.
//
// candidate does not have to be validated yet; settings other than the
// stations are copied unchanged. A non-zero creds replaces the stored
// Geofox credentials, as for [Service.Client].
//
// A station or route that Geofox does not confirm is reported as a
// [*config.ValidationError] whose message starts with "Haltestelle N" and
// whose Field is "stations[i]", or "stations[i].routes" if the problem lies
// in the station's lines. Failures of Geofox itself are returned as
// [*geofox.Error].
func (s *Service) CheckStations(ctx context.Context, candidate *config.Config, creds geofox.Credentials) (*config.Config, error) {
	if len(candidate.Stations) == 0 {
		return nil, &config.ValidationError{Message: "Mindestens eine Haltestelle muss konfiguriert sein"}
	}
	client, err := s.Client(creds)
	if err != nil {
		return nil, err
	}
	checked := *candidate
	checked.Stations = nil
	for i, station := range candidate.Stations {
		station, err := s.checkStation(ctx, client, creds, station)
		if err != nil {
			var problem stationProblem
			if errors.As(err, &problem) {
				return nil, problem.validationError(i)
			}
			return nil, err
		}
		checked.Stations = append(checked.Stations, station)
	}
	return &checked, nil
}

// A stationProblem is a reason to reject one station, without its number.
type stationProblem string

func (p stationProblem) Error() string { return string(p) }

// validationError attributes the problem to the station at index.
func (p stationProblem) validationError(index int) *config.ValidationError {
	field := fmt.Sprintf("stations[%d]", index)
	// Problems with the lines are shown next to the station's line list.
	for _, word := range []string{"Linie", "Filter", "Richtung"} {
		if strings.Contains(string(p), word) {
			field += ".routes"
			break
		}
	}
	return &config.ValidationError{
		Field:   field,
		Message: fmt.Sprintf("Haltestelle %d: %v", index+1, p),
	}
}

// checkStation verifies one station and returns its completed copy.
func (s *Service) checkStation(ctx context.Context, client *geofox.Client, creds geofox.Credentials, station config.Station) (config.Station, error) {
	name := strings.TrimSpace(station.Name)
	city := strings.TrimSpace(station.City)
	if city == "" {
		city = defaultCity
	}
	id := strings.TrimSpace(station.ID)
	if name == "" || id == "" {
		return station, stationProblem("Bitte einen Geofox-Vorschlag auswählen")
	}
	if utf8.RuneCountInString(name) > maxQueryLength || utf8.RuneCountInString(city) > maxCityLength || utf8.RuneCountInString(id) > maxIDLength {
		return station, stationProblem("Eingabe ist zu lang")
	}
	candidates, err := client.FindStations(ctx, name, city)
	if err != nil {
		return station, err
	}
	found := slices.IndexFunc(candidates, func(c geofox.StationCandidate) bool { return c.ID == id })
	if found < 0 {
		return station, stationProblem("Geofox findet die ausgewählte Haltestelle nicht mehr")
	}
	match := candidates[found]
	station.Name = match.Name
	station.City = match.City
	station.ID = match.ID
	station.ServiceTypes = slices.Clone(match.ServiceTypes)

	if len(station.Routes) == 0 {
		return station, stationProblem("Mindestens eine Linie auswählen")
	}
	station.Routes = slices.Clone(station.Routes)
	if !slices.ContainsFunc(station.Routes, func(r config.Route) bool { return strings.TrimSpace(r.LineID) != "" }) {
		// Routes that name a line and a destination only cannot be checked.
		return station, nil
	}
	catalog, err := s.catalogFor(ctx, creds)
	if err != nil {
		return station, err
	}
	lines := catalog.LinesAt(station.ID)
	for i := range station.Routes {
		if err := checkRoute(catalog, lines, station.ID, &station.Routes[i]); err != nil {
			return station, err
		}
	}
	return station, nil
}

// checkRoute verifies one route of the station with the given ID against
// the catalog and completes it in place.
func checkRoute(catalog *geofox.Catalog, lines []geofox.LineOption, stationID string, route *config.Route) error {
	lineID := strings.TrimSpace(route.LineID)
	if lineID == "" {
		if route.FilterMode != "" || len(route.FilterStationIDs) > 0 {
			return stationProblem("Filter benötigt eine Geofox-Linien-ID")
		}
		return nil
	}
	found := slices.IndexFunc(lines, func(line geofox.LineOption) bool { return line.ID == lineID })
	if found < 0 {
		return stationProblem("Linie ist an dieser Haltestelle nicht verfügbar")
	}
	line := lines[found]
	route.Line = line.Name
	route.Product = line.Product

	mode := strings.TrimSpace(route.FilterMode)
	if mode != "direction" && mode != "destination" {
		return stationProblem(fmt.Sprintf("Für Linie %s Richtung oder Zielstation auswählen", line.Name))
	}
	if len(route.FilterStationIDs) == 0 {
		return stationProblem(fmt.Sprintf("Filter für Linie %s ist ungültig", line.Name))
	}
	var stationIDs []string
	for _, id := range route.FilterStationIDs {
		if id = strings.TrimSpace(id); id != "" {
			stationIDs = append(stationIDs, id)
		}
	}
	options := catalog.RouteOptions(stationID, lineID)
	if mode == "direction" {
		var matches []geofox.RouteOption
		for _, option := range options {
			if slices.Equal(option.StationIDs, stationIDs) {
				matches = append(matches, option)
			}
		}
		if len(matches) != 1 {
			return stationProblem(fmt.Sprintf("Die gewählte Richtung konnte für %s nicht eindeutig bestimmt werden", line.Name))
		}
		route.Destination = matches[0].Label
		route.FilterStationIDs = slices.Clone(matches[0].StationIDs)
	} else {
		if len(stationIDs) != 1 {
			return stationProblem("Eine Zielstation auswählen")
		}
		// If several branches reach the station, the name on the last one
		// wins.
		target, reachable := "", false
		for _, option := range options {
			for _, stop := range option.Stations {
				if stop.ID == stationIDs[0] {
					target, reachable = stop.Name, true
				}
			}
		}
		if !reachable {
			return stationProblem(fmt.Sprintf("Zielstation liegt ab dieser Haltestelle nicht auf Linie %s", line.Name))
		}
		route.Destination = target
		route.FilterStationIDs = []string{stationIDs[0]}
	}
	route.LineID = lineID
	route.FilterMode = mode
	return nil
}
