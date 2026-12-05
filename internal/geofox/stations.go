package geofox

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
)

// A StationCandidate is a station Geofox suggests for a name.
type StationCandidate struct {
	Name string
	City string
	// ID is the Geofox station ID.
	ID string
	// CombinedName is the full name Geofox displays, usually city and name.
	CombinedName string
	// ServiceTypes lists the kinds of transport that serve the station, in
	// the order Geofox reports them.
	ServiceTypes []string
}

type checkNameRequest struct {
	Version        int         `json:"version"`
	Language       string      `json:"language"`
	TheName        stationName `json:"theName"`
	MaxList        int         `json:"maxList"`
	CoordinateType string      `json:"coordinateType"`
}

const (
	maxCandidates   = 10
	maxServiceTypes = 20
)

// FindStations returns up to ten stations that match name in city.
//
// Stations whose name equals name, ignoring case and spelling variants, take
// precedence, as long as they lie in city or Geofox names no city for them.
// Without such a station, every station whose combined name contains name is
// returned.
func (c *Client) FindStations(ctx context.Context, name, city string) ([]StationCandidate, error) {
	root, err := c.call(ctx, "checkName", checkNameRequest{
		Version:        c.version,
		Language:       "de",
		TheName:        stationName{Name: name, City: city, Type: "STATION"},
		MaxList:        maxCandidates,
		CoordinateType: "EPSG_4326",
	})
	if err != nil {
		return nil, err
	}
	raw := root["results"]
	if !isTruthy(raw) {
		return nil, nil
	}
	entries, ok := elements(raw)
	if !ok {
		return nil, &Error{message: "Geofox liefert keine gültige Haltestellenliste", detail: "results is not a list"}
	}

	type result struct {
		Type         json.RawMessage `json:"type"`
		ID           json.RawMessage `json:"id"`
		Name         json.RawMessage `json:"name"`
		City         json.RawMessage `json:"city"`
		CombinedName json.RawMessage `json:"combinedName"`
		ServiceTypes json.RawMessage `json:"serviceTypes"`
	}
	var stations []result
	for _, entry := range entries {
		var r result
		if !isObject(entry) || json.Unmarshal(entry, &r) != nil {
			continue
		}
		if stringOf(r.Type) == "STATION" && isTruthy(r.ID) {
			stations = append(stations, r)
		}
	}
	wantName, wantCity := Normalize(name), Normalize(city)
	var matches []result
	for _, r := range stations {
		if Normalize(textOf(r.Name)) == wantName && (!isTruthy(r.City) || Normalize(textOf(r.City)) == wantCity) {
			matches = append(matches, r)
		}
	}
	if len(matches) == 0 {
		for _, r := range stations {
			if strings.Contains(Normalize(textOf(r.CombinedName)), wantName) {
				matches = append(matches, r)
			}
		}
	}
	if len(matches) > maxCandidates {
		matches = matches[:maxCandidates]
	}

	var candidates []StationCandidate
	for _, r := range matches {
		candidate := StationCandidate{
			Name:         safeText(firstText(name, r.Name), 120),
			City:         safeText(firstText(city, r.City), 80),
			ID:           safeText(textOf(r.ID), 160),
			CombinedName: safeText(firstText(name, r.CombinedName, r.Name), 200),
		}
		types, _ := elements(r.ServiceTypes)
		for _, t := range types {
			if len(candidate.ServiceTypes) == maxServiceTypes {
				break
			}
			if isStringOrInteger(t) {
				candidate.ServiceTypes = append(candidate.ServiceTypes, safeText(textOf(t), 40))
			}
		}
		candidates = append(candidates, candidate)
	}
	return candidates, nil
}

// FindStation returns the one station that matches name in city.
//
// It returns an [*Error] of [KindValidation] if no station or more than one
// station matches; see [Client.FindStations] for how matches are chosen.
func (c *Client) FindStation(ctx context.Context, name, city string) (StationCandidate, error) {
	matches, err := c.FindStations(ctx, name, city)
	if err != nil {
		return StationCandidate{}, err
	}
	switch len(matches) {
	case 0:
		return StationCandidate{}, &Error{
			Kind:    KindValidation,
			message: "Haltestelle " + city + ", " + name + " wurde nicht gefunden",
			detail:  "no station matches",
		}
	case 1:
		return matches[0], nil
	}
	var names []string
	for _, match := range matches[:min(len(matches), 3)] {
		names = append(names, match.CombinedName)
	}
	return StationCandidate{}, &Error{
		Kind:    KindValidation,
		message: "Haltestelle " + name + " ist nicht eindeutig (" + strings.Join(names, ", ") + "); bitte auswählen.",
		detail:  "several stations match",
	}
}

// firstText returns the text of the first present value, or fallback if
// none of the values is present.
func firstText(fallback string, values ...json.RawMessage) string {
	for _, value := range values {
		if isTruthy(value) {
			return textOf(value)
		}
	}
	return fallback
}

// isStringOrInteger reports whether raw is a JSON string or a number without
// fraction and exponent.
func isStringOrInteger(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return false
	}
	switch raw[0] {
	case '"':
		return true
	case 'n', 't', 'f', '[', '{':
		return false
	}
	return !bytes.ContainsAny(raw, ".eE")
}
