package geofox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

const (
	// maxLineOptions bounds the lines offered for a station and the route
	// options offered for a line.
	maxLineOptions = 200
	// maxRouteStations bounds the stations of one route option.
	maxRouteStations = 200
	// maxRouteStationSuggestions bounds the result of [RouteStations].
	maxRouteStationSuggestions = 80

	productUnknown = "UNKNOWN"
)

// A LineOption is a line that serves a station.
type LineOption struct {
	// ID is the Geofox line ID.
	ID   string
	Name string
	// Product is the kind of vehicle, such as "METROBUS", or "UNKNOWN".
	Product string
	// ProductLabel is the display name of Product.
	ProductLabel string
	// Carrier names the operator and may be empty.
	Carrier string
}

// A RouteOption is one way a line continues from a station: the stations
// one of its branches still reaches.
type RouteOption struct {
	LineID string
	// Label names the direction after the last station, such as
	// "Richtung Niendorf Nord".
	Label string
	// StationIDs are the IDs of Stations, ready to be used as
	// [Route.FilterStationIDs].
	StationIDs []string
	// Stations are the stations after the one asked for, in travel order.
	Stations []Stop
}

// A Stop is a station on the way of a line.
type Stop struct {
	ID   string
	Name string
}

// A Catalog holds the lines of the network with their station sequences, in
// a compact form that is safe for concurrent use.
//
// Geofox identifies neither a line nor its branches uniquely; where the same
// line ID occurs more than once, the first occurrence that fits a question
// answers it.
type Catalog struct {
	lines []catalogLine
	// stops lists every distinct stop once; sequences refer to it by index.
	stops []Stop
}

type catalogLine struct {
	id      string
	name    string
	carrier string
	// branches are the sublines with a station sequence.
	branches []catalogBranch
}

type catalogBranch struct {
	product string
	stops   []uint32
}

type listLinesRequest struct {
	Language          string   `json:"language"`
	Version           int      `json:"version"`
	DataReleaseID     string   `json:"dataReleaseID"`
	ModificationTypes []string `json:"modificationTypes"`
	WithSublines      bool     `json:"withSublines"`
}

// Lines loads the line catalog.
//
// The response can be several megabytes. It is decoded as it arrives; pass a
// context with a deadline to bound the whole download.
func (c *Client) Lines(ctx context.Context) (*Catalog, error) {
	var catalog *Catalog
	err := c.exchange(ctx, "listLines", listLinesRequest{
		Language:          "de",
		Version:           c.version,
		DataReleaseID:     "",
		ModificationTypes: []string{"MAIN", "SEQUENCE"},
		WithSublines:      true,
	}, maxCatalogResponseBytes, func(body io.Reader) error {
		var err error
		catalog, err = decodeCatalog(body)
		return err
	})
	if err != nil {
		return nil, err
	}
	return catalog, nil
}

// Len returns the number of lines in the catalog.
func (c *Catalog) Len() int {
	return len(c.lines)
}

// LinesAt returns the lines that call at the station with the given ID, at
// most 200, in catalog order.
func (c *Catalog) LinesAt(stationID string) []LineOption {
	at := c.stopIndexes(stationID)
	if len(at) == 0 {
		return nil
	}
	var options []LineOption
	seen := make(map[string]bool)
	for _, line := range c.lines {
		if line.name == "" || seen[line.id] {
			continue
		}
		for _, branch := range line.branches {
			if !containsAny(branch.stops, at) {
				continue
			}
			options = append(options, LineOption{
				ID:           line.id,
				Name:         line.name,
				Product:      branch.product,
				ProductLabel: ProductLabel(branch.product),
				Carrier:      line.carrier,
			})
			seen[line.id] = true
			break
		}
		if len(options) >= maxLineOptions {
			break
		}
	}
	return options
}

// RouteOptions returns the distinct ways the line with the given ID
// continues after the station with the given ID, at most 200. The station
// itself is not part of an option: Geofox filters departures by the stations
// that follow.
func (c *Catalog) RouteOptions(stationID, lineID string) []RouteOption {
	var options []RouteOption
	seen := make(map[string]bool)
	for _, line := range c.lines {
		if line.id != lineID {
			continue
		}
		for _, branch := range line.branches {
			for i, index := range branch.stops {
				if c.stops[index].ID != stationID {
					continue
				}
				following := branch.stops[i+1:]
				if len(following) > maxRouteStations {
					following = following[:maxRouteStations]
				}
				if len(following) == 0 {
					continue
				}
				option := RouteOption{LineID: lineID}
				var key strings.Builder
				for _, next := range following {
					stop := c.stops[next]
					option.Stations = append(option.Stations, stop)
					option.StationIDs = append(option.StationIDs, stop.ID)
					key.WriteString(stop.ID)
					key.WriteByte(0)
				}
				if seen[key.String()] {
					continue
				}
				seen[key.String()] = true
				last := option.Stations[len(option.Stations)-1]
				end := last.Name
				if end == "" {
					end = last.ID
				}
				option.Label = "Richtung " + end
				options = append(options, option)
				if len(options) >= maxLineOptions {
					return options
				}
			}
		}
		// Only the first line with this ID counts.
		break
	}
	return options
}

// RouteStations returns the distinct stations of options, at most 80. A
// non-empty query keeps the stations whose name contains it, ignoring case
// and spelling variants.
func RouteStations(options []RouteOption, query string) []Stop {
	want := ""
	if query != "" {
		want = Normalize(query)
	}
	var stops []Stop
	seen := make(map[string]bool)
	for _, option := range options {
		for _, stop := range option.Stations {
			if seen[stop.ID] || (want != "" && !strings.Contains(Normalize(stop.Name), want)) {
				continue
			}
			seen[stop.ID] = true
			stops = append(stops, stop)
			if len(stops) >= maxRouteStationSuggestions {
				return stops
			}
		}
	}
	return stops
}

// stopIndexes returns the indexes of all stops with the given ID.
func (c *Catalog) stopIndexes(stationID string) []uint32 {
	var indexes []uint32
	for i, stop := range c.stops {
		if stop.ID == stationID {
			indexes = append(indexes, uint32(i))
		}
	}
	return indexes
}

func containsAny(stops, wanted []uint32) bool {
	for _, stop := range stops {
		for _, w := range wanted {
			if stop == w {
				return true
			}
		}
	}
	return false
}

// ProductLabel returns the German display name of a vehicle product code
// such as "METROBUS". Spelling variants like "metro-bus" are understood;
// anything unknown yields "Unbekanntes Verkehrsmittel".
func ProductLabel(product string) string {
	switch canonicalProduct(product) {
	case "UBAHN":
		return "U-Bahn"
	case "SBAHN":
		return "S-Bahn"
	case "ABAHN":
		return "A-Bahn"
	case "AKN":
		return "AKN"
	case "RBAHN":
		return "Regionalbahn"
	case "FBAHN":
		return "Fernbahn"
	case "ZUG", "TRAIN":
		return "Bahn"
	case "BUS":
		return "Bus"
	case "STADTBUS":
		return "Stadtbus"
	case "REGIONALBUS":
		return "Regionalbus"
	case "METROBUS":
		return "MetroBus"
	case "SCHNELLBUS":
		return "SchnellBus"
	case "NACHTBUS":
		return "NachtBus"
	case "XPRESSBUS":
		return "XpressBus"
	case "AST":
		return "Anruf-Sammeltaxi"
	case "SCHIFF", "FAEHRE":
		return "Fähre"
	}
	return "Unbekanntes Verkehrsmittel"
}

// canonicalProduct returns the product code a vehicle type text stands for,
// or "UNKNOWN".
func canonicalProduct(text string) string {
	code := strings.NewReplacer("-", "", " ", "", "_", "").Replace(strings.ToUpper(trimSpace(text)))
	switch code {
	case "UBAHN", "SBAHN", "ABAHN", "AKN", "RBAHN", "FBAHN", "ZUG", "TRAIN", "BUS", "STADTBUS",
		"REGIONALBUS", "METROBUS", "SCHNELLBUS", "NACHTBUS", "XPRESSBUS", "AST", "SCHIFF", "FAEHRE":
		return code
	}
	return productUnknown
}

// productOf returns the product code of a GTI vehicle type, which is either
// a code or an object that carries the code in one of several fields.
func productOf(vehicleType json.RawMessage) string {
	var fields struct {
		SimpleType  json.RawMessage `json:"simpleType"`
		VehicleType json.RawMessage `json:"vehicleType"`
		ShortInfo   json.RawMessage `json:"shortInfo"`
	}
	if isObject(vehicleType) && json.Unmarshal(vehicleType, &fields) == nil {
		return canonicalProduct(firstText("", fields.SimpleType, fields.VehicleType, fields.ShortInfo))
	}
	return canonicalProduct(textOf(vehicleType))
}

// decodeCatalog reads a listLines response as a stream, keeping only what
// the catalog needs.
//
// It returns an *Error if Geofox reports a failure or sends no usable line
// list, errNotObject if the response is not an object, and another error if
// it is not valid JSON.
func decodeCatalog(r io.Reader) (*Catalog, error) {
	decoder := json.NewDecoder(r)
	first, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if first != json.Delim('{') {
		if err := skipRest(decoder, first); err != nil {
			return nil, err
		}
		if err := expectEnd(decoder); err != nil {
			return nil, err
		}
		return nil, errNotObject
	}

	builder := newCatalogBuilder()
	var returnCode, errorText json.RawMessage
	linesValid := true
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		switch key {
		case "returnCode":
			err = decoder.Decode(&returnCode)
		case "errorText":
			err = decoder.Decode(&errorText)
		case "lines":
			// A repeated key replaces what came before.
			builder = newCatalogBuilder()
			linesValid, err = decodeLines(decoder, builder)
		default:
			err = skipValue(decoder)
		}
		if err != nil {
			return nil, err
		}
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if err := expectEnd(decoder); err != nil {
		return nil, err
	}
	if err := checkReturnCode(returnCode, errorText); err != nil {
		return nil, err
	}
	if !linesValid {
		return nil, &Error{message: "Geofox liefert keine gültige Linienliste", detail: "lines is not a list"}
	}
	return builder.catalog(), nil
}

// decodeLines consumes the value of "lines". It reports false if the value
// is neither a list nor null.
func decodeLines(decoder *json.Decoder, builder *catalogBuilder) (valid bool, err error) {
	first, err := decoder.Token()
	if err != nil {
		return false, err
	}
	if first == nil {
		return true, nil
	}
	if first != json.Delim('[') {
		return false, skipRest(decoder, first)
	}
	for decoder.More() {
		var line json.RawMessage
		if err := decoder.Decode(&line); err != nil {
			return false, err
		}
		builder.add(line)
	}
	_, err = decoder.Token()
	return true, err
}

// skipValue consumes the next JSON value.
func skipValue(decoder *json.Decoder) error {
	first, err := decoder.Token()
	if err != nil {
		return err
	}
	return skipRest(decoder, first)
}

// skipRest consumes the remainder of the value that began with first.
func skipRest(decoder *json.Decoder, first json.Token) error {
	if first != json.Delim('{') && first != json.Delim('[') {
		return nil
	}
	for depth := 1; depth > 0; {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		switch token {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
	}
	return nil
}

var errTrailingData = errors.New("data after the JSON document")

// expectEnd checks that only white space follows the document.
func expectEnd(decoder *json.Decoder) error {
	_, err := decoder.Token()
	switch {
	case err == io.EOF:
		return nil
	case err != nil:
		return err
	}
	return errTrailingData
}

// A catalogBuilder collects lines and shares equal strings and stops
// between them.
type catalogBuilder struct {
	lines   []catalogLine
	stops   []Stop
	texts   map[string]string
	indexes map[Stop]uint32
}

func newCatalogBuilder() *catalogBuilder {
	return &catalogBuilder{texts: make(map[string]string), indexes: make(map[Stop]uint32)}
}

func (b *catalogBuilder) catalog() *Catalog {
	return &Catalog{lines: b.lines, stops: b.stops}
}

func (b *catalogBuilder) intern(s string) string {
	if shared, ok := b.texts[s]; ok {
		return shared
	}
	b.texts[s] = s
	return s
}

// add records one element of the line list. Elements that are not lines,
// lines marked as gone and lines without an ID are left out.
func (b *catalogBuilder) add(raw json.RawMessage) {
	var line struct {
		ID           json.RawMessage `json:"id"`
		Name         json.RawMessage `json:"name"`
		Exists       json.RawMessage `json:"exists"`
		Type         json.RawMessage `json:"type"`
		CarrierShort json.RawMessage `json:"carrierNameShort"`
		CarrierLong  json.RawMessage `json:"carrierNameLong"`
		Sublines     json.RawMessage `json:"sublines"`
	}
	if !isObject(raw) || json.Unmarshal(raw, &line) != nil {
		return
	}
	if bytes.Equal(bytes.TrimSpace(line.Exists), []byte("false")) {
		return
	}
	id := safeText(textOf(line.ID), 160)
	if id == "" {
		return
	}
	entry := catalogLine{
		id:      b.intern(id),
		name:    b.intern(safeText(textOf(line.Name), 80)),
		carrier: b.intern(safeText(firstText("", line.CarrierShort, line.CarrierLong), 80)),
	}
	sublines, _ := elements(line.Sublines)
	for _, rawSubline := range sublines {
		var subline struct {
			VehicleType     json.RawMessage `json:"vehicleType"`
			StationSequence json.RawMessage `json:"stationSequence"`
		}
		if !isObject(rawSubline) || json.Unmarshal(rawSubline, &subline) != nil {
			continue
		}
		sequence, ok := elements(subline.StationSequence)
		if !ok {
			continue
		}
		vehicle := subline.VehicleType
		if !isTruthy(vehicle) {
			vehicle = line.Type
		}
		branch := catalogBranch{product: b.intern(productOf(vehicle))}
		for _, rawStop := range sequence {
			var stop struct {
				ID   json.RawMessage `json:"id"`
				Name json.RawMessage `json:"name"`
			}
			if !isObject(rawStop) || json.Unmarshal(rawStop, &stop) != nil || !isTruthy(stop.ID) {
				continue
			}
			stopID := safeText(textOf(stop.ID), 160)
			if stopID == "" {
				continue
			}
			branch.stops = append(branch.stops, b.stop(Stop{ID: stopID, Name: safeText(textOf(stop.Name), 120)}))
		}
		entry.branches = append(entry.branches, branch)
	}
	b.lines = append(b.lines, entry)
}

// stop returns the index of s in the stop table, adding it if needed.
func (b *catalogBuilder) stop(s Stop) uint32 {
	if index, ok := b.indexes[s]; ok {
		return index
	}
	s = Stop{ID: b.intern(s.ID), Name: b.intern(s.Name)}
	index := uint32(len(b.stops))
	b.stops = append(b.stops, s)
	b.indexes[s] = index
	return index
}
