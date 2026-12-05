package web

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"
	"golang.org/x/net/html"

	"github.com/tboock/hvv-anzeiger-go/internal/board"
	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

const (
	testPassword = "korrektes-testpasswort"
	// testPasswordHash is a hash of testPassword with few iterations, so
	// that tests do not wait for the key derivation.
	testPasswordHash = "pbkdf2-sha256$1000$AQIDBAUGBwgJCgsMDQ4PEA==$pYd9NVFGnjBu44dUGB1ioXUF79NIZmyzb6gbB7MNeCo="
	// initialPasswordHash is a hash of webauth.InitialPassword.
	initialPasswordHash = "pbkdf2-sha256$1000$AQIDBAUGBwgJCgsMDQ4PEA==$CcaQCaViiB3VBj6iuxfMWIADn2ymuplCbJHZGhEC3k8="
	testDeviceToken     = "fake-device-token-0123456789-abcdefghijklmn"
	// testConfig is a hand-written configuration with two stations. It is
	// valid, but not in the form the store writes.
	testConfig = "testdata/config.json"
	// testCredentials is the content of credentials.env.
	testCredentials = "GEOFOX_USER=fake-geofox-user\nGEOFOX_PASSWORD=fake-geofox-password\n"
)

// fixture is a server with its state directory. Its Geofox requests reach a
// stand-in through a real TLS transport.
type fixture struct {
	dir    string
	server *Server
	store  *config.Store
	auth   *webauth.Authenticator
	board  *board.Service
	geofox *geofoxtest.Server
	// network cuts the connection to the stand-in when set to offline.
	network *switchable
}

// newFixture returns a server whose state lives in a temporary directory,
// with the configuration testConfig and Geofox credentials.
func newFixture(t *testing.T, settings webauth.Settings) *fixture {
	t.Helper()
	srv := geofoxtest.NewServer(t)
	return newFixtureFor(t, settings, srv, srv.Client().Transport)
}

// newFixtureFor returns a fixture whose Geofox requests go through transport
// to the stand-in srv.
func newFixtureFor(t *testing.T, settings webauth.Settings, srv *geofoxtest.Server, transport http.RoundTripper) *fixture {
	t.Helper()
	f := &fixture{dir: t.TempDir(), geofox: srv, network: &switchable{base: transport}}
	data, err := os.ReadFile(testConfig)
	if err != nil {
		t.Fatalf("read the test configuration: %v", err)
	}
	f.write(t, "config.json", data)
	f.write(t, "credentials.env", []byte(testCredentials))
	f.store, err = config.NewStore(f.path("config.json"), config.StoreOptions{ProducerVersion: "test"})
	if err != nil {
		t.Fatalf("config.NewStore() = %v", err)
	}
	location, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("time.LoadLocation() = %v", err)
	}
	f.board, err = board.New(board.Options{
		ConfigPath:         f.path("config.json"),
		CredentialsPath:    f.path("credentials.env"),
		StationCachePath:   f.path("stations.json"),
		DepartureCachePath: f.path("departures.json"),
		Gate:               geofox.NewGate(f.path("geofox-rate-limit.json"), 0),
		HTTPClient:         &http.Client{Transport: f.network},
		Location:           location,
		Version:            "test",
	})
	if err != nil {
		t.Fatalf("board.New() = %v", err)
	}
	f.auth = webauth.NewAuthenticator(settings, f.path("web.env"))
	f.server, err = NewServer(Options{
		Store:           f.store,
		Auth:            f.auth,
		Board:           f.board,
		CredentialsPath: f.path("credentials.env"),
		Location:        location,
	})
	if err != nil {
		t.Fatalf("NewServer() = %v", err)
	}
	return f
}

// write puts a file into the state directory.
func (f *fixture) write(t *testing.T, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(f.path(name), data, 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// removeFile deletes a file of a fixture.
func removeFile(path string) error { return os.Remove(path) }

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

// A switchable is a transport that can be cut, as when the network is down.
type switchable struct {
	base    http.RoundTripper
	offline atomic.Bool
}

func (s *switchable) RoundTrip(r *http.Request) (*http.Response, error) {
	if s.offline.Load() {
		return nil, errors.New("network is down")
	}
	return s.base.RoundTrip(r)
}

func (f *fixture) path(name string) string { return filepath.Join(f.dir, name) }

// protected are the settings of a server with a web password and a device
// token.
func protected() webauth.Settings {
	return webauth.Settings{PasswordHash: testPasswordHash, DeviceToken: testDeviceToken}
}

// basic returns the Authorization header value for the web password.
func basic(password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(webauth.Username+":"+password))
}

// do sends a request from the local machine to the handler of the server.
// A non-nil form is sent as the body of a POST.
func (f *fixture) do(method, target, authorization string, form url.Values) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	request := httptest.NewRequest(method, target, body)
	request.RemoteAddr = "127.0.0.1:40000"
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	recorder := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(recorder, request)
	return recorder
}

// noticeOf returns the text of the first notice of a page, or "".
func noticeOf(page string) string {
	doc, err := parseDocument(page)
	if err != nil {
		return ""
	}
	notice := findFirst(doc.main, func(n *html.Node) bool { return hasClass(n, "notice") })
	if notice == nil {
		return ""
	}
	return textOf(notice)
}

// headingOf returns the text of the first h1 of a page, or "".
func headingOf(page string) string {
	doc, err := parseDocument(page)
	if err != nil {
		return ""
	}
	heading := findFirst(doc.main, func(n *html.Node) bool { return isElement(n, "h1") })
	if heading == nil {
		return ""
	}
	return textOf(heading)
}

func TestNewServerRequiresOptions(t *testing.T) {
	f := newFixture(t, protected())
	complete := Options{Store: f.store, Auth: f.auth, Board: f.board, Location: time.UTC}

	tests := []struct {
		name   string
		change func(*Options)
	}{
		{name: "store", change: func(o *Options) { o.Store = nil }},
		{name: "authenticator", change: func(o *Options) { o.Auth = nil }},
		{name: "board", change: func(o *Options) { o.Board = nil }},
		{name: "location", change: func(o *Options) { o.Location = nil }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			opts := complete
			test.change(&opts)
			if _, err := NewServer(opts); err == nil {
				t.Errorf("NewServer() without %s = nil error, want an error", test.name)
			}
		})
	}
	if _, err := NewServer(complete); err != nil {
		t.Errorf("NewServer(complete options) = %v, want nil", err)
	}
}

func TestCheckExposure(t *testing.T) {
	tests := []struct {
		name     string
		host     string
		settings webauth.Settings
		// transport is PlainHTTP unless the case says otherwise.
		transport Transport
		want      string // message, "" for nil
	}{
		{name: "loopback address without anything", host: "127.0.0.1"},
		{name: "localhost without anything", host: "localhost"},
		{name: "IPv6 loopback without anything", host: "::1"},
		{
			name: "all interfaces without password", host: "0.0.0.0", transport: TLS,
			want: "Für einen nicht-lokalen Webhost muss HVV_WEB_PASSWORD_HASH gesetzt sein",
		},
		{
			name: "initial password without forced change", host: "0.0.0.0", transport: TLS,
			settings: webauth.Settings{PasswordHash: initialPasswordHash},
			want:     "Vor dem LAN-Start ein individuelles Webpasswort einrichten",
		},
		{
			name: "initial password with forced change", host: "0.0.0.0", transport: TLS,
			settings: webauth.Settings{PasswordHash: initialPasswordHash, MustChange: true},
		},
		{
			name: "own password without TLS", host: "192.0.2.7",
			settings: webauth.Settings{PasswordHash: testPasswordHash},
			want: "Für einen nicht-lokalen Webhost muss TLS mit Zertifikat und Schlüssel aktiviert sein; " +
				"übernimmt ein Reverse-Proxy vor dem Dienst TLS, erlaubt --plain_http unverschlüsseltes HTTP",
		},
		{
			name: "own password with TLS", host: "192.0.2.7", transport: TLS,
			settings: webauth.Settings{PasswordHash: testPasswordHash},
		},
		{
			name: "own password behind a reverse proxy", host: "0.0.0.0", transport: ProxiedHTTP,
			settings: webauth.Settings{PasswordHash: testPasswordHash},
		},
		{
			name: "initial password with forced change behind a reverse proxy", host: "0.0.0.0", transport: ProxiedHTTP,
			settings: webauth.Settings{PasswordHash: initialPasswordHash, MustChange: true},
		},
		{
			name: "no password behind a reverse proxy", host: "0.0.0.0", transport: ProxiedHTTP,
			want: "Für einen nicht-lokalen Webhost muss HVV_WEB_PASSWORD_HASH gesetzt sein",
		},
		{
			name: "initial password without forced change behind a reverse proxy", host: "0.0.0.0", transport: ProxiedHTTP,
			settings: webauth.Settings{PasswordHash: initialPasswordHash},
			want:     "Vor dem LAN-Start ein individuelles Webpasswort einrichten",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			auth := webauth.NewAuthenticator(test.settings, filepath.Join(t.TempDir(), "web.env"))
			err := CheckExposure(test.host, auth, test.transport)
			if test.want == "" {
				if err != nil {
					t.Errorf("CheckExposure(%q, transport %d) = %v, want nil", test.host, test.transport, err)
				}
				return
			}
			var refused *ExposureError
			if !errors.As(err, &refused) || refused.Message != test.want {
				t.Errorf("CheckExposure(%q, transport %d) = %v, want an *ExposureError saying %q", test.host, test.transport, err, test.want)
			}
		})
	}
}

func TestGatesInFrontOfRouter(t *testing.T) {
	tests := []struct {
		name          string
		settings      webauth.Settings
		method        string
		target        string
		remote        string
		authorization string
		wantStatus    int
		wantHeader    string // "Name: value" that must be present, or ""
	}{
		{
			name: "health probe from the local machine", settings: protected(),
			method: http.MethodGet, target: healthPath, remote: "127.0.0.1:1", wantStatus: http.StatusNoContent,
		},
		{
			name: "health probe from the local machine over IPv6", settings: protected(),
			method: http.MethodGet, target: healthPath, remote: "[::1]:1", wantStatus: http.StatusNoContent,
		},
		{
			name: "health probe from the network", settings: protected(),
			method: http.MethodGet, target: healthPath, remote: "192.0.2.10:1", wantStatus: http.StatusUnauthorized,
			wantHeader: `WWW-Authenticate: Basic realm="hvv-anzeiger"`,
		},
		{
			name: "health probe from the network with password", settings: protected(),
			method: http.MethodGet, target: healthPath, remote: "192.0.2.10:1", authorization: basic(testPassword),
			wantStatus: http.StatusNotFound,
		},
		{
			name: "health probe with POST", settings: protected(),
			method: http.MethodPost, target: healthPath, remote: "127.0.0.1:1", wantStatus: http.StatusUnauthorized,
		},
		{
			name: "unknown path without password", settings: protected(),
			method: http.MethodGet, target: "/unknown", remote: "127.0.0.1:1", wantStatus: http.StatusUnauthorized,
		},
		{
			name: "unknown path with password", settings: protected(),
			method: http.MethodGet, target: "/unknown", remote: "127.0.0.1:1", authorization: basic(testPassword),
			wantStatus: http.StatusNotFound,
		},
		{
			name: "wrong password", settings: protected(),
			method: http.MethodGet, target: "/settings", remote: "127.0.0.1:1", authorization: basic("falsches-testpasswort"),
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "non-ASCII password", settings: protected(),
			method: http.MethodGet, target: "/settings", remote: "127.0.0.1:1", authorization: basic("pässwört-mit-ümläuten"),
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "device feed without token", settings: protected(),
			method: http.MethodGet, target: deviceFeedPath, remote: "127.0.0.1:1", wantStatus: http.StatusUnauthorized,
			wantHeader: `WWW-Authenticate: Bearer realm="hvv-anzeiger-cyd"`,
		},
		{
			name: "device feed with the web password", settings: protected(),
			method: http.MethodGet, target: deviceFeedPath, remote: "127.0.0.1:1", authorization: basic(testPassword),
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "device feed with a non-ASCII token", settings: protected(),
			method: http.MethodGet, target: deviceFeedPath, remote: "127.0.0.1:1", authorization: "Bearer töken",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "device token on a web route", settings: protected(),
			method: http.MethodGet, target: "/settings", remote: "127.0.0.1:1", authorization: "Bearer " + testDeviceToken,
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "known path with another method", settings: protected(),
			method: http.MethodPut, target: "/settings", remote: "127.0.0.1:1", authorization: basic(testPassword),
			wantStatus: http.StatusMethodNotAllowed, wantHeader: "Allow: GET, HEAD, POST",
		},
		{
			name: "method without password", settings: protected(),
			method: http.MethodPut, target: "/settings", remote: "127.0.0.1:1", wantStatus: http.StatusUnauthorized,
		},
		{
			name: "HEAD on a page", settings: protected(),
			method: http.MethodHead, target: "/config-backup", remote: "127.0.0.1:1", authorization: basic(testPassword),
			wantStatus: http.StatusOK,
		},
		{
			name: "trailing slash", settings: protected(),
			method: http.MethodGet, target: "/settings/", remote: "127.0.0.1:1", authorization: basic(testPassword),
			wantStatus: http.StatusNotFound,
		},
		{
			name: "removed restart route", settings: protected(),
			method: http.MethodPost, target: "/system/restart", remote: "127.0.0.1:1", authorization: basic(testPassword),
			wantStatus: http.StatusNotFound,
		},
		{
			name:   "open server without credentials",
			method: http.MethodGet, target: "/config-backup", remote: "127.0.0.1:1", wantStatus: http.StatusOK,
		},
		{
			name:     "pending password change redirects pages",
			settings: webauth.Settings{PasswordHash: initialPasswordHash, MustChange: true},
			method:   http.MethodGet, target: "/settings", remote: "127.0.0.1:1", authorization: basic(webauth.InitialPassword),
			wantStatus: http.StatusSeeOther, wantHeader: "Location: /change-password",
		},
		{
			name:     "pending password change redirects unknown paths",
			settings: webauth.Settings{PasswordHash: initialPasswordHash, MustChange: true},
			method:   http.MethodGet, target: "/unknown", remote: "127.0.0.1:1", authorization: basic(webauth.InitialPassword),
			wantStatus: http.StatusSeeOther, wantHeader: "Location: /change-password",
		},
		{
			name:     "pending password change shows the form",
			settings: webauth.Settings{PasswordHash: initialPasswordHash, MustChange: true},
			method:   http.MethodGet, target: passwordChangePath, remote: "127.0.0.1:1", authorization: basic(webauth.InitialPassword),
			wantStatus: http.StatusOK,
		},
		{
			name:     "pending password change forbids other forms",
			settings: webauth.Settings{PasswordHash: initialPasswordHash, MustChange: true},
			method:   http.MethodPost, target: "/config/backup", remote: "127.0.0.1:1", authorization: basic(webauth.InitialPassword),
			wantStatus: http.StatusForbidden,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t, test.settings)
			request := httptest.NewRequest(test.method, test.target, nil)
			request.RemoteAddr = test.remote
			if test.authorization != "" {
				request.Header.Set("Authorization", test.authorization)
			}
			got := httptest.NewRecorder()
			f.server.Handler().ServeHTTP(got, request)

			if got.Code != test.wantStatus {
				t.Errorf("%s %s status = %d, want %d", test.method, test.target, got.Code, test.wantStatus)
			}
			if name, value, found := strings.Cut(test.wantHeader, ": "); found && got.Header().Get(name) != value {
				t.Errorf("%s %s header %s = %q, want %q", test.method, test.target, name, got.Header().Get(name), value)
			}
			wantHeaders := http.Header{
				"Cache-Control":           {"no-store"},
				"X-Content-Type-Options":  {"nosniff"},
				"Referrer-Policy":         {"no-referrer"},
				"X-Frame-Options":         {"DENY"},
				"Content-Security-Policy": {contentSecurityPolicy},
			}
			gotHeaders := http.Header{}
			for name := range wantHeaders {
				gotHeaders[name] = got.Header().Values(name)
			}
			if diff := cmp.Diff(wantHeaders, gotHeaders); diff != "" {
				t.Errorf("%s %s security headers differ (-want +got):\n%s", test.method, test.target, diff)
			}
		})
	}
}

func TestErrorPages(t *testing.T) {
	f := newFixture(t, protected())
	tests := []struct {
		method string
		target string
		want   int
	}{
		{method: http.MethodGet, target: "/unknown", want: http.StatusNotFound},
		{method: http.MethodDelete, target: "/settings", want: http.StatusMethodNotAllowed},
	}
	for _, test := range tests {
		got := f.do(test.method, test.target, basic(testPassword), nil)
		if got.Code != test.want {
			t.Errorf("%s %s status = %d, want %d", test.method, test.target, got.Code, test.want)
			continue
		}
		if heading := headingOf(got.Body.String()); heading != errorHeadings[test.want] {
			t.Errorf("%s %s heading = %q, want %q", test.method, test.target, heading, errorHeadings[test.want])
		}
	}
}

func TestErrorPageForUnlistedStatus(t *testing.T) {
	f := newFixture(t, webauth.Settings{})
	got := httptest.NewRecorder()
	f.server.errorPage(got, http.StatusTeapot, "Erklärung")

	if got.Code != http.StatusTeapot {
		t.Errorf("status = %d, want %d", got.Code, http.StatusTeapot)
	}
	if heading := headingOf(got.Body.String()); heading != "Fehler" {
		t.Errorf("heading = %q, want %q", heading, "Fehler")
	}
	if notice := noticeOf(got.Body.String()); notice != "Erklärung" {
		t.Errorf("notice = %q, want %q", notice, "Erklärung")
	}
}

func TestInFlightLimits(t *testing.T) {
	tests := []struct {
		name    string
		clients []string // remote host of each request held in flight
		next    string   // remote host of the request sent while they wait
		want    int
	}{
		{name: "below both limits", clients: repeat("192.0.2.1", maxInFlightPerClient-1), next: "192.0.2.1", want: http.StatusOK},
		{name: "one client at its limit", clients: repeat("192.0.2.1", maxInFlightPerClient), next: "192.0.2.1", want: http.StatusServiceUnavailable},
		{name: "another client is not affected", clients: repeat("192.0.2.1", maxInFlightPerClient), next: "192.0.2.2", want: http.StatusOK},
		{name: "all slots taken", clients: spread(maxInFlight), next: "192.0.2.250", want: http.StatusServiceUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t, webauth.Settings{})
			entered := make(chan struct{})
			release := make(chan struct{})
			handler := f.server.chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/hold" {
					entered <- struct{}{}
					<-release
				}
			}))

			var held sync.WaitGroup
			for _, client := range test.clients {
				held.Go(func() {
					request := httptest.NewRequest(http.MethodGet, "/hold", nil)
					request.RemoteAddr = client + ":40000"
					handler.ServeHTTP(httptest.NewRecorder(), request)
				})
				<-entered
			}

			request := httptest.NewRequest(http.MethodGet, "/now", nil)
			request.RemoteAddr = test.next + ":40000"
			got := httptest.NewRecorder()
			handler.ServeHTTP(got, request)
			close(release)
			held.Wait()

			if got.Code != test.want {
				t.Errorf("status with %d requests in flight = %d, want %d", len(test.clients), got.Code, test.want)
			}
			if test.want == http.StatusServiceUnavailable && got.Header().Get("Retry-After") != "1" {
				t.Errorf("Retry-After = %q, want %q", got.Header().Get("Retry-After"), "1")
			}

			// Finished requests give their slots back.
			after := httptest.NewRecorder()
			handler.ServeHTTP(after, request)
			if after.Code != http.StatusOK {
				t.Errorf("status after all requests finished = %d, want %d", after.Code, http.StatusOK)
			}
		})
	}
}

// repeat returns n copies of host.
func repeat(host string, n int) []string {
	hosts := make([]string, n)
	for i := range hosts {
		hosts[i] = host
	}
	return hosts
}

// spread returns n different hosts.
func spread(n int) []string {
	hosts := make([]string, n)
	for i := range hosts {
		hosts[i] = fmt.Sprintf("192.0.2.%d", i+1)
	}
	return hosts
}

func TestReadForm(t *testing.T) {
	tests := []struct {
		name          string
		body          string
		contentLength int64 // announced length; 0 means the real one, -1 none
		limit         int64
		want          url.Values
		wantErr       error
	}{
		{name: "fields", body: "a=1&b=zwei+Worte&a=3", limit: 100, want: url.Values{"a": {"1", "3"}, "b": {"zwei Worte"}}},
		{name: "blank value is kept", body: "token=", limit: 100, want: url.Values{"token": {""}}},
		{name: "empty body", body: "", limit: 100, want: url.Values{}},
		{name: "UTF-8", body: "name=Stra%C3%9Fe&ort=Lübeck", limit: 100, want: url.Values{"name": {"Straße"}, "ort": {"Lübeck"}}},
		{name: "Latin-1 fallback", body: "user=\xe4", limit: 100, want: url.Values{"user": {"ä"}}},
		{name: "exactly at the limit", body: "a=12345678", limit: 10, want: url.Values{"a": {"12345678"}}},
		{name: "body above the limit", body: "a=123456789", limit: 10, wantErr: errFormTooLarge},
		{name: "announced length above the limit", body: "x=1", contentLength: 4097, limit: 4096, wantErr: errFormTooLarge},
		{name: "unannounced body above the limit", body: "a=123456789", contentLength: -1, limit: 10, wantErr: errFormTooLarge},
		{name: "malformed escape", body: "a=%zz", limit: 100, wantErr: errFormMalformed},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
			if test.contentLength != 0 {
				request.ContentLength = test.contentLength
			}
			got, err := readForm(httptest.NewRecorder(), request, test.limit)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("readForm(%q, limit %d) error = %v, want %v", test.body, test.limit, err, test.wantErr)
			}
			if diff := cmp.Diff(test.want, got.values); diff != "" {
				t.Errorf("readForm(%q, limit %d) differs (-want +got):\n%s", test.body, test.limit, diff)
			}
		})
	}
}

func TestReadFormWithFailingBody(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/", iotest.ErrReader(errors.New("connection reset")))
	if _, err := readForm(httptest.NewRecorder(), request, 100); !errors.Is(err, errFormMalformed) {
		t.Errorf("readForm(failing body) error = %v, want %v", err, errFormMalformed)
	}
}

func TestErrorTexts(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{err: &ExposureError{Message: "Vor dem LAN-Start ein individuelles Webpasswort einrichten"}, want: "Vor dem LAN-Start ein individuelles Webpasswort einrichten"},
		{err: &rejection{status: http.StatusBadRequest, message: msgOneSource}, want: msgOneSource},
		{err: &partialSave{message: msgPasswordNotSaved, cause: os.ErrPermission}, want: msgPasswordNotSaved + ": permission denied"},
	}
	for _, test := range tests {
		if got := test.err.Error(); got != test.want {
			t.Errorf("%T.Error() = %q, want %q", test.err, got, test.want)
		}
	}
	partial := &partialSave{message: msgPasswordNotSaved, cause: os.ErrPermission}
	if !errors.Is(partial, os.ErrPermission) {
		t.Errorf("errors.Is(%v, os.ErrPermission) = false, want the cause to be reachable", partial)
	}
}

func TestBackupFailure(t *testing.T) {
	f := newFixture(t, protected())
	tests := []struct {
		name        string
		err         error
		wantStatus  int
		wantMessage string
	}{
		{name: "rejection", err: &rejection{status: http.StatusConflict, message: msgPlanGone}, wantStatus: http.StatusConflict, wantMessage: msgPlanGone},
		{name: "CSRF", err: errCSRF, wantStatus: http.StatusForbidden, wantMessage: msgNotAuthorized},
		{name: "permission", err: fmt.Errorf("open: %w", fs.ErrPermission), wantStatus: http.StatusForbidden, wantMessage: msgNotAuthorized},
		{name: "form too large", err: errFormTooLarge, wantStatus: http.StatusRequestEntityTooLarge, wantMessage: msgImportTooLarge},
		{name: "malformed form", err: errFormMalformed, wantStatus: http.StatusBadRequest, wantMessage: msgFormMalformed},
		{name: "missing file", err: fmt.Errorf("open: %w", fs.ErrNotExist), wantStatus: http.StatusBadRequest, wantMessage: msgFileAccess},
		{name: "invalid document", err: &config.ValidationError{Message: "Ungültige Sicherungs-ID"}, wantStatus: http.StatusBadRequest, wantMessage: "Ungültige Sicherungs-ID"},
		{name: "anything else", err: errors.New("disk on fire"), wantStatus: http.StatusBadRequest, wantMessage: msgFileAccess},
	}
	for _, test := range tests {
		status, message := f.server.backupFailure(test.err)
		if status != test.wantStatus || message != test.wantMessage {
			t.Errorf("backupFailure(%s) = %d %q, want %d %q", test.name, status, message, test.wantStatus, test.wantMessage)
		}
	}
}

func TestLookupFailure(t *testing.T) {
	f := newFixture(t, protected())
	tests := []struct {
		name string
		err  error
		want failure
	}{
		{
			name: "input",
			err:  &board.InputError{Message: "Bitte mindestens zwei Zeichen eingeben"},
			want: failure{status: http.StatusBadRequest, message: "Bitte mindestens zwei Zeichen eingeben"},
		},
		{
			name: "missing configuration",
			err:  fmt.Errorf("load: %w", fs.ErrNotExist),
			want: failure{status: http.StatusBadRequest, message: msgConfigMissing},
		},
		{
			name: "invalid configuration",
			err:  &config.ValidationError{Message: "Datei enthält kein gültiges UTF-8-JSON"},
			want: failure{status: http.StatusBadRequest, message: "Datei enthält kein gültiges UTF-8-JSON"},
		},
		{
			name: "anything else",
			err:  errors.New("disk on fire"),
			want: failure{status: http.StatusBadRequest, message: msgLookupFailed},
		},
	}
	for _, test := range tests {
		if got := f.server.lookupFailure(test.err); got != test.want {
			t.Errorf("lookupFailure(%s) = %+v, want %+v", test.name, got, test.want)
		}
	}
}

func TestBoardDocumentOfEmptyView(t *testing.T) {
	got, err := json.Marshal(newBoardDocument(board.View{}))
	if err != nil {
		t.Fatalf("json.Marshal() = %v", err)
	}
	want := `{"departures":[],"error":null,"data_age_seconds":null,"last_updated_label":"","max_age_seconds":0,` +
		`"retry_in_seconds":0,"expired":false,"stale":false,"last_updated":null,"state":"","signal":"","change_summary":""}`
	if string(got) != want {
		t.Errorf("board document of an empty view = %s, want %s", got, want)
	}
}

func TestSettingsPageWithUnreadableFiles(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	t.Run("credentials", func(t *testing.T) {
		f := newFixture(t, protected())
		f.write(t, "credentials.env", []byte("GEOFOX_USER=\xff\xfe\n"))
		// The application ID is a convenience; the page works without it.
		if got := f.do(http.MethodGet, "/settings", basic(testPassword), nil); got.Code != http.StatusOK {
			t.Errorf("GET /settings status = %d, want %d", got.Code, http.StatusOK)
		}
	})
	t.Run("configuration", func(t *testing.T) {
		f := newFixture(t, protected())
		if err := os.Chmod(f.path("config.json"), 0); err != nil {
			t.Fatalf("make the configuration unreadable: %v", err)
		}
		got := f.do(http.MethodGet, "/settings", basic(testPassword), nil)
		if got.Code != http.StatusInternalServerError {
			t.Errorf("GET /settings status = %d, want %d", got.Code, http.StatusInternalServerError)
		}
		if notice, want := noticeOf(got.Body.String()), "Die Konfigurationsdatei ist nicht lesbar."; notice != want {
			t.Errorf("GET /settings notice = %q, want %q", notice, want)
		}
	})
}

func TestClientHost(t *testing.T) {
	tests := []struct {
		remote       string
		want         string
		wantLoopback bool
	}{
		{remote: "127.0.0.1:40000", want: "127.0.0.1", wantLoopback: true},
		{remote: "[::1]:40000", want: "::1", wantLoopback: true},
		{remote: "[::ffff:127.0.0.1]:40000", want: "::ffff:127.0.0.1", wantLoopback: true},
		{remote: "192.0.2.10:40000", want: "192.0.2.10"},
		{remote: "without-port", want: "without-port"},
	}
	for _, test := range tests {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.RemoteAddr = test.remote
		if got := clientHost(request); got != test.want {
			t.Errorf("clientHost(%q) = %q, want %q", test.remote, got, test.want)
		}
		if got := fromLoopback(request); got != test.wantLoopback {
			t.Errorf("fromLoopback(%q) = %t, want %t", test.remote, got, test.wantLoopback)
		}
	}
}

func TestFormFieldIsValidText(t *testing.T) {
	f := form{values: url.Values{"password": {"abc\xffdef"}}}
	if got, want := f.field("password"), "abc�def"; got != want {
		t.Errorf("field(password) = %q, want %q", got, want)
	}
	if got := f.field("missing"); got != "" {
		t.Errorf("field(missing) = %q, want it empty", got)
	}
}

func TestPlanStore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plans := newPlanStore()
		candidate := new(config.Config)

		first, ok := plans.add(candidate, "revision-1")
		if !ok {
			t.Fatal("add() = false for the first plan")
		}
		if len(first) != 64 {
			t.Errorf("token has %d characters, want 64", len(first))
		}
		got, ok := plans.take(first)
		if !ok || got.candidate != candidate || got.baseRevision != "revision-1" {
			t.Errorf("take(first) = %+v, %t, want the plan that was added", got, ok)
		}
		if _, ok := plans.take(first); ok {
			t.Error("take(first) succeeded twice, want a plan to be usable once")
		}

		// A plan can be redeemed until just before its lifetime ends.
		almost, _ := plans.add(candidate, "revision-2")
		time.Sleep(planLifetime - time.Second)
		if _, ok := plans.take(almost); !ok {
			t.Error("take() = false one second before the plan expires")
		}
		expired, _ := plans.add(candidate, "revision-3")
		time.Sleep(planLifetime)
		if _, ok := plans.take(expired); ok {
			t.Error("take() = true for an expired plan")
		}

		// The store is bounded, and expired plans make room again.
		var last string
		for i := range maxPlans {
			if last, ok = plans.add(candidate, "revision"); !ok {
				t.Fatalf("add() = false for plan %d of %d", i+1, maxPlans)
			}
		}
		if _, ok := plans.add(candidate, "revision"); ok {
			t.Errorf("add() = true with %d open plans", maxPlans)
		}
		plans.drop(last)
		if _, ok := plans.add(candidate, "revision"); !ok {
			t.Error("add() = false after a plan was dropped")
		}
		time.Sleep(planLifetime)
		if _, ok := plans.add(candidate, "revision"); !ok {
			t.Error("add() = false after all plans expired")
		}
	})
}

func TestSavedNotice(t *testing.T) {
	f := newFixture(t, protected())
	tests := []struct {
		target string
		want   string
	}{
		{target: "/config-backup", want: ""},
		{target: "/config-backup?saved=1", want: msgBackupSaved},
		{target: "/config-backup?saved=1&saved=1", want: msgBackupSaved},
		{target: "/config-backup?saved=0&saved=1", want: ""},
		{target: "/settings", want: ""},
		{target: "/settings?saved=1", want: msgSettingsSaved},
		{target: "/settings?saved=1&saved=0", want: msgSettingsSaved},
		{target: "/settings?saved=yes", want: ""},
	}
	for _, test := range tests {
		got := f.do(http.MethodGet, test.target, basic(testPassword), nil)
		if got.Code != http.StatusOK {
			t.Errorf("GET %s status = %d, want %d", test.target, got.Code, http.StatusOK)
			continue
		}
		if notice := noticeOf(got.Body.String()); notice != test.want {
			t.Errorf("GET %s notice = %q, want %q", test.target, notice, test.want)
		}
	}
}

func TestSettingsWithUnreadableConfiguration(t *testing.T) {
	tests := []struct {
		name    string
		content *string // nil removes the file
		want    string
	}{
		{name: "missing file", want: "Die Konfigurationsdatei fehlt. Eine Sicherung wiederherstellen oder importieren."},
		{name: "damaged file", content: new("{damaged\n"), want: "Datei enthält kein gültiges UTF-8-JSON"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t, protected())
			if test.content == nil {
				if err := os.Remove(f.path("config.json")); err != nil {
					t.Fatalf("remove the configuration: %v", err)
				}
			} else if err := os.WriteFile(f.path("config.json"), []byte(*test.content), 0o600); err != nil {
				t.Fatalf("damage the configuration: %v", err)
			}

			got := f.do(http.MethodGet, "/settings", basic(testPassword), nil)

			if got.Code != http.StatusInternalServerError {
				t.Errorf("GET /settings status = %d, want %d", got.Code, http.StatusInternalServerError)
			}
			if notice := noticeOf(got.Body.String()); notice != test.want {
				t.Errorf("GET /settings notice = %q, want %q", notice, test.want)
			}
			if !strings.Contains(got.Body.String(), `href="/config-backup"`) {
				t.Error("the error page does not link to the backups")
			}
			if strings.Contains(got.Body.String(), f.dir) {
				t.Error("the error page reveals the state directory")
			}
		})
	}
}

func TestSettingsShowsFieldErrors(t *testing.T) {
	f := newFixture(t, protected())
	fieldErrors := map[string]string{
		"api.refresh_seconds": "api.refresh_seconds muss mindestens 15 sein",
		"stations[1]":         "Haltestelle 2 ist ungültig",
		"stations[0].routes":  "Haltestelle 1: Linie fehlt",
		fieldWebPassword:      "Das Webpasswort muss mindestens 12 Zeichen enthalten",
		fieldGeofoxUser:       "Anwendungs-ID fehlt",
		fieldGeofoxPassword:   "Passwort fehlt",
	}
	got := httptest.NewRecorder()
	f.server.settingsPage(got, http.StatusBadRequest, "Nicht gespeichert: Eingaben prüfen", fieldErrors)

	if got.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", got.Code, http.StatusBadRequest)
	}
	doc, err := parseDocument(got.Body.String())
	if err != nil {
		t.Fatalf("parseDocument() = %v", err)
	}
	shown := make(map[string]string)
	for _, marker := range findAll(doc.main, func(n *html.Node) bool { return hasAttribute(n, "data-field-error") }) {
		shown[attribute(marker, "data-field-error")] = textOf(marker)
	}
	if diff := cmp.Diff(fieldErrors, shown); diff != "" {
		t.Errorf("error markers differ (-want +got):\n%s", diff)
	}
	if notice := noticeOf(got.Body.String()); notice != "Nicht gespeichert: Eingaben prüfen" {
		t.Errorf("notice = %q, want the message", notice)
	}
}

func TestErrorMarkers(t *testing.T) {
	tests := []struct {
		field string
		want  []string
	}{
		{field: "api.refresh_seconds", want: []string{"api.refresh_seconds"}},
		{field: "display.time_mode", want: []string{"display.time_mode"}},
		{field: "night_shutdown.end", want: []string{"night_shutdown.end"}},
		{field: "stations[0]", want: []string{"stations[0]"}},
		{field: "stations[2].label", want: []string{"stations[2]"}},
		{field: "stations[1].routes", want: []string{"stations[1]", "stations[1].routes"}},
		{field: "stations[1].routes.filter_mode", want: []string{"stations[1]", "stations[1].routes"}},
		{field: "stations[1].routes[3].line", want: []string{"stations[1]", "stations[1].routes"}},
		{field: "web_password", want: []string{"web_password"}},
		{field: "user", want: []string{"user"}},
		{field: "password", want: []string{"password"}},
		{field: "stations"},
		{field: "stations[x].label"},
		{field: "stations[1"},
		{field: "display.brightness"},
		{field: ""},
	}
	for _, test := range tests {
		if diff := cmp.Diff(test.want, errorMarkers(test.field)); diff != "" {
			t.Errorf("errorMarkers(%q) differs (-want +got):\n%s", test.field, diff)
		}
	}
}

func TestFieldLabel(t *testing.T) {
	tests := []struct {
		field string
		want  string
	}{
		{field: "api.refresh_seconds", want: "API → Abfrageabstand (Sekunden)"},
		{field: "stations[1].routes[0].line", want: "Haltestellen → 2 → Linien → 1 → Linie"},
		{field: "stations[0].serviceTypes[2]", want: "Haltestellen → 1 → Verkehrsmittel → 3"},
		{field: "display.brightness", want: "Anzeige → brightness"},
		{field: "stations[99999999999999999999]", want: "Haltestellen → 99999999999999999999"},
		{field: "unknown", want: "unknown"},
	}
	for _, test := range tests {
		if got := fieldLabel(test.field); got != test.want {
			t.Errorf("fieldLabel(%q) = %q, want %q", test.field, got, test.want)
		}
	}
}

func TestValueLabel(t *testing.T) {
	tests := []struct {
		value any
		want  string
	}{
		{value: nil, want: "Nicht gesetzt"},
		{value: true, want: "Ja"},
		{value: false, want: "Nein"},
		{value: 15, want: "15"},
		{value: 4.5, want: "4.5"},
		{value: float64(8), want: "8"},
		{value: "countdown", want: "Minuten bis Abfahrt"},
		{value: "departure_time", want: "Abfahrtszeit"},
		{value: "none", want: "Keine Einheit"},
		{value: "direction", want: "Richtung"},
		{value: "destination", want: "Zielstation"},
		{value: "S Othmarschen", want: "S Othmarschen"},
	}
	for _, test := range tests {
		if got := valueLabel(test.value); got != test.want {
			t.Errorf("valueLabel(%#v) = %q, want %q", test.value, got, test.want)
		}
	}
}

func TestBackupFailureWithoutPermission(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	f := newFixture(t, protected())
	if err := os.Chmod(f.dir, 0o500); err != nil {
		t.Fatalf("make the state directory read-only: %v", err)
	}
	t.Cleanup(func() { os.Chmod(f.dir, 0o700) })

	got := f.do(http.MethodPost, "/config/backup", basic(testPassword), url.Values{"csrf_token": {f.server.csrf}})

	if got.Code != http.StatusForbidden {
		t.Errorf("POST /config/backup status = %d, want %d", got.Code, http.StatusForbidden)
	}
	if notice := noticeOf(got.Body.String()); notice != msgNotAuthorized {
		t.Errorf("POST /config/backup notice = %q, want %q", notice, msgNotAuthorized)
	}
}

func TestMalformedForms(t *testing.T) {
	tests := []struct {
		name     string
		settings webauth.Settings
		password string
		target   string
		want     int
		prefix   string // of the notice
	}{
		{
			name:     "password form",
			settings: webauth.Settings{PasswordHash: initialPasswordHash, MustChange: true},
			password: webauth.InitialPassword, target: passwordChangePath, want: http.StatusBadRequest,
		},
		{name: "backup form", settings: protected(), password: testPassword, target: "/config/backup", want: http.StatusBadRequest},
		{name: "settings form", settings: protected(), password: testPassword, target: "/settings", want: http.StatusBadRequest, prefix: msgNotSaved},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t, test.settings)
			request := httptest.NewRequest(http.MethodPost, test.target, strings.NewReader("csrf_token=%zz"))
			request.RemoteAddr = "127.0.0.1:40000"
			request.Header.Set("Authorization", basic(test.password))
			got := httptest.NewRecorder()
			f.server.Handler().ServeHTTP(got, request)

			if got.Code != test.want {
				t.Errorf("POST %s status = %d, want %d", test.target, got.Code, test.want)
			}
			if notice, want := noticeOf(got.Body.String()), test.prefix+msgFormMalformed; notice != want {
				t.Errorf("POST %s notice = %q, want %q", test.target, notice, want)
			}
		})
	}
}

func TestChangePasswordReportsSaveFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	f := newFixture(t, webauth.Settings{PasswordHash: initialPasswordHash, MustChange: true})
	if err := os.Chmod(f.dir, 0o500); err != nil {
		t.Fatalf("make the state directory read-only: %v", err)
	}
	t.Cleanup(func() { os.Chmod(f.dir, 0o700) })
	const password = "ein-neues-webpasswort"

	got := f.do(http.MethodPost, passwordChangePath, basic(webauth.InitialPassword),
		url.Values{"csrf_token": {f.server.csrf}, "new_password": {password}, "confirmation": {password}})

	if got.Code != http.StatusBadRequest {
		t.Errorf("POST /change-password status = %d, want %d", got.Code, http.StatusBadRequest)
	}
	if notice := noticeOf(got.Body.String()); notice != "Speichern fehlgeschlagen." {
		t.Errorf("POST /change-password notice = %q, want %q", notice, "Speichern fehlgeschlagen.")
	}
	if !f.auth.MustChange() {
		t.Error("the obligation to change the password was lifted although nothing was saved")
	}
}

func TestChangePasswordTakesEffect(t *testing.T) {
	f := newFixture(t, webauth.Settings{PasswordHash: initialPasswordHash, MustChange: true, DeviceToken: testDeviceToken})
	const password = "ein-neues-webpasswort"

	got := f.do(http.MethodPost, passwordChangePath, basic(webauth.InitialPassword),
		url.Values{"csrf_token": {f.server.csrf}, "new_password": {password}, "confirmation": {password}})

	if got.Code != http.StatusSeeOther || got.Header().Get("Location") != "/" {
		t.Fatalf("POST /change-password = %d to %q, want %d to %q; notice %q",
			got.Code, got.Header().Get("Location"), http.StatusSeeOther, "/", noticeOf(got.Body.String()))
	}
	if got.Header().Get("Content-Security-Policy") == "" {
		t.Error("the redirect after the change lacks the security headers")
	}
	if after := f.do(http.MethodGet, "/settings", basic(webauth.InitialPassword), nil); after.Code != http.StatusUnauthorized {
		t.Errorf("GET /settings with the initial password = %d, want %d", after.Code, http.StatusUnauthorized)
	}
	if after := f.do(http.MethodGet, "/settings", basic(password), nil); after.Code != http.StatusOK {
		t.Errorf("GET /settings with the new password = %d, want %d", after.Code, http.StatusOK)
	}
	again := f.do(http.MethodPost, passwordChangePath, basic(password),
		url.Values{"csrf_token": {f.server.csrf}, "new_password": {password + "-2"}, "confirmation": {password + "-2"}})
	if again.Code != http.StatusNotFound {
		t.Errorf("second POST /change-password = %d, want %d", again.Code, http.StatusNotFound)
	}
	saved, err := webauth.LoadSettings(f.path("web.env"))
	if err != nil {
		t.Fatalf("webauth.LoadSettings() = %v", err)
	}
	if saved.MustChange || saved.DeviceToken != testDeviceToken || !webauth.VerifyPassword(password, saved.PasswordHash) {
		t.Errorf("web.env after the change = must change %t, token %q; want the new password, no obligation and the token kept", saved.MustChange, saved.DeviceToken)
	}
}

// serve runs the server of f on a loopback listener and returns its address.
// The server is shut down when the test ends.
func (f *fixture) serve(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- f.server.Serve(ctx, listener) }()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("Serve() = %v, want nil after cancellation", err)
		}
	})
	return listener.Addr().String()
}

func TestServeKeepsConnectionsAlive(t *testing.T) {
	f := newFixture(t, webauth.Settings{})
	address := f.serve(t)

	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatalf("net.Dial(%s) = %v", address, err)
	}
	defer conn.Close()
	reader := bufio.NewReader(conn)
	for i := range 2 {
		if _, err := io.WriteString(conn, "GET /config-backup HTTP/1.1\r\nHost: test\r\n\r\n"); err != nil {
			t.Fatalf("request %d: write = %v", i+1, err)
		}
		response, err := http.ReadResponse(reader, nil)
		if err != nil {
			t.Fatalf("request %d: http.ReadResponse() = %v", i+1, err)
		}
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if response.StatusCode != http.StatusOK || response.ProtoMajor != 1 || response.ProtoMinor != 1 {
			t.Errorf("request %d on one connection = %s %d, want HTTP/1.1 200", i+1, response.Proto, response.StatusCode)
		}
	}
}

func TestServeRejectsMalformedContentLength(t *testing.T) {
	f := newFixture(t, webauth.Settings{})
	address := f.serve(t)

	for _, length := range []string{"abc", "-1"} {
		conn, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatalf("net.Dial(%s) = %v", address, err)
		}
		if _, err := io.WriteString(conn, "POST /config/backup HTTP/1.1\r\nHost: test\r\nContent-Length: "+length+"\r\n\r\n"); err != nil {
			t.Fatalf("Content-Length %s: write = %v", length, err)
		}
		response, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatalf("Content-Length %s: http.ReadResponse() = %v", length, err)
		}
		response.Body.Close()
		conn.Close()
		if response.StatusCode != http.StatusBadRequest {
			t.Errorf("Content-Length %s: status = %d, want %d", length, response.StatusCode, http.StatusBadRequest)
		}
	}
}

func TestServeShutsDownGracefully(t *testing.T) {
	f := newFixture(t, webauth.Settings{})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- f.server.Serve(ctx, listener) }()

	response, err := http.Get("http://" + listener.Addr().String() + "/config-backup")
	if err != nil {
		t.Fatalf("GET before shutdown = %v", err)
	}
	response.Body.Close()
	cancel()

	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve() = %v, want nil after cancellation", err)
		}
	case <-time.After(shutdownGrace + 5*time.Second):
		t.Fatal("Serve() did not return after cancellation")
	}
	if _, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second); err == nil {
		t.Error("the listener still accepts connections after shutdown")
	}
}

func TestServeReturnsListenerErrors(t *testing.T) {
	f := newFixture(t, webauth.Settings{})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() = %v", err)
	}
	listener.Close()

	if err := f.server.Serve(context.Background(), listener); err == nil {
		t.Error("Serve() on a closed listener = nil, want an error")
	}
}

func TestLimitListenerCapsConnections(t *testing.T) {
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() = %v", err)
	}
	limited := newLimitListener(inner, 1)
	defer limited.Close()

	accepted := make(chan net.Conn)
	go func() {
		for {
			conn, err := limited.Accept()
			if err != nil {
				close(accepted)
				return
			}
			accepted <- conn
		}
	}()
	dial := func() net.Conn {
		conn, err := net.Dial("tcp", inner.Addr().String())
		if err != nil {
			t.Fatalf("net.Dial() = %v", err)
		}
		t.Cleanup(func() { conn.Close() })
		return conn
	}

	dial()
	first := <-accepted
	dial()
	select {
	case <-accepted:
		t.Fatal("a second connection was accepted while the first is open")
	case <-time.After(100 * time.Millisecond):
	}
	first.Close()
	first.Close() // closing twice must not free a second slot
	select {
	case second := <-accepted:
		second.Close()
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting connection was not accepted after the first closed")
	}

	// Closing the listener ends an Accept that waits for a slot.
	dial()
	third := <-accepted
	defer third.Close()
	limited.Close()
	select {
	case _, open := <-accepted:
		if open {
			t.Error("a connection was accepted after the listener closed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Accept did not return after the listener closed")
	}
}
