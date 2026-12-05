package board

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"golang.org/x/text/cases"

	"github.com/tboock/hvv-anzeiger-go/internal/atomicfile"
	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

// maxStationCacheBytes bounds the station cache file. A thousand stations
// need less than a tenth of it.
const maxStationCacheBytes = 1 << 20

// A stationCache maps stations that are configured by name to their Geofox
// IDs. It mirrors the file, a JSON object from "city|name" in folded case to
// the ID, including entries this release does not understand.
type stationCache map[string]json.RawMessage

// stationKey returns the cache key of a station: city and name joined by "|"
// and case folded, so that "Hamburg|Weistritzstraße" and
// "HAMBURG|WEISTRITZSTRASSE" share an entry.
func stationKey(city, name string) string {
	return cases.Fold().String(city + "|" + name)
}

// resolve returns the stations in the form Geofox is asked with, each with
// its ID. An ID from the configuration wins over a remembered one; a station
// with neither is looked up, which fails the whole call if Geofox does not
// know exactly one station of that name.
func (s *Service) resolve(ctx context.Context, client *geofox.Client, stations []config.Station) ([]geofox.Station, error) {
	var cache stationCache // read on first use
	changed := false
	var resolved []geofox.Station
	for _, station := range stations {
		id := station.ID
		if id == "" {
			if cache == nil {
				cache = s.readStationCache()
			}
			key := stationKey(station.City, station.Name)
			id = cache.id(key)
			if id == "" {
				match, err := client.FindStation(ctx, station.Name, station.City)
				if err != nil {
					return nil, err
				}
				id = match.ID
				cache[key] = encodeJSON(id)
				changed = true
				s.log.Info("Haltestelle aufgelöst", "city", station.City, "name", station.Name, "id", id)
			}
		}
		entry := geofox.Station{Name: station.Name, City: station.City, ID: id, Label: station.Label}
		for _, route := range station.Routes {
			entry.Routes = append(entry.Routes, geofox.Route{
				Line:             route.Line,
				Destination:      route.Destination,
				LineID:           route.LineID,
				FilterStationIDs: route.FilterStationIDs,
			})
		}
		resolved = append(resolved, entry)
	}
	if changed {
		// The cache is replaceable. A read-only or full disk must not
		// discard a successful lookup or keep departures from being shown.
		if err := atomicfile.Write(s.stationCachePath, cache.encode()); err != nil {
			s.log.Warn("Haltestellen-Cache konnte nicht gespeichert werden", "error", err)
		}
	}
	return resolved, nil
}

// readStationCache reads the station cache file. A missing, unreadable or
// malformed file counts as empty.
func (s *Service) readStationCache() stationCache {
	data, err := readStationFile(s.stationCachePath)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.log.Warn("Haltestellen-Cache wird ignoriert", "error", err)
		}
		return stationCache{}
	}
	cache, err := decodeStationCache(data)
	if err != nil {
		s.log.Warn("Haltestellen-Cache hat ein ungültiges Format und wird ignoriert", "error", err)
		return stationCache{}
	}
	return cache
}

// readStationFile reads the station cache file, which may be reached through
// a symbolic link.
func readStationFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxStationCacheBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxStationCacheBytes {
		return nil, fmt.Errorf("%s holds more than %d bytes", path, maxStationCacheBytes)
	}
	return data, nil
}

// decodeStationCache parses the content of the station cache file.
func decodeStationCache(data []byte) (stationCache, error) {
	var cache stationCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, err
	}
	if cache == nil {
		return nil, errors.New("station cache is not a JSON object")
	}
	return cache, nil
}

// id returns the remembered ID for key, or "" if there is none. Entries that
// are not text, or blank, do not count.
func (c stationCache) id(key string) string {
	var id string
	if err := json.Unmarshal(c[key], &id); err != nil || strings.TrimSpace(id) == "" {
		return ""
	}
	return id
}

// encode returns the file content: one entry per line in the order of the
// keys, indented by two spaces, with a final line break.
func (c stationCache) encode() []byte {
	var b bytes.Buffer
	b.WriteString("{")
	for i, key := range slices.Sorted(maps.Keys(c)) {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("\n  ")
		b.Write(encodeJSON(key))
		b.WriteString(": ")
		b.Write(c[key])
	}
	b.WriteString("\n}\n")
	return b.Bytes()
}
