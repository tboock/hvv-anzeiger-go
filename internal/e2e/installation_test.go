//go:build smoke

package e2e

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // The night window below must not depend on the host's zone database.

	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

const (
	// newPassword replaces the initial password in the tests. It is a
	// disposable fixture.
	newPassword = "container-smoke-password"

	commandTimeout = 2 * time.Minute
	startTimeout   = 30 * time.Second
)

// dataFiles are the files of an installation after "init", relative to its
// data directory.
var dataFiles = []string{"config.json", "credentials.env", "web.env"}

// certificateFiles are the further files of an installation whose service
// terminates TLS itself.
var certificateFiles = []string{"tls.crt", "tls.key"}

// run executes a command and returns its standard output. The error of a
// failed command includes everything it printed. A nil env passes the
// environment of the test on.
func run(ctx context.Context, env []string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("%s %s: %v\n%s%s", name, strings.Join(args, " "), err, stdout.String(), stderr.String())
	}
	return stdout.String(), nil
}

// repositoryRoot returns the directory that holds go.mod.
func repositoryRoot() (string, error) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return "", err
	}
	return root, nil
}

// prepareData creates the data directory of a new installation as the
// container guide describes it, before "init": the configuration and the
// Geofox credentials.
func prepareData(root, dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	config, err := nightConfig(root)
	if err != nil {
		return fmt.Errorf("prepare the configuration: %v", err)
	}
	for name, content := range map[string][]byte{
		"config.json":     config,
		"credentials.env": []byte("GEOFOX_USER=test\nGEOFOX_PASSWORD=test\n"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// writeCertificate adds a TLS certificate for the given addresses and its key
// to the data directory dir, for a service that terminates TLS itself. It
// returns the certificate as PEM.
func writeCertificate(dir string, addresses ...net.IP) (certPEM []byte, err error) {
	certPEM, keyPEM, err := certificate(addresses...)
	if err != nil {
		return nil, fmt.Errorf("generate the TLS certificate: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tls.crt"), certPEM, 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "tls.key"), keyPEM, 0o600); err != nil {
		return nil, err
	}
	return certPEM, nil
}

// certificate returns a self-signed certificate for the given addresses and
// its key, both as PEM.
func certificate(addresses ...net.IP) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: "hvv-anzeiger smoke test"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           addresses,
		DNSNames:              []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, nil
}

// nightConfig returns the example configuration with a night window that
// contains the present moment. While the window is active the service must
// answer the smart home feed without asking Geofox, so the tests need neither
// credentials nor network access, and the state "night" proves that the
// service read this very file.
func nightConfig(root string) ([]byte, error) {
	example, err := os.ReadFile(filepath.Join(root, "config.example.json"))
	if err != nil {
		return nil, err
	}
	var config map[string]any
	if err := json.Unmarshal(example, &config); err != nil {
		return nil, fmt.Errorf("config.example.json: %v", err)
	}
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		return nil, err
	}
	now := time.Now().In(zone)
	config["night_shutdown"] = map[string]any{
		"enabled": true,
		"start":   now.Add(-time.Hour).Format("15:04"),
		"end":     now.Add(time.Hour).Format("15:04"),
	}
	return json.Marshal(config)
}

// deviceTokenLine is how "init --show_device_token" prints the token.
var deviceTokenLine = regexp.MustCompile(`(?m)^CYD-Schlüssel: (\S+)$`)

// deviceTokenIn returns the device token from the output of
// "init --show_device_token".
func deviceTokenIn(output string) (string, error) {
	match := deviceTokenLine.FindStringSubmatch(output)
	if match == nil {
		return "", fmt.Errorf("no device token in the output:\n%s", output)
	}
	return match[1], nil
}

// hostAddress returns an IPv4 address of this machine other than loopback.
func hostAddress() (net.IP, error) {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	for _, address := range addresses {
		network, ok := address.(*net.IPNet)
		if !ok {
			continue
		}
		if ip := network.IP.To4(); ip != nil && ip.IsGlobalUnicast() {
			return ip, nil
		}
	}
	return nil, errors.New("this machine has no IPv4 address besides loopback")
}

// freePort returns a TCP port that nothing listens on right now.
func freePort() (int, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

// waitFor calls probe until it reports success or the time is up. The
// returned error names the last reason for waiting.
func waitFor(ctx context.Context, limit time.Duration, probe func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		err := probe(ctx)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("gave up after %v: %w", limit, err)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// An answer is what the service sent for one request.
type answer struct {
	Status   int
	Location string
	Body     string
}

// A caller sends requests to the service.
type caller struct {
	client *http.Client
}

// newCaller returns a caller that does not follow redirects. For HTTPS it
// trusts exactly the certificate in certPEM; a nil certPEM is for a service
// that speaks plain HTTP.
func newCaller(certPEM []byte) (*caller, error) {
	pool := x509.NewCertPool()
	if certPEM != nil && !pool.AppendCertsFromPEM(certPEM) {
		return nil, errors.New("the generated certificate is not valid PEM")
	}
	return &caller{client: &http.Client{
		Timeout: 10 * time.Second,
		// A new Transport, unlike the default one, takes no proxy from the
		// environment: the requests must reach this machine directly.
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
			// The service is restarted during the tests; do not reuse
			// connections to its predecessor.
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}, nil
}

// do sends one request. authorization is the value of the Authorization
// header, or empty. A non-nil form is sent as a POST.
func (c *caller) do(ctx context.Context, target, authorization string, form url.Values) (answer, error) {
	method, body := http.MethodGet, io.Reader(nil)
	if form != nil {
		method, body = http.MethodPost, strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return answer{}, err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return answer{}, err
	}
	defer resp.Body.Close()
	content, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return answer{}, err
	}
	return answer{Status: resp.StatusCode, Location: resp.Header.Get("Location"), Body: string(content)}, nil
}

// basic returns the Authorization header value of the web user.
func basic(password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(webauth.Username+":"+password))
}

// An installation is a running service as its clients on this machine see it.
type installation struct {
	caller *caller
	// base is the address of the service through the loopback interface,
	// such as "http://127.0.0.1:8080".
	base string
	// bearer is the Authorization header value of a display.
	bearer string
}

// waitUntilUp returns once the service accepts connections.
func (i installation) waitUntilUp(ctx context.Context) error {
	return waitFor(ctx, startTimeout, func(ctx context.Context) error {
		_, err := i.caller.do(ctx, i.base+"/", "", nil)
		return err
	})
}

// csrfField is the hidden form field that protects the password form.
var csrfField = regexp.MustCompile(`name="csrf_token" value="([^"]+)"`)

// changeInitialPassword walks through the first login of a new installation:
// nobody gets in without credentials, the initial password only leads to the
// password form, and the form accepts newPassword.
func (i installation) changeInitialPassword(ctx context.Context) error {
	got, err := i.caller.do(ctx, i.base+"/", "", nil)
	if err != nil {
		return err
	}
	if got.Status != http.StatusUnauthorized {
		return fmt.Errorf("GET / without credentials: status %d, want 401", got.Status)
	}

	initial := basic(webauth.InitialPassword)
	got, err = i.caller.do(ctx, i.base+"/", initial, nil)
	if err != nil {
		return err
	}
	if got.Status != http.StatusSeeOther || got.Location != "/change-password" {
		return fmt.Errorf("GET / with the initial password: status %d to %q, want 303 to /change-password", got.Status, got.Location)
	}
	got, err = i.caller.do(ctx, i.base+"/change-password", initial, nil)
	if err != nil {
		return err
	}
	field := csrfField.FindStringSubmatch(got.Body)
	if got.Status != http.StatusOK || field == nil {
		return fmt.Errorf("GET /change-password: status %d, form token found: %t; want 200 with a token", got.Status, field != nil)
	}
	got, err = i.caller.do(ctx, i.base+"/change-password", initial, url.Values{
		"csrf_token":   {field[1]},
		"new_password": {newPassword},
		"confirmation": {newPassword},
	})
	if err != nil {
		return err
	}
	if got.Status != http.StatusSeeOther || got.Location != "/" {
		return fmt.Errorf("POST /change-password: status %d to %q, want 303 to /\n%s", got.Status, got.Location, got.Body)
	}
	return nil
}

// feed is the part of the smart home and device feeds that the tests read.
type feed struct {
	SchemaVersion int    `json:"schema_version"`
	State         string `json:"state"`
}

// nightFeed returns nil if path answers 200 with a feed of schema 1 in the
// night state of the prepared configuration.
func (i installation) nightFeed(ctx context.Context, path, authorization string) error {
	got, err := i.caller.do(ctx, i.base+path, authorization, nil)
	if err != nil {
		return err
	}
	if got.Status != http.StatusOK {
		return fmt.Errorf("GET %s: status %d, want 200", path, got.Status)
	}
	var f feed
	if err := json.Unmarshal([]byte(got.Body), &f); err != nil {
		return fmt.Errorf("GET %s: body is not JSON: %v\n%s", path, err, got.Body)
	}
	if f.SchemaVersion != 1 || f.State != "night" {
		return fmt.Errorf("GET %s = %+v, want schema 1 in state night; the service did not use the prepared config.json", path, f)
	}
	return nil
}

// checkAccess returns every way in which the service, after the password
// change, deviates from this: the new password opens the web interface and
// shows the prepared configuration, the initial password is void, and the
// device feed opens for the device token and for nothing else.
func (i installation) checkAccess(ctx context.Context) error {
	var problems []error
	if err := i.nightFeed(ctx, "/api/smart-home", basic(newPassword)); err != nil {
		problems = append(problems, fmt.Errorf("with the new password: %w", err))
	}
	refused := []struct {
		path          string
		authorization string
		who           string
	}{
		{path: "/api/smart-home", authorization: basic(webauth.InitialPassword), who: "the initial password"},
		{path: "/api/esphome", authorization: "", who: "no credentials"},
		{path: "/api/esphome", authorization: basic(newPassword), who: "the web password"},
		{path: "/api/esphome", authorization: "Bearer not-the-device-token", who: "a wrong device token"},
	}
	for _, r := range refused {
		got, err := i.caller.do(ctx, i.base+r.path, r.authorization, nil)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if got.Status != http.StatusUnauthorized {
			problems = append(problems, fmt.Errorf("GET %s with %s: status %d, want 401", r.path, r.who, got.Status))
		}
	}
	if err := i.nightFeed(ctx, "/api/esphome", i.bearer); err != nil {
		problems = append(problems, fmt.Errorf("with the device token: %w", err))
	}
	return errors.Join(problems...)
}
