package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	_ "time/tzdata" // The tests must not depend on the zone database of the host.

	"golang.org/x/net/html"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

// The scenario tests send scripted requests to a server in a defined state
// and compare everything it answers with the expectations of this project
// under testdata/golden. testdata/README.md describes the files.

// update makes TestScenarios write the expectations instead of comparing.
var update = flag.Bool("update", false, "rewrite testdata/golden from what the server answers now")

const (
	scenarioDir = "testdata/scenarios"
	goldenDir   = "testdata/golden"

	// scenarioCSRF is the token of the forms of every scenario server. A
	// form sends it as {{csrf}}.
	scenarioCSRF = "csrf-token-of-the-scenario-server-000000001"
	// foreignCSRF is a token of the same shape that no scenario server
	// issued. A form sends it as {{foreign csrf}}.
	foreignCSRF = "csrf-token-of-another-session-0000000000002"
)

// A scenarioFile is one file under testdata/scenarios.
type scenarioFile struct {
	Group     string     `json:"group"`
	Scenarios []scenario `json:"scenarios"`
}

// A scenario is a server in a defined state and what is done to it.
type scenario struct {
	ID          string         `json:"id"`
	Description string         `json:"description"`
	Setup       scenarioSetup  `json:"setup"`
	Steps       []scenarioStep `json:"steps"`
}

// A scenarioSetup is the state a scenario starts from.
type scenarioSetup struct {
	// Clock is the time of the first step, in RFC 3339.
	Clock string `json:"clock"`
	// Config names the file below testdata that becomes config.json. Empty
	// means there is no configuration file.
	Config string `json:"config"`
	// WebPassword and PasswordHash are the web password and its hash.
	// Both are empty if the web interface is open.
	WebPassword  string `json:"web_password"`
	PasswordHash string `json:"password_hash"`
	MustChange   bool   `json:"must_change_password"`
	// DeviceToken is empty if the device feed is closed.
	DeviceToken string `json:"device_token"`
	// GeofoxCredentials is nil if there is no credentials.env.
	GeofoxCredentials *struct {
		User     string `json:"user"`
		Password string `json:"password"`
	} `json:"geofox_credentials"`
}

// A scenarioStep is one thing that happens. Exactly one of Request,
// AdvanceClock, WriteFile and Repeat is set, or Geofox alone.
type scenarioStep struct {
	// Note says what the step is about. It is copied to the expectations.
	Note string `json:"note"`
	// Request is sent to the server.
	Request *scenarioRequest `json:"request"`
	// Geofox scripts the answers of Geofox from now on, see runner.script.
	// Next to a request it applies before the request is sent.
	Geofox []geofoxAnswer `json:"geofox"`
	// AdvanceClock lets the given number of seconds pass.
	AdvanceClock int `json:"advance_clock"`
	// WriteFile changes a file behind the back of the server.
	WriteFile *struct {
		Name    string `json:"name"`
		Content string `json:"content"`
	} `json:"write_file"`
	// Repeat sends the previous request again, that many times.
	Repeat int `json:"repeat"`
}

// A geofoxAnswer is how Geofox answers the calls of one endpoint.
type geofoxAnswer struct {
	// Unreachable cuts the connection to Geofox instead of scripting an
	// answer.
	Unreachable bool   `json:"unreachable"`
	Endpoint    string `json:"endpoint"`
	// Status is the HTTP status, 200 if it is zero.
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	// The body is one of Body, JSON and the content of File, a file below
	// testdata.
	Body string          `json:"body"`
	JSON json.RawMessage `json:"json"`
	File string          `json:"file"`
}

// A scenarioRequest describes one request to the server.
type scenarioRequest struct {
	Method string `json:"method"`
	// Path is the request target. It may contain placeholders.
	Path string `json:"path"`
	// Password, if not nil, sends HTTP Basic credentials with this password
	// and with User, which defaults to the user name of the web interface.
	User     string  `json:"user"`
	Password *string `json:"password"`
	// Bearer, if not empty, sends this device token.
	Bearer string `json:"bearer"`
	// Headers are further header lines, "Name: value".
	Headers []string `json:"headers"`
	// Remote is the address of the client, the local machine if empty.
	Remote string `json:"remote"`
	// Form is sent as the body of a form; otherwise Body is sent as it is,
	// or one byte per character if Latin1 is set.
	Form   formFields `json:"form"`
	Body   string     `json:"body"`
	Latin1 bool       `json:"latin1"`
	// ContentLength, if not nil, is announced instead of the true length
	// of the body.
	ContentLength *int64 `json:"content_length"`
}

// formFields are the fields of a form in the order they are sent.
type formFields []formField

type formField struct {
	Name  string
	Value formValue
}

// A formValue is the value of a form field: a text that may contain
// placeholders, or a JSON object that describes the text.
type formValue struct {
	// Text is the value if JSON is nil. If PadTo is set, spaces follow up
	// to that length in bytes.
	Text  string `json:"text"`
	PadTo int    `json:"pad_to"`
	// JSON is sent as a JSON text: compact, or indented by two spaces if
	// Indent is set.
	JSON   json.RawMessage `json:"json"`
	Indent bool            `json:"indent"`
}

func (v *formValue) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &v.Text); err == nil {
		return nil
	}
	type plain formValue // without this method
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode((*plain)(v))
}

func (f *formFields) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return fmt.Errorf("form is not a JSON object (%v)", err)
	}
	*f = formFields{}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return err
		}
		field := formField{Name: key.(string)}
		if err := decoder.Decode(&field.Value); err != nil {
			return fmt.Errorf("form field %s: %v", field.Name, err)
		}
		*f = append(*f, field)
	}
	return nil
}

// scenarioID is the form of a scenario ID, which also names a file.
var scenarioID = regexp.MustCompile(`^[a-z0-9]+(?:[._][a-z0-9]+)*$`)

// loadScenarios reads every file under testdata/scenarios, in the order of
// their names, and checks what the runner relies on.
func loadScenarios() ([]scenarioFile, error) {
	names, err := filepath.Glob(filepath.Join(scenarioDir, "*.json"))
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s holds no scenarios", scenarioDir)
	}
	var files []scenarioFile
	seen := make(map[string]bool)
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		var file scenarioFile
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&file); err != nil {
			return nil, fmt.Errorf("%s: %v", name, err)
		}
		if want := strings.TrimSuffix(filepath.Base(name), ".json"); file.Group != want {
			return nil, fmt.Errorf("%s: group = %q, want the name of the file, %q", name, file.Group, want)
		}
		for _, sc := range file.Scenarios {
			switch {
			case !scenarioID.MatchString(sc.ID) || !strings.HasPrefix(sc.ID, file.Group+"."):
				return nil, fmt.Errorf("%s: scenario ID %q does not start with %q or does not match %s", name, sc.ID, file.Group+".", scenarioID)
			case seen[sc.ID]:
				return nil, fmt.Errorf("%s: scenario %s exists twice", name, sc.ID)
			}
			seen[sc.ID] = true
			for i, step := range sc.Steps {
				if err := step.validate(); err != nil {
					return nil, fmt.Errorf("%s: %s step %d: %v", name, sc.ID, i+1, err)
				}
			}
		}
		files = append(files, file)
	}
	return files, nil
}

// unusedInputs returns the files under testdata/configs and testdata/geofox
// that no scenario refers to, relative to testdata.
func unusedInputs(files []scenarioFile) ([]string, error) {
	used := make(map[string]bool)
	for _, file := range files {
		for _, sc := range file.Scenarios {
			used[sc.Setup.Config] = true
			for _, step := range sc.Steps {
				for _, answer := range step.Geofox {
					used[answer.File] = true
				}
			}
		}
	}
	var unused []string
	for _, dir := range []string{"configs", "geofox"} {
		entries, err := os.ReadDir(filepath.Join("testdata", dir))
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if name := dir + "/" + entry.Name(); !used[name] {
				unused = append(unused, name)
			}
		}
	}
	return unused, nil
}

// validate reports whether the step says exactly one thing.
func (s scenarioStep) validate() error {
	kinds := 0
	for _, set := range []bool{s.Request != nil, s.AdvanceClock != 0, s.WriteFile != nil, s.Repeat != 0} {
		if set {
			kinds++
		}
	}
	switch {
	case kinds > 1:
		return errors.New("more than one of request, advance_clock, write_file and repeat")
	case kinds == 0 && len(s.Geofox) == 0:
		return errors.New("nothing to do")
	case len(s.Geofox) > 0 && kinds == 1 && s.Request == nil:
		return errors.New("geofox goes with a request or stands alone")
	case s.AdvanceClock < 0 || s.Repeat < 0:
		return errors.New("negative count")
	}
	return nil
}

// A runner plays a scenario against a server of this package.
type runner struct {
	*fixture
	setup scenarioSetup
	// password is the web password now, empty while the interface is open.
	password string
	// tokens are the tokens of the previews the server showed, oldest
	// first.
	tokens []string
	// secrets are texts that no answer may contain.
	secrets []string
	// scripts maps the scripts of the pages to the files they come from.
	scripts map[string]string
	// start holds the data files as they were before the first step, and
	// shown what the expectations last spelled out, with the exchange.
	start map[string]string
	shown map[string]shownFile
	// verified remembers which password belongs to a hash.
	verified map[string]string
	// calls is the number of Geofox calls before the current exchange.
	calls int
	// exchanges counts the requests sent so far.
	exchanges int
	// last is the most recent request step.
	last *scenarioRequest
}

type shownFile struct {
	content  string
	exchange int
}

// newRunner prepares the state a scenario starts from. It runs inside a
// synctest bubble and moves the clock to the time of the scenario. The Geofox
// stand-in srv runs outside of the bubble, because its goroutines wait for
// the network, which would keep the clock of the bubble from advancing; its
// certificate was issued at the time issued.
func newRunner(t *testing.T, sc scenario, srv *geofoxtest.Server, issued time.Time) *runner {
	t.Helper()
	start, err := time.Parse(time.RFC3339, sc.Setup.Clock)
	if err != nil {
		t.Fatalf("scenario clock %q: %v", sc.Setup.Clock, err)
	}
	time.Sleep(time.Until(start))

	transport, ok := srv.Client().Transport.(*http.Transport)
	if !ok {
		t.Fatalf("geofoxtest client uses a %T, want *http.Transport", srv.Client().Transport)
	}
	// An idle connection would keep a goroutine waiting for the network.
	transport.DisableKeepAlives = true
	// The clock of the bubble is not the clock the certificate was issued by.
	transport.TLSClientConfig = transport.TLSClientConfig.Clone()
	transport.TLSClientConfig.Time = func() time.Time { return issued }

	setup := sc.Setup
	if (setup.WebPassword == "") != (setup.PasswordHash == "") ||
		setup.PasswordHash != "" && !webauth.VerifyPassword(setup.WebPassword, setup.PasswordHash) {
		t.Fatalf("setup: password_hash is not the hash of web_password %q", setup.WebPassword)
	}
	r := &runner{
		fixture: newFixtureFor(t, webauth.Settings{
			PasswordHash: setup.PasswordHash,
			MustChange:   setup.MustChange,
			DeviceToken:  setup.DeviceToken,
		}, srv, transport),
		setup:    setup,
		password: setup.WebPassword,
		shown:    make(map[string]shownFile),
		verified: map[string]string{setup.PasswordHash: setup.WebPassword},
	}
	// Without a script Geofox knows no departures and no other endpoint.
	srv.Respond("departureList", geofoxtest.Response{Body: `{"returnCode":"OK"}`})
	for _, name := range []string{"config.json", "credentials.env"} {
		if err := os.Remove(r.path(name)); err != nil {
			t.Fatalf("remove the default %s: %v", name, err)
		}
	}
	if setup.Config != "" {
		data, err := os.ReadFile(filepath.Join("testdata", filepath.FromSlash(setup.Config)))
		if err != nil {
			t.Fatalf("read the scenario configuration: %v", err)
		}
		r.write(t, "config.json", data)
	}
	if c := setup.GeofoxCredentials; c != nil {
		r.write(t, "credentials.env", []byte("GEOFOX_USER="+c.User+"\nGEOFOX_PASSWORD="+c.Password+"\n"))
		r.secrets = append(r.secrets, c.Password)
	}
	if setup.WebPassword != webauth.InitialPassword {
		r.secrets = append(r.secrets, setup.WebPassword)
	}
	r.secrets = append(r.secrets, setup.PasswordHash, foreignCSRF)
	r.server.csrf = scenarioCSRF
	if r.scripts, err = pageScripts(); err != nil {
		t.Fatalf("pageScripts() = %v", err)
	}
	if r.start, err = r.dataFiles(); err != nil {
		t.Fatalf("read the data files: %v", err)
	}
	return r
}

// pageScripts returns the scripts that pages carry inline, by their text.
func pageScripts() (map[string]string, error) {
	scripts := make(map[string]string)
	for _, name := range []string{"assets/settings.js", "assets/display.js", "assets/config-backup.js"} {
		data, err := content.ReadFile(name)
		if err != nil {
			return nil, err
		}
		text := strings.ReplaceAll(string(data), "__MAX_CONFIG_BYTES__", strconv.Itoa(config.MaxBytes))
		scripts[text] = name
	}
	return scripts, nil
}

// An exchange is one request of a scenario and the answer of the server.
type exchange struct {
	number  int
	request *http.Request
	answer  *httptest.ResponseRecorder
	// probe reports that the request is the health probe of the local
	// machine, which needs no credentials.
	probe bool
	// authorized reports whether the request carries valid credentials,
	// and challenge is what the server has to ask for if it does not. Both
	// follow from the scenario alone, see runner.credentials.
	authorized bool
	challenge  string
	// calls are the Geofox calls the request caused.
	calls []geofoxtest.Request
	// lines describe the exchange in the expectations, and pages holds
	// the page files the lines refer to.
	lines []string
	pages map[string]string
}

// play performs one step and returns the exchanges it caused.
func (r *runner) play(step scenarioStep) ([]*exchange, error) {
	if err := r.script(step.Geofox); err != nil {
		return nil, err
	}
	switch {
	case step.AdvanceClock > 0:
		time.Sleep(time.Duration(step.AdvanceClock) * time.Second)
	case step.WriteFile != nil:
		return nil, os.WriteFile(r.path(filepath.FromSlash(step.WriteFile.Name)), []byte(step.WriteFile.Content), 0o600)
	case step.Request != nil:
		r.last = step.Request
		ex, err := r.send(step.Request)
		if err != nil {
			return nil, err
		}
		if err := r.describe(ex, step.Request, step.Note); err != nil {
			return nil, err
		}
		return []*exchange{ex}, nil
	case step.Repeat > 0:
		if r.last == nil {
			return nil, errors.New("repeat without a request before it")
		}
		var repeated []*exchange
		for range step.Repeat {
			ex, err := r.send(r.last)
			if err != nil {
				return nil, err
			}
			repeated = append(repeated, ex)
		}
		describeRepeats(repeated, r.last, step.Note)
		return repeated, nil
	}
	return nil, nil
}

// script makes the Geofox stand-in answer as the step says: every endpoint
// that is named gets its answers in order, of which the last one repeats,
// and keeps them until a later step names it again. The connection to Geofox
// is cut if one of the answers says so, and works again otherwise.
func (r *runner) script(answers []geofoxAnswer) error {
	if len(answers) == 0 {
		return nil
	}
	scripted := make(map[string][]geofoxtest.Response)
	offline := false
	for _, a := range answers {
		if a.Unreachable {
			offline = true
			continue
		}
		response := geofoxtest.Response{Status: a.Status, Body: a.Body, Header: http.Header{}}
		if a.JSON != nil {
			response.Body = string(a.JSON)
		}
		if a.File != "" {
			data, err := os.ReadFile(filepath.Join("testdata", filepath.FromSlash(a.File)))
			if err != nil {
				return err
			}
			response.Body = string(data)
		}
		for name, value := range a.Headers {
			response.Header.Set(name, value)
		}
		scripted[a.Endpoint] = append(scripted[a.Endpoint], response)
	}
	r.network.offline.Store(offline)
	for endpoint, responses := range scripted {
		r.geofox.Respond(endpoint, responses...)
	}
	return nil
}

// placeholder matches what expand replaces.
var placeholder = regexp.MustCompile(`\{\{([a-z]+(?: [a-z]+)*)(?: ([0-9]+))?\}\}`)

// expand replaces the placeholders of a path, a form value or a body:
//
//	{{csrf}}          the token of the forms of this server
//	{{foreign csrf}}  a token this server did not issue
//	{{revision}}      the revision of config.json as it is now
//	{{token}}         the token of the preview the server showed last
//	{{backup N}}      the name of the Nth private backup, oldest first
func (r *runner) expand(text string) (string, error) {
	var failure error
	expanded := placeholder.ReplaceAllStringFunc(text, func(match string) string {
		parts := placeholder.FindStringSubmatch(match)
		value, err := r.resolve(parts[1], parts[2])
		if err != nil && failure == nil {
			failure = fmt.Errorf("%s: %v", match, err)
		}
		return value
	})
	return expanded, failure
}

func (r *runner) resolve(name, number string) (string, error) {
	switch name {
	case "csrf":
		return scenarioCSRF, nil
	case "foreign csrf":
		return foreignCSRF, nil
	case "revision":
		return r.store.BaseRevision()
	case "token":
		if len(r.tokens) == 0 {
			return "", errors.New("the server showed no preview yet")
		}
		return r.tokens[len(r.tokens)-1], nil
	case "backup":
		names, err := r.store.Backups()
		if err != nil {
			return "", err
		}
		slices.Sort(names)
		n, err := strconv.Atoi(number)
		if err != nil || n < 1 || n > len(names) {
			return "", fmt.Errorf("there are %d backups", len(names))
		}
		return names[n-1], nil
	}
	return "", errors.New("unknown placeholder")
}

// text returns the text a form value stands for.
func (r *runner) text(v formValue) (string, error) {
	if v.JSON == nil {
		text, err := r.expand(v.Text)
		if pad := v.PadTo - len(text); pad > 0 {
			text += strings.Repeat(" ", pad)
		}
		return text, err
	}
	var buf bytes.Buffer
	var err error
	if v.Indent {
		err = json.Indent(&buf, v.JSON, "", "  ")
	} else {
		err = json.Compact(&buf, v.JSON)
	}
	return buf.String(), err
}

// build returns the request a step describes.
func (r *runner) build(rq *scenarioRequest) (*http.Request, error) {
	target, err := r.expand(rq.Path)
	if err != nil {
		return nil, err
	}
	var body []byte
	switch {
	case rq.Form != nil:
		var pairs []string
		for _, field := range rq.Form {
			value, err := r.text(field.Value)
			if err != nil {
				return nil, fmt.Errorf("form field %s: %v", field.Name, err)
			}
			pairs = append(pairs, url.QueryEscape(field.Name)+"="+url.QueryEscape(value))
		}
		body = []byte(strings.Join(pairs, "&"))
	case rq.Body != "":
		text, err := r.expand(rq.Body)
		if err != nil {
			return nil, err
		}
		body = []byte(text)
		if rq.Latin1 {
			body = body[:0]
			for _, char := range text {
				if char > 0xff {
					return nil, fmt.Errorf("body: %q is not a Latin-1 character", char)
				}
				body = append(body, byte(char))
			}
		}
	}

	request := httptest.NewRequest(rq.Method, target, bytes.NewReader(body))
	if rq.Form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if rq.Password != nil {
		user := rq.User
		if user == "" {
			user = webauth.Username
		}
		request.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(user+":"+*rq.Password)))
	}
	if rq.Bearer != "" {
		request.Header.Set("Authorization", "Bearer "+rq.Bearer)
	}
	for _, line := range rq.Headers {
		name, value, found := strings.Cut(line, ": ")
		if !found {
			return nil, fmt.Errorf("header %q is not of the form \"Name: value\"", line)
		}
		request.Header.Set(name, value)
	}
	if rq.ContentLength != nil {
		request.ContentLength = *rq.ContentLength
	}
	remote := "127.0.0.1"
	if rq.Remote != "" {
		remote = rq.Remote
	}
	request.RemoteAddr = net.JoinHostPort(remote, "40000")
	return request, nil
}

// send sends the request of a step and returns the exchange, not yet
// described.
func (r *runner) send(rq *scenarioRequest) (*exchange, error) {
	request, err := r.build(rq)
	if err != nil {
		return nil, err
	}
	r.exchanges++
	ex := &exchange{number: r.exchanges, request: request, answer: httptest.NewRecorder()}
	ex.probe = rq.Method == http.MethodGet && request.URL.Path == "/_healthz" && (rq.Remote == "" || net.ParseIP(rq.Remote).IsLoopback())
	ex.authorized, ex.challenge = r.credentials(request)

	r.server.Handler().ServeHTTP(ex.answer, request)

	calls := r.geofox.Requests()
	ex.calls, r.calls = calls[r.calls:], len(calls)
	if token := previewToken.FindSubmatch(ex.answer.Body.Bytes()); token != nil && !slices.Contains(r.tokens, string(token[1])) {
		r.tokens = append(r.tokens, string(token[1]))
	}
	// What a form sends as a password must not come back in any answer.
	// A password counts as the web password once its form was accepted.
	for _, field := range rq.Form {
		var password string
		switch {
		case request.URL.Path == "/change-password" && field.Name == "new_password",
			request.URL.Path == "/settings" && field.Name == "web_password":
			password = field.Value.Text
			if password != "" && ex.answer.Code == http.StatusSeeOther {
				r.password = password
			}
		case request.URL.Path == "/change-password" && field.Name == "confirmation",
			request.URL.Path == "/settings" && field.Name == "password":
			password = field.Value.Text
		}
		// A text of a few characters occurs in a page by chance.
		if len(password) >= 8 && password != webauth.InitialPassword && !slices.Contains(r.secrets, password) {
			r.secrets = append(r.secrets, password)
		}
	}
	return ex, nil
}

// previewToken matches the token of a preview page.
var previewToken = regexp.MustCompile(`name="token" value="([0-9a-f]{64})"`)

// credentials decides, from the scenario alone and without asking the
// server, whether a request carries valid credentials, and names the
// challenge the server has to answer with if it does not. The feed for ESP32
// boards takes the device token, everything else the web password.
func (r *runner) credentials(request *http.Request) (authorized bool, challenge string) {
	authorization := request.Header.Get("Authorization")
	if request.URL.Path == "/api/esphome" && (request.Method == http.MethodGet || request.Method == http.MethodHead) {
		return r.setup.DeviceToken != "" && authorization == "Bearer "+r.setup.DeviceToken, `Bearer realm="hvv-anzeiger-cyd"`
	}
	if r.password == "" {
		return true, ""
	}
	valid := "Basic " + base64.StdEncoding.EncodeToString([]byte("hvv-anzeiger:"+r.password))
	return authorization == valid, `Basic realm="hvv-anzeiger"`
}

// securityHeaders are the headers every answer carries, whatever it says.
var securityHeaders = map[string]string{
	"Cache-Control":          "no-store",
	"X-Content-Type-Options": "nosniff",
	"Referrer-Policy":        "no-referrer",
	"X-Frame-Options":        "DENY",
	"Content-Security-Policy": "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; " +
		"img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
}

// violations returns which of the rules that hold for every answer the
// exchange breaks. The rules are written down here and not recorded, so they
// also catch an expectation that was recorded from a faulty server.
func (r *runner) violations(ex *exchange) []string {
	var problems []string
	header := ex.answer.Header()
	body := ex.answer.Body.String()
	status := ex.answer.Code

	for name, want := range securityHeaders {
		if got := header.Values(name); len(got) != 1 || got[0] != want {
			problems = append(problems, fmt.Sprintf("header %s = %q, want exactly %q", name, got, want))
		}
	}
	// The service may run behind plain HTTP on the local machine, where a
	// browser must not learn to insist on HTTPS.
	if got := header.Get("Strict-Transport-Security"); got != "" {
		problems = append(problems, fmt.Sprintf("header Strict-Transport-Security = %q, want none", got))
	}

	switch {
	case ex.probe:
		if status != http.StatusNoContent || header.Get("WWW-Authenticate") != "" {
			problems = append(problems, fmt.Sprintf("health probe of the local machine: status = %d, want %d without a challenge", status, http.StatusNoContent))
		}
	case !ex.authorized:
		if status != http.StatusUnauthorized || header.Get("WWW-Authenticate") != ex.challenge {
			problems = append(problems, fmt.Sprintf("request without valid credentials: status = %d with WWW-Authenticate %q, want %d with %q",
				status, header.Get("WWW-Authenticate"), http.StatusUnauthorized, ex.challenge))
		}
		if body != "" {
			problems = append(problems, fmt.Sprintf("request without valid credentials got a body: %q", summarize(body)))
		}
	default:
		if status == http.StatusUnauthorized || header.Get("WWW-Authenticate") != "" {
			problems = append(problems, fmt.Sprintf("request with valid credentials: status = %d with WWW-Authenticate %q, want it answered", status, header.Get("WWW-Authenticate")))
		}
	}

	location := header.Get("Location")
	switch {
	case status == http.StatusSeeOther && !strings.HasPrefix(location, "/"):
		problems = append(problems, fmt.Sprintf("status %d with Location %q, want a path of this server", status, location))
	case status != http.StatusSeeOther && location != "":
		problems = append(problems, fmt.Sprintf("status %d with Location %q, want a Location for %d only", status, location, http.StatusSeeOther))
	}
	if status == http.StatusMethodNotAllowed && header.Get("Allow") == "" {
		problems = append(problems, fmt.Sprintf("status %d without an Allow header", status))
	}

	contentType := header.Get("Content-Type")
	switch {
	case body == "":
	case contentType == "text/html; charset=utf-8":
		doc, err := parseDocument(body)
		switch {
		case err != nil:
			problems = append(problems, fmt.Sprintf("the body is no page: %v", err))
		case !strings.HasPrefix(body, "<!doctype html><html lang=\"de\">"):
			problems = append(problems, fmt.Sprintf("the page starts with %q, want a German HTML document", body[:min(len(body), 40)]))
		case !strings.HasSuffix(doc.title, " · HVV-Anzeiger") || len(findAll(doc.main, func(n *html.Node) bool { return isElement(n, "h1") })) != 1:
			problems = append(problems, fmt.Sprintf("the page has the title %q, want one that names the product, and exactly one h1", doc.title))
		}
	case contentType == "application/json; charset=utf-8":
		if !json.Valid(ex.answer.Body.Bytes()) {
			problems = append(problems, fmt.Sprintf("the body is no JSON: %q", summarize(body)))
		}
	case contentType == "text/plain; charset=utf-8":
	default:
		problems = append(problems, fmt.Sprintf("body with Content-Type %q, want a page, JSON or plain text", contentType))
	}

	for _, secret := range r.secrets {
		if secret != "" && strings.Contains(body, secret) {
			problems = append(problems, fmt.Sprintf("the body contains the secret %q", secret))
		}
	}
	if strings.Contains(body, "pbkdf2-") {
		problems = append(problems, "the body contains a password hash")
	}
	// The settings page shows the device token to whoever has the web
	// password, so that it can be copied to a board. Nothing else does.
	if token := r.setup.DeviceToken; token != "" && strings.Contains(body, token) && ex.request.URL.Path != "/settings" {
		problems = append(problems, "the body contains the device token")
	}
	for _, dir := range r.directories() {
		if strings.Contains(body, dir) {
			problems = append(problems, fmt.Sprintf("the body contains the path of the data directory, %s", dir))
		}
	}
	return problems
}

// directories returns the names under which the data directory is known.
func (r *runner) directories() []string {
	dirs := []string{r.dir}
	if resolved, err := filepath.EvalSymlinks(r.dir); err == nil && resolved != r.dir {
		dirs = append(dirs, resolved)
	}
	return dirs
}

// describedHeaders are the headers the expectations spell out, next to the
// status. The security headers are the same everywhere, see violations.
var describedHeaders = []string{"Content-Type", "Location", "WWW-Authenticate", "Content-Disposition", "Retry-After", "Allow"}

// describe fills in the lines that the expectations hold for an exchange.
func (r *runner) describe(ex *exchange, rq *scenarioRequest, note string) error {
	ex.pages = make(map[string]string)
	ex.lines = []string{fmt.Sprintf("== %d. %s %s", ex.number, rq.Method, rq.Path)}
	if note != "" {
		ex.lines = append(ex.lines, "note: "+note)
	}
	ex.lines = append(ex.lines, fmt.Sprintf("status: %d", ex.answer.Code))
	for _, name := range describedHeaders {
		if value := ex.answer.Header().Get(name); value != "" {
			ex.lines = append(ex.lines, name+": "+value)
		}
	}
	for _, call := range ex.calls {
		ex.lines = append(ex.lines, fmt.Sprintf("geofox: %s as %q %s", call.Endpoint, call.Header.Get("geofox-auth-user"), call.Body))
	}

	body := ex.answer.Body.Bytes()
	contentType := ex.answer.Header().Get("Content-Type")
	switch {
	case len(body) == 0:
		ex.lines = append(ex.lines, "body: none")
	case strings.HasPrefix(contentType, "text/html"):
		lines, name, page, err := r.describePage(body)
		if err != nil {
			return fmt.Errorf("%s %s: %v", rq.Method, rq.Path, err)
		}
		ex.lines = append(ex.lines, pageReference+name)
		ex.lines = append(ex.lines, lines...)
		ex.pages[name] = page
	case strings.HasPrefix(contentType, "application/json"):
		lines, err := describeJSON(body)
		if err != nil {
			return fmt.Errorf("%s %s: %v", rq.Method, rq.Path, err)
		}
		ex.lines = append(ex.lines, lines...)
	default:
		ex.lines = append(ex.lines, "text: "+strconv.Quote(string(body)))
	}

	if rq.Method != http.MethodGet {
		lines, err := r.describeFiles(ex.number)
		if err != nil {
			return err
		}
		ex.lines = append(ex.lines, lines...)
	}
	for i, line := range ex.lines {
		ex.lines[i] = backupName.ReplaceAllString(line, "$1-SUFFIX$2")
	}
	return nil
}

// describeRepeats describes the repetitions of a request in one block: only
// their statuses count.
func describeRepeats(repeated []*exchange, rq *scenarioRequest, note string) {
	first, last := repeated[0], repeated[len(repeated)-1]
	lines := []string{fmt.Sprintf("== %d to %d. %s %s again", first.number, last.number, rq.Method, rq.Path)}
	if note != "" {
		lines = append(lines, "note: "+note)
	}
	var statuses []string
	for _, ex := range repeated {
		statuses = append(statuses, strconv.Itoa(ex.answer.Code))
	}
	if compact := slices.Compact(slices.Clone(statuses)); len(compact) == 1 {
		lines = append(lines, fmt.Sprintf("status: %s, %d times", compact[0], len(statuses)))
	} else {
		lines = append(lines, "statuses: "+strings.Join(statuses, " "))
	}
	first.lines = lines
}

// pageReference starts the line that names the page file of an exchange.
const pageReference = "page: pages/"

// describePage returns the lines that describe a page and the page file they
// refer to: the outline of the main element without what changes from one
// exchange to the next, so that many exchanges share a file.
func (r *runner) describePage(body []byte) (lines []string, name, page string, err error) {
	doc, err := parseDocument(string(body))
	if err != nil {
		return nil, "", "", err
	}
	lines = append(lines, "  title: "+strconv.Quote(doc.title))
	if doc.bodyClass != "" {
		lines = append(lines, "  body class: "+strconv.Quote(doc.bodyClass))
	}
	notices := findAll(doc.main, func(n *html.Node) bool { return hasClass(n, "notice") })
	for _, n := range notices {
		lines = append(lines, "  notice: "+strconv.Quote(textOf(n)))
	}
	remove(notices)
	markers := findAll(doc.main, func(n *html.Node) bool { return hasAttribute(n, "data-field-error") })
	for _, n := range markers {
		lines = append(lines, fmt.Sprintf("  marker %s: %s", attribute(n, "data-field-error"), strconv.Quote(textOf(n))))
	}
	remove(markers)
	r.normalize(doc.main)
	// The names of the private backups end in random characters.
	page = backupName.ReplaceAllString(strings.Join(outline(doc.main), "\n")+"\n", "$1-SUFFIX$2")
	return lines, pageName(doc.title, page), page, nil
}

// normalize rewrites the parts of a page that differ from run to run, or
// that every page of a kind shares: tokens, the revision of the
// configuration and scripts.
func (r *runner) normalize(main *html.Node) {
	revision, err := r.store.BaseRevision()
	if err != nil {
		revision = "" // no readable configuration, no revision to recognize
	}
	for _, n := range findAll(main, func(n *html.Node) bool { return n.Type == html.ElementNode }) {
		value := attribute(n, "value")
		switch {
		case isElement(n, "input") && attribute(n, "name") == "token":
			if i := slices.Index(r.tokens, value); i >= 0 {
				setAttribute(n, "value", fmt.Sprintf("TOKEN OF PREVIEW %d", i+1))
			}
		case isElement(n, "input") && attribute(n, "name") == "csrf_token" && value == scenarioCSRF:
			setAttribute(n, "value", "CSRF")
		case isElement(n, "input") && attribute(n, "name") == "config_revision" && value == revision && revision != "":
			setAttribute(n, "value", "REVISION OF CONFIG.JSON")
		case isElement(n, "script"):
			var source strings.Builder
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				source.WriteString(c.Data)
			}
			if name, ok := r.scripts[source.String()]; ok {
				setText(n, name)
			} else {
				sum := sha256.Sum256([]byte(source.String()))
				setText(n, fmt.Sprintf("unknown script of %d bytes, sha256 %x", source.Len(), sum[:6]))
			}
		}
	}
}

// pageName returns the name of the page file for a page: what the title says
// and a digest of the content, so that equal pages share a file.
func pageName(title, page string) string {
	title = strings.ToLower(strings.TrimSuffix(title, " · HVV-Anzeiger"))
	title = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss").Replace(title)
	slug := strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(title, "-"), "-")
	if slug == "" {
		slug = "page"
	}
	sum := sha256.Sum256([]byte(page))
	return fmt.Sprintf("%s-%x.txt", slug, sum[:6])
}

// describeJSON returns the lines that describe a JSON body: the document,
// indented, with its keys in the order they were sent. A board that the
// document carries as HTML follows as an outline.
func describeJSON(body []byte) ([]string, error) {
	var board string
	var members map[string]json.RawMessage
	if err := json.Unmarshal(body, &members); err == nil && members["board_html"] != nil {
		if err := json.Unmarshal(members["board_html"], &board); err != nil {
			return nil, fmt.Errorf("board_html: %v", err)
		}
		body = bytes.Replace(body, members["board_html"], []byte(`"see below"`), 1)
	}
	var indented bytes.Buffer
	if err := json.Indent(&indented, body, "  ", "  "); err != nil {
		return nil, fmt.Errorf("JSON body: %v", err)
	}
	lines := []string{"json:"}
	for line := range strings.Lines(indented.String()) {
		lines = append(lines, strings.TrimRight(line, "\n"))
	}
	lines[1] = "  " + lines[1]
	if members["board_html"] != nil {
		doc, err := parseDocument("<html><body><main>" + board + "</main></body></html>")
		if err != nil {
			return nil, fmt.Errorf("board_html: %v", err)
		}
		lines = append(lines, "board_html:")
		lines = append(lines, outline(doc.main)[1:]...)
	}
	return lines, nil
}

// dataFileNames are the files whose content the expectations track, in the
// order they are described. "backups" stands for the private backups.
var dataFileNames = []string{"config.json", "credentials.env", "web.env", "backups"}

// dataFiles returns the content of the data files as the expectations show
// it. A file that does not exist has no entry.
func (r *runner) dataFiles() (map[string]string, error) {
	files := make(map[string]string)
	for _, name := range []string{"config.json", "credentials.env", "web.env"} {
		data, err := os.ReadFile(r.path(name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files[name] = string(data)
	}
	if env, ok := files["web.env"]; ok {
		files["web.env"] = r.withoutSalt(env)
	}

	entries, err := os.ReadDir(r.store.BackupDir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var backups strings.Builder
	for _, entry := range entries {
		if entry.Name() == ".lock" {
			continue // serializes the writers, holds nothing
		}
		data, err := os.ReadFile(filepath.Join(r.store.BackupDir(), entry.Name()))
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&backups, "%s: %d bytes, revision %s\n", entry.Name(), len(data), config.Revision(data)[:16])
	}
	if backups.Len() > 0 {
		files["backups"] = backups.String()
	}
	return files, nil
}

// passwordHash matches the hash of the web password in web.env.
var passwordHash = regexp.MustCompile(`(pbkdf2-sha256\$[0-9]+\$)[^$"]+\$[^$"]+`)

// withoutSalt replaces the salt and the digest of the password hash in the
// content of web.env, which are random, with the password the hash verifies.
func (r *runner) withoutSalt(env string) string {
	return passwordHash.ReplaceAllStringFunc(env, func(hash string) string {
		password, known := r.verified[hash]
		if !known {
			// The password in use is the most likely one, and every
			// attempt costs the full key derivation.
			for _, candidate := range append([]string{r.password, webauth.InitialPassword}, r.secrets...) {
				if candidate != "" && webauth.VerifyPassword(candidate, hash) {
					password, known = candidate, true
					break
				}
			}
			if !known {
				return passwordHash.ReplaceAllString(hash, "${1}SALT$$verifies no password of the scenario")
			}
			r.verified[hash] = password
		}
		return passwordHash.ReplaceAllString(hash, "${1}SALT$$verifies ") + strconv.Quote(password)
	})
}

// describeFiles returns the lines that describe the data files after a
// request that may have changed them.
func (r *runner) describeFiles(number int) ([]string, error) {
	files, err := r.dataFiles()
	if err != nil {
		return nil, err
	}
	lines := []string{"files:"}
	for _, name := range dataFileNames {
		content, exists := files[name]
		start, existed := r.start[name]
		shown, described := r.shown[name]
		switch {
		case !exists:
			lines = append(lines, fmt.Sprintf("  %s: none", name))
		case existed && content == start:
			lines = append(lines, fmt.Sprintf("  %s: as at the start", name))
		case described && content == shown.content:
			lines = append(lines, fmt.Sprintf("  %s: as after exchange %d", name, shown.exchange))
		default:
			lines = append(lines, fmt.Sprintf("  %s:", name))
			for line := range strings.Lines(content) {
				lines = append(lines, "    "+strings.TrimRight(line, "\n"))
			}
			r.shown[name] = shownFile{content: content, exchange: number}
		}
	}
	return lines, nil
}

// TestScenarios plays every scenario under testdata/scenarios and compares
// what the server answers, and what it leaves in its files, with the
// expectations under testdata/golden. Run with -update, it writes the
// expectations instead.
func TestScenarios(t *testing.T) {
	files, err := loadScenarios()
	if err != nil {
		t.Fatalf("loadScenarios() = %v", err)
	}
	unused, err := unusedInputs(files)
	if err != nil {
		t.Fatalf("unusedInputs() = %v", err)
	}
	for _, name := range unused {
		t.Errorf("testdata/%s is used by no scenario", name)
	}
	golden := newGoldenFiles(goldenDir, *update)
	scenarios, played := 0, 0
	for _, file := range files {
		for _, sc := range file.Scenarios {
			scenarios++
			t.Run(sc.ID, func(t *testing.T) {
				played++
				srv := geofoxtest.NewServer(t)
				issued := time.Now()
				synctest.Test(t, func(t *testing.T) {
					r := newRunner(t, sc, srv, issued)
					text := []string{"# " + sc.ID, "# " + sc.Description}
					pages := make(map[string]string)
					for i, step := range sc.Steps {
						exchanges, err := r.play(step)
						if err != nil {
							t.Fatalf("step %d: %v", i+1, err)
						}
						for _, ex := range exchanges {
							for _, problem := range r.violations(ex) {
								t.Errorf("exchange %d, %s %s: %s", ex.number, ex.request.Method, ex.request.URL.Path, problem)
							}
							if ex.lines == nil {
								continue // a repetition, described with the first one
							}
							text = append(text, "")
							text = append(text, ex.lines...)
							for name, page := range ex.pages {
								pages[name] = page
							}
						}
					}
					name := filepath.Join(file.Group, sc.ID+".txt")
					if *update && t.Failed() {
						t.Fatalf("%s is not written while the scenario breaks a rule", filepath.Join(goldenDir, name))
					}
					diff, err := golden.compare(name, strings.Join(text, "\n")+"\n", pages)
					if err != nil {
						t.Fatalf("expectations in %s: %v", filepath.Join(goldenDir, name), err)
					}
					if diff != "" {
						t.Errorf("the scenario differs from %s; if the change is intended, run the test with -update (-want +got):\n%s",
							filepath.Join(goldenDir, name), diff)
					}
				})
			})
		}
	}
	if played != scenarios || *update && t.Failed() {
		return // a part of the scenarios says nothing about the rest of the files
	}
	leftover, err := golden.leftover()
	if err != nil {
		t.Fatalf("list %s: %v", goldenDir, err)
	}
	if *update {
		if err := golden.remove(leftover); err != nil {
			t.Fatalf("remove files without a scenario: %v", err)
		}
		return
	}
	for _, name := range leftover {
		t.Errorf("%s belongs to no scenario; run the test with -update to remove it", filepath.Join(goldenDir, name))
	}
}
