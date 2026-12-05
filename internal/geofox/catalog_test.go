package geofox

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
)

func TestDecodeCatalogReadsTheDocumentAsAWhole(t *testing.T) {
	const line = `{"id":"a","name":"A","sublines":[{"stationSequence":[{"id":"s1","name":"One"},{"id":"s2","name":"Two"}]}]}`
	invalidLines := &failure{Message: "Geofox liefert keine gültige Linienliste", Kind: "technical"}
	tests := []struct {
		name     string
		document string
		want     int      // lines in the catalog
		wantFail *failure // an *Error
		wantErr  error    // a sentinel
		invalid  bool     // some other error: the document is not valid JSON
	}{
		{name: "empty list", document: `{"returnCode":"OK","lines":[]}`},
		{name: "one line", document: `{"returnCode":"OK","lines":[` + line + `]}`, want: 1},
		{name: "return code after the lines", document: `{"lines":[` + line + `],"returnCode":"OK"}`, want: 1},
		{name: "lines missing", document: `{"returnCode":"OK"}`},
		{name: "lines null", document: `{"returnCode":"OK","lines":null}`},
		{name: "white space around", document: " \n{ \"returnCode\" : \"OK\" , \"lines\" : [ " + line + " ] } \n\t", want: 1},
		{
			name:     "unknown members are skipped",
			document: `{"dataReleaseID":"r1","meta":{"a":[1,{"b":[[]]},"x"],"c":null},"list":[1,[2,[3]]],"returnCode":"OK","lines":[` + line + `]}`,
			want:     1,
		},
		{name: "a repeated list replaces the first", document: `{"returnCode":"OK","lines":[` + line + `],"lines":[]}`},
		{name: "a repeated list repairs the first", document: `{"returnCode":"OK","lines":{},"lines":[` + line + `]}`, want: 1},
		{name: "elements that are not lines", document: `{"returnCode":"OK","lines":["x",null,7,[],` + line + `,{"name":"no id"}]}`, want: 1},

		{name: "lines is an object", document: `{"returnCode":"OK","lines":{"a":[1,2]}}`, wantFail: invalidLines},
		{name: "lines is a string", document: `{"returnCode":"OK","lines":""}`, wantFail: invalidLines},
		{name: "lines is false", document: `{"returnCode":"OK","lines":false}`, wantFail: invalidLines},
		{name: "lines is a number", document: `{"returnCode":"OK","lines":0}`, wantFail: invalidLines},
		{
			name:     "a failure reported by Geofox comes first",
			document: `{"lines":{},"returnCode":"ERROR_COMM"}`,
			wantFail: &failure{Message: "Geofox ist aktuell nicht erreichbar.", Kind: "temporary", ReturnCode: "ERROR_COMM"},
		},
		{
			name:     "error text",
			document: `{"errorText":"Bitte\nspäter","returnCode":"ERROR_TEXT"}`,
			wantFail: &failure{Message: "Bitte später", Kind: "validation", ReturnCode: "ERROR_TEXT"},
		},
		{
			name:     "return code missing",
			document: `{"lines":[]}`,
			wantFail: &failure{Message: "Geofox meldet einen unbekannten Fehler.", Kind: "technical", ReturnCode: "UNKNOWN"},
		},

		{name: "array", document: `[{"a":[1,{"b":2}]}]`, wantErr: errNotObject},
		{name: "string", document: `"OK"`, wantErr: errNotObject},
		{name: "null", document: `null`, wantErr: errNotObject},
		{name: "number", document: `12`, wantErr: errNotObject},
		{name: "data after the document", document: `{"returnCode":"OK"} {}`, wantErr: errTrailingData},
		{name: "text after the document", document: `{"returnCode":"OK"}x`, invalid: true},
		{name: "data after an array", document: `[] []`, wantErr: errTrailingData},

		{name: "empty", document: ``, invalid: true},
		{name: "not JSON", document: `<html>`, invalid: true},
		{name: "truncated object", document: `{"returnCode":"OK","lines":[` + line, invalid: true},
		{name: "truncated line", document: `{"returnCode":"OK","lines":[{"id":"a"`, invalid: true},
		{name: "truncated key", document: `{"returnCode"`, invalid: true},
		{name: "truncated return code", document: `{"returnCode":"O`, invalid: true},
		{name: "truncated error text", document: `{"errorText":`, invalid: true},
		{name: "truncated unknown member", document: `{"other":{"a":[1,`, invalid: true},
		{name: "truncated unknown scalar", document: `{"other":`, invalid: true},
		{name: "truncated lines object", document: `{"lines":{"a":`, invalid: true},
		{name: "truncated lines value", document: `{"lines":`, invalid: true},
		{name: "truncated array", document: `[1,2`, invalid: true},
		{name: "missing closing brace", document: `{"returnCode":"OK"`, invalid: true},
		{name: "object closed as an array", document: `{"returnCode":"OK"]`, invalid: true},
		{name: "lines closed as an object", document: `{"returnCode":"OK","lines":[{"id":"a"}}`, invalid: true},
		{name: "trailing comma", document: `{"returnCode":"OK","lines":[],}`, invalid: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// One byte at a time: nothing may depend on how the response
			// happens to be cut into reads.
			catalog, err := decodeCatalog(iotest.OneByteReader(strings.NewReader(test.document)))
			switch {
			case test.wantFail != nil:
				if diff := cmp.Diff(test.wantFail, failureOf(err)); diff != "" {
					t.Errorf("decodeCatalog() error (-want +got):\n%s", diff)
				}
			case test.wantErr != nil:
				if !errors.Is(err, test.wantErr) {
					t.Errorf("decodeCatalog() = %v, want %v", err, test.wantErr)
				}
			case test.invalid:
				var geofoxErr *Error
				if err == nil || errors.As(err, &geofoxErr) || errors.Is(err, errNotObject) {
					t.Errorf("decodeCatalog() = %v, want an error that marks the document as invalid", err)
				}
			default:
				if err != nil {
					t.Fatalf("decodeCatalog() = %v, want nil", err)
				}
				if got := catalog.Len(); got != test.want {
					t.Errorf("catalog holds %d lines, want %d", got, test.want)
				}
			}
		})
	}
}

func decodeTestCatalog(t *testing.T, lines string) *Catalog {
	t.Helper()
	catalog, err := decodeCatalog(strings.NewReader(`{"returnCode":"OK","lines":` + lines + `}`))
	if err != nil {
		t.Fatalf("decodeCatalog(%s) = %v", lines, err)
	}
	return catalog
}

func TestCatalogTreatsMissingTextsAsEmpty(t *testing.T) {
	catalog := decodeTestCatalog(t, `[
		{"id":"line:1","name":"1","type":"BUS","sublines":[{"stationSequence":[{"id":"s1"},{"id":"s2"},{"id":"s3","name":null}]}]},
		{"id":"line:2","sublines":[{"stationSequence":[{"id":"s1","name":"One"},{"id":"s2","name":"Two"}]}]}
	]`)

	wantLines := []LineOption{{ID: "line:1", Name: "1", Product: "BUS", ProductLabel: "Bus"}}
	if diff := cmp.Diff(wantLines, catalog.LinesAt("s1")); diff != "" {
		t.Errorf(`LinesAt("s1") (-want +got):`+"\n%s", diff)
	}
	wantRoutes := []RouteOption{{
		LineID:     "line:1",
		Label:      "Richtung s3",
		StationIDs: []string{"s2", "s3"},
		Stations:   []Stop{{ID: "s2"}, {ID: "s3"}},
	}}
	if diff := cmp.Diff(wantRoutes, catalog.RouteOptions("s1", "line:1")); diff != "" {
		t.Errorf(`RouteOptions("s1", "line:1") (-want +got):`+"\n%s", diff)
	}
	// A line without a name is not offered, but its ID still resolves.
	if got := catalog.RouteOptions("s1", "line:2"); len(got) != 1 || got[0].Label != "Richtung Two" {
		t.Errorf(`RouteOptions("s1", "line:2") = %+v, want one option towards Two`, got)
	}
}

func TestCatalogLeavesOutStopsWithoutAnID(t *testing.T) {
	catalog := decodeTestCatalog(t, `[{"id":"a","name":"A","sublines":[{"stationSequence":[
		{"id":"s1","name":"One"}, {"id":" \n ","name":"blank"}, {"name":"none"}, {"id":null,"name":"null"}, "s9", {"id":"s2","name":"Two"}
	]}]}]`)
	want := []RouteOption{{
		LineID:     "a",
		Label:      "Richtung Two",
		StationIDs: []string{"s2"},
		Stations:   []Stop{{ID: "s2", Name: "Two"}},
	}}
	if diff := cmp.Diff(want, catalog.RouteOptions("s1", "a")); diff != "" {
		t.Errorf(`RouteOptions("s1", "a") (-want +got):`+"\n%s", diff)
	}
}

func TestCatalogAcceptsNumbersAsTexts(t *testing.T) {
	catalog := decodeTestCatalog(t, `[{"id":5,"name":21,"carrierNameShort":7,"sublines":[{"vehicleType":"BUS","stationSequence":[{"id":100,"name":1},{"id":200,"name":2}]}]}]`)
	want := []LineOption{{ID: "5", Name: "21", Product: "BUS", ProductLabel: "Bus", Carrier: "7"}}
	if diff := cmp.Diff(want, catalog.LinesAt("100")); diff != "" {
		t.Errorf(`LinesAt("100") (-want +got):`+"\n%s", diff)
	}
	if got := catalog.RouteOptions("100", "5"); len(got) != 1 || got[0].Label != "Richtung 2" {
		t.Errorf(`RouteOptions("100", "5") = %+v, want one option towards 2`, got)
	}
}

func TestCatalogSharesStopsBetweenBranches(t *testing.T) {
	const sequence = `[{"id":"s1","name":"One"},{"id":"s2","name":"Two"},{"id":"s3","name":"Three"}]`
	catalog := decodeTestCatalog(t, `[
		{"id":"a","name":"A","sublines":[{"stationSequence":`+sequence+`},{"stationSequence":`+sequence+`}]},
		{"id":"b","name":"B","sublines":[{"stationSequence":`+sequence+`},{"stationSequence":[{"id":"s1","name":"One (other name)"}]}]}
	]`)
	if got := len(catalog.stops); got != 4 {
		t.Errorf("catalog stores %d stops, want the 4 distinct ones", got)
	}
	if got := len(catalog.LinesAt("s1")); got != 2 {
		t.Errorf(`LinesAt("s1") returned %d lines, want 2`, got)
	}
}

func TestCatalogAnswersForUnknownIDs(t *testing.T) {
	catalog := decodeTestCatalog(t, `[{"id":"a","name":"A","sublines":[{"stationSequence":[{"id":"s1","name":"One"}]}]}]`)
	if got := catalog.LinesAt("unknown"); got != nil {
		t.Errorf(`LinesAt("unknown") = %+v, want nil`, got)
	}
	if got := catalog.LinesAt(""); got != nil {
		t.Errorf(`LinesAt("") = %+v, want nil`, got)
	}
	if got := catalog.RouteOptions("s1", ""); got != nil {
		t.Errorf(`RouteOptions("s1", "") = %+v, want nil`, got)
	}
	if got := catalog.RouteOptions("s1", "a"); got != nil {
		t.Errorf(`RouteOptions("s1", "a") = %+v, want nil at the last stop`, got)
	}
	if got := RouteStations(nil, "x"); got != nil {
		t.Errorf("RouteStations(nil) = %+v, want nil", got)
	}
}

// TestCatalogQueries asks a catalog of many lines for the lines at a station,
// for the routes of a line and for the stations along them.
func TestCatalogQueries(t *testing.T) {
	type stop struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var table struct {
		Document string `json:"document"`
		LinesAt  []struct {
			StationID string `json:"station_id"`
			Want      []struct {
				ID           string `json:"id"`
				Name         string `json:"name"`
				Product      string `json:"product"`
				ProductLabel string `json:"product_label"`
				Carrier      string `json:"carrier"`
			} `json:"want"`
		} `json:"lines_at"`
		RouteOptions []struct {
			StationID string `json:"station_id"`
			LineID    string `json:"line_id"`
			Want      []struct {
				LineID     string   `json:"line_id"`
				Label      string   `json:"label"`
				StationIDs []string `json:"station_ids"`
				Stations   []stop   `json:"stations"`
			} `json:"want"`
		} `json:"route_options"`
		RouteStations []struct {
			StationID string `json:"station_id"`
			LineID    string `json:"line_id"`
			Query     string `json:"query"`
			Want      []stop `json:"want"`
		} `json:"route_stations"`
	}
	readTestdata(t, "catalog.json", &table)
	srv := geofoxtest.NewServer(t)
	srv.Respond("listLines", geofoxtest.Response{Body: table.Document})
	catalog, err := newClient(t, srv, Options{}).Lines(context.Background())
	if err != nil {
		t.Fatalf("Lines() = %v, want the catalog of testdata/catalog.json", err)
	}

	for _, q := range table.LinesAt {
		var want []LineOption
		for _, w := range q.Want {
			want = append(want, LineOption(w))
		}
		if diff := cmp.Diff(want, catalog.LinesAt(q.StationID), cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("LinesAt(%q) differs (-want +got):\n%s", q.StationID, diff)
		}
	}
	for _, q := range table.RouteOptions {
		var want []RouteOption
		for _, w := range q.Want {
			option := RouteOption{LineID: w.LineID, Label: w.Label, StationIDs: w.StationIDs}
			for _, s := range w.Stations {
				option.Stations = append(option.Stations, Stop(s))
			}
			want = append(want, option)
		}
		if diff := cmp.Diff(want, catalog.RouteOptions(q.StationID, q.LineID), cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("RouteOptions(%q, %q) differs (-want +got):\n%s", q.StationID, q.LineID, diff)
		}
	}
	for _, q := range table.RouteStations {
		var want []Stop
		for _, s := range q.Want {
			want = append(want, Stop(s))
		}
		got := RouteStations(catalog.RouteOptions(q.StationID, q.LineID), q.Query)
		if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("RouteStations(RouteOptions(%q, %q), %q) differs (-want +got):\n%s", q.StationID, q.LineID, q.Query, diff)
		}
	}
}

// TestProductOf reads vehicle types in every shape Geofox sends them and
// checks the label of the product found.
func TestProductOf(t *testing.T) {
	var cases []struct {
		In      json.RawMessage `json:"in"`
		Product string          `json:"product"`
		Label   string          `json:"label"`
	}
	readTestdata(t, "products.json", &cases)
	for _, c := range cases {
		got := productOf(c.In)
		if got != c.Product {
			t.Errorf("productOf(%s) = %q, want %q", c.In, got, c.Product)
		}
		if label := ProductLabel(got); label != c.Label {
			t.Errorf("ProductLabel(%q) = %q, want %q", got, label, c.Label)
		}
		var text string
		if json.Unmarshal(c.In, &text) == nil {
			if label := ProductLabel(text); label != c.Label {
				t.Errorf("ProductLabel(%q) = %q, want %q", text, label, c.Label)
			}
		}
	}
}

func TestProductLabelCoversEveryProduct(t *testing.T) {
	tests := []struct {
		product string
		want    string
	}{
		{product: "UBAHN", want: "U-Bahn"},
		{product: "SBAHN", want: "S-Bahn"},
		{product: "ABAHN", want: "A-Bahn"},
		{product: "AKN", want: "AKN"},
		{product: "RBAHN", want: "Regionalbahn"},
		{product: "FBAHN", want: "Fernbahn"},
		{product: "ZUG", want: "Bahn"},
		{product: "TRAIN", want: "Bahn"},
		{product: "BUS", want: "Bus"},
		{product: "STADTBUS", want: "Stadtbus"},
		{product: "REGIONALBUS", want: "Regionalbus"},
		{product: "METROBUS", want: "MetroBus"},
		{product: "SCHNELLBUS", want: "SchnellBus"},
		{product: "NACHTBUS", want: "NachtBus"},
		{product: "XPRESSBUS", want: "XpressBus"},
		{product: "AST", want: "Anruf-Sammeltaxi"},
		{product: "SCHIFF", want: "Fähre"},
		{product: "FAEHRE", want: "Fähre"},
		{product: " nacht-bus ", want: "NachtBus"},
		{product: "UNKNOWN", want: "Unbekanntes Verkehrsmittel"},
		{product: "", want: "Unbekanntes Verkehrsmittel"},
	}
	for _, test := range tests {
		if got := ProductLabel(test.product); got != test.want {
			t.Errorf("ProductLabel(%q) = %q, want %q", test.product, got, test.want)
		}
	}
}
