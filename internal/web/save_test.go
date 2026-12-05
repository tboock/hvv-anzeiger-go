package web

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

// snapshotState returns the content of every file below dir by its path. A
// rejected form must leave all of them as they were, including the private
// backups.
func snapshotState(dir string) (map[string]string, error) {
	files := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		// The departure cache, the request gate and lock files are state of
		// their own; they do not hold settings.
		if strings.HasPrefix(name, "departures.") || name == "geofox-rate-limit.json" || strings.HasSuffix(name, ".lock") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[name] = string(data)
		return nil
	})
	return files, err
}

// TestRejectedSettingsChangeNothing proves that a settings form is validated
// completely before the first file is written: for every way a form can be
// rejected, the configuration, the Geofox credentials, the web password and
// the private backups are byte for byte what they were.
//
// The forms and the answers of Geofox are those of the scenarios under
// testdata/scenarios. Every form additionally carries a valid new web
// password, which must not be saved either.
func TestRejectedSettingsChangeNothing(t *testing.T) {
	const newPassword = "ein-neues-webpasswort"
	tests := []struct {
		class    string // why the form is rejected
		scenario string // the scenario with such a form
		want     int    // status of the answer
	}{
		{class: "form without CSRF token", scenario: "settings.post.csrf_missing", want: http.StatusBadRequest},
		{class: "form that is too large", scenario: "settings.post.oversize", want: http.StatusRequestEntityTooLarge},
		{class: "configuration that is no JSON", scenario: "settings.post.config_json_invalid", want: http.StatusBadRequest},
		{class: "configuration with an unknown setting", scenario: "settings.post.unknown_field", want: http.StatusBadRequest},
		{class: "configuration with a value of the wrong type", scenario: "settings.post.api_type_string", want: http.StatusBadRequest},
		{class: "station without Geofox ID", scenario: "settings.post.station_without_id", want: http.StatusBadRequest},
		{class: "station Geofox no longer knows", scenario: "settings.post.station_not_found", want: http.StatusBadRequest},
		{class: "line that does not call at the station", scenario: "settings.post.line_not_at_station", want: http.StatusBadRequest},
		{class: "setting out of range", scenario: "settings.post.api_refresh_seconds", want: http.StatusBadRequest},
		{class: "duplicate station label", scenario: "settings.post.label_duplicate", want: http.StatusBadRequest},
		{class: "web password too short", scenario: "settings.post.web_password_short", want: http.StatusBadRequest},
		{class: "Geofox credentials incomplete", scenario: "settings.post.geofox_user_empty", want: http.StatusBadGateway},
		{class: "Geofox password with a line break", scenario: "settings.post.geofox_password_newline", want: http.StatusBadRequest},
		{class: "Geofox refuses the credentials", scenario: "settings.post.geofox_401", want: http.StatusBadGateway},
		{class: "Geofox asks for a pause", scenario: "settings.post.geofox_429", want: http.StatusTooManyRequests},
		{class: "Geofox unreachable", scenario: "settings.post.geofox_unreachable", want: http.StatusServiceUnavailable},
		{class: "configuration changed meanwhile", scenario: "settings.post.revision_conflict", want: http.StatusConflict},
	}
	files, err := loadScenarios()
	if err != nil {
		t.Fatalf("loadScenarios() = %v", err)
	}
	scenarios := make(map[string]scenario)
	for _, file := range files {
		for _, sc := range file.Scenarios {
			scenarios[sc.ID] = sc
		}
	}
	for _, test := range tests {
		t.Run(test.class, func(t *testing.T) {
			sc, ok := scenarios[test.scenario]
			if !ok {
				t.Fatalf("there is no scenario %s", test.scenario)
			}
			srv := geofoxtest.NewServer(t)
			issued := time.Now()
			synctest.Test(t, func(t *testing.T) {
				r := newRunner(t, sc, srv, issued)
				// Give the web password file a content that could change.
				settings := webauth.Settings{PasswordHash: sc.Setup.PasswordHash, DeviceToken: sc.Setup.DeviceToken}
				if err := settings.Save(r.path("web.env")); err != nil {
					t.Fatalf("write web.env: %v", err)
				}
				var post *scenarioStep
				for i, step := range sc.Steps {
					if step.Request != nil {
						post = &sc.Steps[i]
						break
					}
					if _, err := r.play(step); err != nil {
						t.Fatalf("step %d: %v", i+1, err)
					}
				}
				if post == nil || post.Request.Method != http.MethodPost || post.Request.Path != "/settings" {
					t.Fatalf("scenario %s does not start with a settings form", test.scenario)
				}
				if err := r.script(post.Geofox); err != nil {
					t.Fatalf("script Geofox: %v", err)
				}
				request := *post.Request
				request.Form = slices.Clone(request.Form)
				for i, field := range request.Form {
					if field.Name == fieldWebPassword && field.Value.Text == "" {
						request.Form[i].Value.Text = newPassword
					}
				}
				before, err := snapshotState(r.dir)
				if err != nil {
					t.Fatalf("snapshotState() = %v", err)
				}

				sent, err := r.send(&request)
				if err != nil {
					t.Fatalf("send the form: %v", err)
				}

				got := sent.answer
				if got.Code != test.want {
					t.Errorf("POST /settings status = %d, want %d; notice %q", got.Code, test.want, noticeOf(got.Body.String()))
				}
				after, err := snapshotState(r.dir)
				if err != nil {
					t.Fatalf("snapshotState() = %v", err)
				}
				if diff := cmp.Diff(before, after); diff != "" {
					t.Errorf("a rejected form changed files (-before +after):\n%s", diff)
				}
				if !r.auth.Basic(basic(testPassword)) || r.auth.Basic(basic(newPassword)) {
					t.Error("a rejected form changed the web password in memory")
				}
			})
		})
	}
}

// settingsForm returns a form that saves the stored configuration of f
// unchanged, as the settings page would submit it.
func settingsForm(t *testing.T, f *fixture) url.Values {
	t.Helper()
	cfg, revision, err := f.store.Current()
	if err != nil {
		t.Fatalf("Store.Current() = %v", err)
	}
	return url.Values{
		"csrf_token":      {f.server.csrf},
		"config_revision": {revision},
		"config_json":     {compactJSON(cfg)},
		"user":            {"fake-geofox-user"},
		"password":        {""},
		fieldWebPassword:  {""},
	}
}

// acceptStations makes the Geofox stand-in confirm the stations of the test
// configuration and the lines that call there.
func acceptStations(t *testing.T, f *fixture) {
	t.Helper()
	answers := []struct {
		endpoint string
		files    []string
	}{
		{endpoint: "checkName", files: []string{"check-name-weistritzstrasse.json", "check-name-recknitzstrasse.json"}},
		{endpoint: "listLines", files: []string{"list-lines.json"}},
	}
	for _, answer := range answers {
		var responses []geofoxtest.Response
		for _, name := range answer.files {
			data, err := os.ReadFile(filepath.Join("testdata", "geofox", name))
			if err != nil {
				t.Fatalf("read the Geofox answer: %v", err)
			}
			responses = append(responses, geofoxtest.Response{Body: string(data)})
		}
		f.geofox.Respond(answer.endpoint, responses...)
	}
}

func TestSaveSettingsWritesAllThreeFiles(t *testing.T) {
	f := newFixture(t, protected())
	acceptStations(t, f)
	form := settingsForm(t, f)
	form.Set("user", "neue-anwendung")
	form.Set("password", "neues-geofox-passwort")
	form.Set(fieldWebPassword, "ein-neues-webpasswort")
	original, err := os.ReadFile(f.path("config.json"))
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}

	got := f.do(http.MethodPost, "/settings", basic(testPassword), form)

	if got.Code != http.StatusSeeOther || got.Header().Get("Location") != "/settings?saved=1" {
		t.Fatalf("POST /settings = %d to %q, want %d to /settings?saved=1; notice %q",
			got.Code, got.Header().Get("Location"), http.StatusSeeOther, noticeOf(got.Body.String()))
	}
	credentials, err := os.ReadFile(f.path("credentials.env"))
	if err != nil {
		t.Fatalf("read credentials.env: %v", err)
	}
	if want := "GEOFOX_USER=neue-anwendung\nGEOFOX_PASSWORD=neues-geofox-passwort\n"; string(credentials) != want {
		t.Errorf("credentials.env = %q, want %q", credentials, want)
	}
	access, err := webauth.LoadSettings(f.path("web.env"))
	if err != nil {
		t.Fatalf("webauth.LoadSettings() = %v", err)
	}
	if !webauth.VerifyPassword("ein-neues-webpasswort", access.PasswordHash) || access.DeviceToken != testDeviceToken {
		t.Error("web.env does not hold the new password together with the device token")
	}
	// The configuration file was written by hand; saving replaces it with
	// the form the store writes, although no setting changed.
	data, err := os.ReadFile(f.path("config.json"))
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	if bytes.Equal(data, original) {
		t.Error("config.json is unchanged after a save, want it rewritten")
	}
	saved, err := config.Parse(data)
	if err != nil {
		t.Fatalf("config.Parse(saved file) = %v, want a schema %d file", err, config.CurrentSchemaVersion)
	}
	canonical, err := config.Encode(saved)
	if err != nil {
		t.Fatalf("config.Encode(saved configuration) = %v", err)
	}
	if !bytes.Equal(data, canonical) {
		t.Errorf("config.json after a save is not in the form config.Encode writes:\n%s", cmp.Diff(string(canonical), string(data)))
	}
	if after := f.do(http.MethodGet, "/settings?saved=1", basic("ein-neues-webpasswort"), nil); after.Code != http.StatusOK {
		t.Errorf("GET /settings with the new password = %d, want %d", after.Code, http.StatusOK)
	}
}

func TestSaveSettingsReportsPartialSave(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	tests := []struct {
		name string
		// blocked is the file that cannot be written.
		blocked string
		change  func(url.Values)
		want    string
	}{
		{
			name:    "credentials",
			blocked: "credentials.env",
			change:  func(form url.Values) { form.Set("password", "neues-geofox-passwort") },
			want:    msgCredentialsNotSaved,
		},
		{
			name:    "web password",
			blocked: "web.env",
			change:  func(form url.Values) { form.Set(fieldWebPassword, "ein-neues-webpasswort") },
			want:    msgPasswordNotSaved,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t, protected())
			acceptStations(t, f)
			form := settingsForm(t, f)
			test.change(form)
			original, err := os.ReadFile(f.path("config.json"))
			if err != nil {
				t.Fatalf("read config.json: %v", err)
			}
			// A directory in place of the file makes replacing it fail,
			// while the configuration next to it can still be written.
			if err := os.RemoveAll(f.path(test.blocked)); err != nil {
				t.Fatalf("remove %s: %v", test.blocked, err)
			}
			if err := os.MkdirAll(filepath.Join(f.path(test.blocked), "occupied"), 0o700); err != nil {
				t.Fatalf("block %s: %v", test.blocked, err)
			}

			got := f.do(http.MethodPost, "/settings", basic(testPassword), form)

			if got.Code != http.StatusInternalServerError {
				t.Errorf("POST /settings status = %d, want %d", got.Code, http.StatusInternalServerError)
			}
			if notice := noticeOf(got.Body.String()); notice != test.want {
				t.Errorf("POST /settings notice = %q, want %q", notice, test.want)
			}
			data, err := os.ReadFile(f.path("config.json"))
			if err != nil {
				t.Fatalf("read config.json: %v", err)
			}
			// Saving replaces the hand-written file with the form the
			// store writes.
			if bytes.Equal(data, original) {
				t.Error("the notice says the configuration was saved, but the file is unchanged")
			}
		})
	}
}

func TestSaveSettingsWithUnreadableCredentials(t *testing.T) {
	f := newFixture(t, protected())
	form := settingsForm(t, f)
	f.write(t, "credentials.env", []byte("GEOFOX_USER=\xff\xfe\n"))
	before, err := snapshotState(f.dir)
	if err != nil {
		t.Fatalf("snapshotState() = %v", err)
	}

	got := f.do(http.MethodPost, "/settings", basic(testPassword), form)

	if got.Code != http.StatusInternalServerError {
		t.Errorf("POST /settings status = %d, want %d", got.Code, http.StatusInternalServerError)
	}
	if notice, want := noticeOf(got.Body.String()), msgNotSaved+msgStorageFailed; notice != want {
		t.Errorf("POST /settings notice = %q, want %q", notice, want)
	}
	after, err := snapshotState(f.dir)
	if err != nil {
		t.Fatalf("snapshotState() = %v", err)
	}
	if diff := cmp.Diff(before, after); diff != "" {
		t.Errorf("a failed save changed files (-before +after):\n%s", diff)
	}
	if n := len(f.geofox.Requests()); n != 0 {
		t.Errorf("a save that cannot read the credentials caused %d Geofox requests, want none", n)
	}
}

func TestSettingsFailure(t *testing.T) {
	f := newFixture(t, protected())
	tests := []struct {
		name        string
		err         error
		wantStatus  int
		wantMessage string
		wantMarkers map[string]string
	}{
		{name: "form too large", err: errFormTooLarge, wantStatus: http.StatusRequestEntityTooLarge, wantMessage: msgNotSaved + msgFormTooLarge},
		{name: "CSRF", err: errCSRF, wantStatus: http.StatusBadRequest, wantMessage: msgNotSaved + msgCSRF},
		{name: "malformed form", err: errFormMalformed, wantStatus: http.StatusBadRequest, wantMessage: msgNotSaved + msgFormMalformed},
		{
			name:        "rejection",
			err:         &rejection{status: http.StatusBadRequest, message: msgCredentialsLineBreak},
			wantStatus:  http.StatusBadRequest,
			wantMessage: msgNotSaved + msgCredentialsLineBreak,
		},
		{
			name:        "partial save",
			err:         &partialSave{message: msgPasswordNotSaved, cause: os.ErrPermission},
			wantStatus:  http.StatusInternalServerError,
			wantMessage: msgPasswordNotSaved,
		},
		{
			name:        "web password policy",
			err:         webauth.CheckPolicy("kurz"),
			wantStatus:  http.StatusBadRequest,
			wantMessage: msgNotSaved + "Das Webpasswort muss mindestens 12 Zeichen enthalten",
			wantMarkers: map[string]string{fieldWebPassword: "Das Webpasswort muss mindestens 12 Zeichen enthalten"},
		},
		{
			name:        "setting of a route",
			err:         &config.ValidationError{Field: "stations[1].routes", Message: "Haltestelle 2: Mindestens eine Linie auswählen"},
			wantStatus:  http.StatusBadRequest,
			wantMessage: msgNotSaved + "Haltestelle 2: Mindestens eine Linie auswählen",
			wantMarkers: map[string]string{
				"stations[1]":        "Haltestelle 2: Mindestens eine Linie auswählen",
				"stations[1].routes": "Haltestelle 2: Mindestens eine Linie auswählen",
			},
		},
		{
			name:        "setting without a marker",
			err:         &config.ValidationError{Message: "Datei enthält unbekannte Felder oder Zugangsdaten"},
			wantStatus:  http.StatusBadRequest,
			wantMessage: msgNotSaved + "Datei enthält unbekannte Felder oder Zugangsdaten",
			wantMarkers: map[string]string{},
		},
		{
			name:        "anything else",
			err:         os.ErrPermission,
			wantStatus:  http.StatusInternalServerError,
			wantMessage: msgNotSaved + msgStorageFailed,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, markers := f.server.settingsFailure(test.err)
			if got.status != test.wantStatus || got.message != test.wantMessage {
				t.Errorf("settingsFailure(%v) = %d %q, want %d %q", test.err, got.status, got.message, test.wantStatus, test.wantMessage)
			}
			if diff := cmp.Diff(test.wantMarkers, markers); diff != "" {
				t.Errorf("settingsFailure(%v) markers differ (-want +got):\n%s", test.err, diff)
			}
		})
	}
}

func TestDecodeCandidate(t *testing.T) {
	const valid = `{"api":{"base_url":"https://gti.geofox.de/gti/public","refresh_seconds":5},"display":{},"stations":[{"name":"A","id":null,"routes":null}]}`
	tests := []struct {
		name     string
		document string
		// wantMessage is the German message of the rejection, "" if the
		// document is accepted.
		wantMessage string
	}{
		{name: "values are not validated yet", document: valid},
		{name: "empty object", document: `{}`},
		{name: "byte order mark", document: "\uFEFF" + valid},
		{name: "no JSON", document: `not json`, wantMessage: "Datei enthält kein gültiges UTF-8-JSON"},
		{name: "empty", document: ``, wantMessage: "Datei enthält kein gültiges UTF-8-JSON"},
		{name: "list", document: `[]`, wantMessage: "Konfiguration benötigt api, display und stations"},
		{name: "trailing data", document: valid + `{}`, wantMessage: "Datei enthält kein gültiges UTF-8-JSON"},
		{
			name:        "unknown setting",
			document:    `{"api":{"base_url":"https://gti.geofox.de/gti/public"},"display":{"brightness":2},"stations":[]}`,
			wantMessage: "Datei enthält unbekannte Felder oder Zugangsdaten",
		},
		{
			name:        "wrong type",
			document:    `{"api":{"base_url":"https://gti.geofox.de/gti/public","refresh_seconds":"15"},"display":{},"stations":[]}`,
			wantMessage: "Ungültiger Datentyp für refresh_seconds",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidate, err := decodeCandidate(test.document)
			if test.wantMessage == "" {
				if err != nil || candidate == nil {
					t.Errorf("decodeCandidate() = %v, %v; want a candidate", candidate, err)
				}
				return
			}
			got := ""
			var invalid *config.ValidationError
			var rejected *rejection
			switch {
			case errors.As(err, &invalid):
				got = invalid.Message
			case errors.As(err, &rejected):
				got = rejected.message
			default:
				got = fmt.Sprintf("<%T: %v>", err, err)
			}
			if got != test.wantMessage {
				t.Errorf("decodeCandidate() message = %q, want %q", got, test.wantMessage)
			}
		})
	}
}
