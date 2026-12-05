package board

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
)

const fakeCredentials = "GEOFOX_USER=fake-geofox-user\nGEOFOX_PASSWORD=fake-geofox-password\n"

// A fixture is a Service whose files live in a temporary directory and whose
// Geofox requests reach a stand-in through a real TLS transport.
type fixture struct {
	dir     string
	service *Service
	geofox  *geofoxtest.Server
	// network cuts the connection to the stand-in when set to offline.
	network *switchable
	log     *recorder
	loc     *time.Location
}

// inBubble runs test in a synctest bubble whose clock reads start when test
// begins. The fixture it receives has the example configuration and fake
// credentials in place.
func inBubble(t *testing.T, start time.Time, test func(t *testing.T, f *fixture)) {
	t.Helper()
	// The stand-in runs outside of the bubble: its goroutines wait for the
	// network, which would keep the bubble's clock from ever advancing.
	srv := geofoxtest.NewServer(t)
	issued := time.Now()
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(start))
		test(t, newFixture(t, srv, issued))
	})
}

// noon is the start of most tests: a summer day, far from any change of the
// UTC offset and outside the night window of the example configuration.
func noon(t *testing.T) time.Time {
	t.Helper()
	return time.Date(2026, 7, 27, 12, 0, 0, 0, berlin(t))
}

// newFixture returns a fixture for the stand-in srv, whose certificate was
// issued at the time issued.
func newFixture(t *testing.T, srv *geofoxtest.Server, issued time.Time) *fixture {
	t.Helper()
	client := srv.Client()
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("geofoxtest client uses a %T, want *http.Transport", client.Transport)
	}
	// An idle connection would keep a goroutine waiting for the network.
	transport.DisableKeepAlives = true
	// The clock of a bubble is not the clock the certificate was issued by.
	transport.TLSClientConfig = transport.TLSClientConfig.Clone()
	transport.TLSClientConfig.Time = func() time.Time { return issued }
	network := &switchable{base: transport}

	f := &fixture{
		dir:     t.TempDir(),
		geofox:  srv,
		network: network,
		log:     &recorder{},
		loc:     berlin(t),
	}
	f.service = f.newService(t)
	writeFile(t, f.path("config.json"), exampleConfig(t))
	writeFile(t, f.path("credentials.env"), fakeCredentials)
	return f
}

// newService returns another service for the files of the fixture, as after
// a restart of the process.
func (f *fixture) newService(t *testing.T) *Service {
	t.Helper()
	service, err := New(Options{
		ConfigPath:         f.path("config.json"),
		CredentialsPath:    f.path("credentials.env"),
		StationCachePath:   f.path("stations.json"),
		DepartureCachePath: f.path("departures.json"),
		Gate:               geofox.NewGate(f.path("geofox-rate-limit.json"), 0),
		HTTPClient:         &http.Client{Transport: f.network},
		Location:           f.loc,
		Logger:             slog.New(f.log),
		Version:            "0.1.0-test",
	})
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	return service
}

func (f *fixture) path(name string) string { return filepath.Join(f.dir, name) }

// requests returns how many calls of endpoint the stand-in received.
func (f *fixture) requests(endpoint string) int {
	n := 0
	for _, r := range f.geofox.Requests() {
		if r.Endpoint == endpoint {
			n++
		}
	}
	return n
}

// exampleConfig returns the configuration the tests start from: two stations
// with their Geofox IDs and four routes. It is a fixture of its own, so that the
// example configuration of the repository can change freely.
func exampleConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join("testdata", "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	return string(data)
}

// editedConfig returns the example configuration after edit changed its
// decoded form.
func editedConfig(t *testing.T, edit func(config map[string]any)) string {
	t.Helper()
	var config map[string]any
	if err := json.Unmarshal([]byte(exampleConfig(t)), &config); err != nil {
		t.Fatalf("json.Unmarshal(example configuration) = %v", err)
	}
	edit(config)
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("json.Marshal(edited configuration) = %v", err)
	}
	return string(data)
}

// A scripted departure is one entry of a Geofox departure list. The zero
// value matches the first route of the example configuration.
type scripted struct {
	Line      string
	Direction string
	StationID string
	Offset    int // minutes after the request
	Delay     int // seconds
	Cancelled bool
}

// departureList returns the Geofox answer that lists the given departures.
func departureList(t *testing.T, departures ...scripted) geofoxtest.Response {
	t.Helper()
	type line struct {
		Name      string `json:"name"`
		Direction string `json:"direction"`
	}
	type station struct {
		ID string `json:"id"`
	}
	type entry struct {
		Line       line    `json:"line"`
		Station    station `json:"station"`
		TimeOffset int     `json:"timeOffset"`
		Delay      int     `json:"delay"`
		Cancelled  bool    `json:"cancelled,omitempty"`
	}
	answer := struct {
		ReturnCode string  `json:"returnCode"`
		Departures []entry `json:"departures"`
	}{ReturnCode: "OK", Departures: []entry{}}
	for _, d := range departures {
		if d.Line == "" {
			d.Line, d.Direction, d.StationID = "186", "S Othmarschen", "Master:82039"
		}
		answer.Departures = append(answer.Departures, entry{
			Line:       line{Name: d.Line, Direction: d.Direction},
			Station:    station{ID: d.StationID},
			TimeOffset: d.Offset,
			Delay:      d.Delay,
			Cancelled:  d.Cancelled,
		})
	}
	body, err := json.Marshal(answer)
	if err != nil {
		t.Fatalf("json.Marshal(departure list) = %v", err)
	}
	return geofoxtest.Response{Body: string(body)}
}

// An answer is one scripted response of the stand-in, as the tables of
// testdata describe it.
type answer struct {
	// Status is the HTTP status. Zero means 200.
	Status int `json:"status"`
	// RetryAfter is the value of the Retry-After header, if not empty.
	RetryAfter string `json:"retry_after"`
	// Body is the response body, unless File or Results stand for it.
	Body string `json:"body"`
	// File names the file of testdata that holds the body.
	File string `json:"file"`
	// Results makes the body the answer to a station search that found the
	// entries of station_directory.json with these IDs, in this order.
	Results []string `json:"results"`
}

// response returns the answer in the form the stand-in takes.
func (a answer) response(t *testing.T) geofoxtest.Response {
	t.Helper()
	response := geofoxtest.Response{Status: a.Status, Header: http.Header{}, Body: a.Body}
	switch {
	case a.File != "":
		response.Body = readTestdata(t, a.File)
	case a.Results != nil:
		response.Body = stationSearchAnswer(t, a.Results)
	}
	if a.RetryAfter != "" {
		response.Header.Set("Retry-After", a.RetryAfter)
	}
	return response
}

// stationSearchAnswer returns the Geofox answer that lists the entries of
// station_directory.json with the given IDs.
func stationSearchAnswer(t *testing.T, ids []string) string {
	t.Helper()
	var directory []json.RawMessage
	readTable(t, "station_directory.json", &directory)
	byID := map[string]json.RawMessage{}
	for _, entry := range directory {
		var station struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(entry, &station); err != nil {
			t.Fatalf("json.Unmarshal(entry of station_directory.json) = %v", err)
		}
		byID[station.ID] = entry
	}
	answer := struct {
		ReturnCode string            `json:"returnCode"`
		Results    []json.RawMessage `json:"results"`
	}{ReturnCode: "OK", Results: []json.RawMessage{}}
	for _, id := range ids {
		entry, ok := byID[id]
		if !ok {
			t.Fatalf("station_directory.json has no entry %q", id)
		}
		answer.Results = append(answer.Results, entry)
	}
	body, err := json.Marshal(answer)
	if err != nil {
		t.Fatalf("json.Marshal(station search answer) = %v", err)
	}
	return string(body)
}

// A script is how Geofox behaves during one case or step of a table in
// testdata, and what it is asked meanwhile.
type script struct {
	// Geofox holds the answers of every endpoint that is scripted anew, in
	// the order of the calls. The last answer repeats.
	Geofox map[string][]answer `json:"geofox"`
	// Offline reports that the network is down: no request gets through.
	Offline bool `json:"offline"`
	// Requests is how many requests are sent to each endpoint, whether they
	// get through or not.
	Requests map[string]int `json:"requests"`
}

// apply makes the stand-in and the network of f behave as the script says.
func (s script) apply(t *testing.T, f *fixture) {
	t.Helper()
	f.network.offline.Store(s.Offline)
	for endpoint, answers := range s.Geofox {
		var responses []geofoxtest.Response
		for _, a := range answers {
			responses = append(responses, a.response(t))
		}
		f.geofox.Respond(endpoint, responses...)
	}
}

// A switchable is a transport that can be cut, as when the network is down.
// It keeps all requests, whether they got through or not.
type switchable struct {
	base    http.RoundTripper
	offline atomic.Bool

	mu       sync.Mutex
	requests []sentRequest
}

// A sentRequest is a request that was handed to a switchable.
type sentRequest struct {
	endpoint string
	body     []byte
}

func (s *switchable) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		var err error
		body, err = io.ReadAll(r.Body)
		r.Body.Close()
		if err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	s.requests = append(s.requests, sentRequest{endpoint: path.Base(r.URL.Path), body: body})
	s.mu.Unlock()
	if s.offline.Load() {
		return nil, errors.New("network is down")
	}
	// A transport must leave the request it was given as it is.
	forwarded := r.Clone(r.Context())
	forwarded.Body = io.NopCloser(bytes.NewReader(body))
	return s.base.RoundTrip(forwarded)
}

// sent returns how many requests went to each endpoint after the first skip
// requests, and the total number of requests so far.
func (s *switchable) sent(skip int) (calls map[string]int, total int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	calls = map[string]int{}
	for _, r := range s.requests[skip:] {
		calls[r.endpoint]++
	}
	return calls, len(s.requests)
}

// bodies returns the bodies of the requests that went to endpoint after the
// first skip requests, oldest first.
func (s *switchable) bodies(endpoint string, skip int) [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	var bodies [][]byte
	for _, r := range s.requests[skip:] {
		if r.endpoint == endpoint {
			bodies = append(bodies, r.body)
		}
	}
	return bodies
}

// A recorder is a log handler that keeps the messages it receives.
type recorder struct {
	mu       sync.Mutex
	messages []string
}

func (r *recorder) Enabled(context.Context, slog.Level) bool { return true }

func (r *recorder) Handle(_ context.Context, record slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messages = append(r.messages, record.Level.String()+" "+record.Message)
	return nil
}

func (r *recorder) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *recorder) WithGroup(string) slog.Handler      { return r }

// count returns how many messages equal message, level included.
func (r *recorder) count(message string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, m := range r.messages {
		if m == message {
			n++
		}
	}
	return n
}
