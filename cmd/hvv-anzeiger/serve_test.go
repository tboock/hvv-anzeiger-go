package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"flag"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

// newServeCommand returns a serve command for a new installation in a
// temporary directory, with its flags set to args. The service listens on a
// free port of the loopback interface unless args say otherwise.
func newServeCommand(t *testing.T, vars map[string]string, args ...string) (*serveCommand, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	example, err := os.ReadFile(filepath.Join("..", "..", "config.example.json"))
	if err != nil {
		t.Fatalf("read the example configuration: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), example, 0o600); err != nil {
		t.Fatalf("write the configuration: %v", err)
	}
	var stderr bytes.Buffer
	command := &serveCommand{env: env{
		stdout: io.Discard,
		stderr: &stderr,
		getenv: func(name string) string { return vars[name] },
		log:    slog.New(slog.NewTextHandler(&stderr, nil)),
	}}
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	command.SetFlags(flags)
	defaults := []string{
		"--port", "0",
		"--config", filepath.Join(dir, "config.json"),
		"--credentials", filepath.Join(dir, "credentials.env"),
		"--station_cache", filepath.Join(dir, "stations.json"),
		"--departure_cache", filepath.Join(dir, "departures.json"),
		"--web_env", filepath.Join(dir, "web.env"),
	}
	if err := flags.Parse(append(defaults, args...)); err != nil {
		t.Fatalf("flags.Parse(%v) = %v", args, err)
	}
	return command, &stderr
}

// keyPair writes a self-signed certificate for 127.0.0.1 with its key to a
// temporary directory and returns the two paths.
func keyPair(t *testing.T) (certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate a key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "hvv-anzeiger test"},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create a certificate: %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("encode the key: %v", err)
	}
	dir := t.TempDir()
	certFile = filepath.Join(dir, "tls.crt")
	keyFile = filepath.Join(dir, "tls.key")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatalf("write the certificate: %v", err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatalf("write the key: %v", err)
	}
	return certFile, keyFile
}

func TestServeAnswersUntilCancelled(t *testing.T) {
	command, _ := newServeCommand(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc, err := command.open(ctx)
	if err != nil {
		t.Fatalf("open() = %v", err)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- svc.run(ctx) }()

	base := "http://" + svc.listener.Addr().String()
	for _, test := range []struct {
		path string
		want int
	}{
		{path: "/_healthz", want: http.StatusNoContent},
		// Without a password hash the local web interface is open.
		{path: "/", want: http.StatusOK},
		{path: "/api/health", want: http.StatusInternalServerError},
	} {
		resp, err := http.Get(base + test.path)
		if err != nil {
			t.Fatalf("GET %s = %v", test.path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != test.want {
			t.Errorf("GET %s status = %d, want %d", test.path, resp.StatusCode, test.want)
		}
	}

	cancel()
	select {
	case err := <-stopped:
		if err != nil {
			t.Errorf("run() after cancellation = %v, want nil", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("run() did not return after cancellation")
	}
	if svc.advertiser != nil {
		t.Error("the service was announced on the network without --discovery")
	}
}

func TestServeSpeaksTLSWithTheConfiguredCertificate(t *testing.T) {
	certFile, keyFile := keyPair(t)
	command, _ := newServeCommand(t, nil, "--tls_certfile", certFile, "--tls_keyfile", keyFile)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc, err := command.open(ctx)
	if err != nil {
		t.Fatalf("open() = %v", err)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- svc.run(ctx) }()

	pinned, err := leafCertificate(certFile)
	if err != nil {
		t.Fatalf("leafCertificate(%q) = %v", certFile, err)
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: pinnedTo(pinned)}}
	resp, err := client.Get("https://" + svc.listener.Addr().String() + "/_healthz")
	if err != nil {
		t.Fatalf("GET /_healthz over TLS = %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("GET /_healthz status = %d, want %d", resp.StatusCode, http.StatusNoContent)
	}
	if resp.TLS == nil || resp.TLS.Version < tls.VersionTLS12 {
		t.Errorf("connection state = %+v, want TLS 1.2 or newer", resp.TLS)
	}
	if got := resp.TLS.NegotiatedProtocol; got != "" && got != "http/1.1" {
		t.Errorf("negotiated protocol = %q, want HTTP/1.1", got)
	}

	cancel()
	if err := <-stopped; err != nil {
		t.Errorf("run() after cancellation = %v, want nil", err)
	}
}

func TestServeRefusesUnsafeStart(t *testing.T) {
	certFile, keyFile := keyPair(t)
	initial, err := webauth.HashPassword(webauth.InitialPassword)
	if err != nil {
		t.Fatalf("HashPassword() = %v", err)
	}

	tests := []struct {
		name string
		vars map[string]string
		args []string
		want string // part of the message
	}{
		{
			name: "certificate without key",
			args: []string{"--tls_certfile", certFile},
			want: "TLS-Zertifikat und TLS-Schlüssel müssen gemeinsam gesetzt sein",
		},
		{
			name: "key without certificate",
			args: []string{"--tls_keyfile", keyFile},
			want: "TLS-Zertifikat und TLS-Schlüssel müssen gemeinsam gesetzt sein",
		},
		{
			name: "port is not a number",
			args: []string{"--port", "http"},
			want: `--port "http" ist kein gültiger Port`,
		},
		{
			name: "network without password",
			args: []string{"--host", "0.0.0.0", "--tls_certfile", certFile, "--tls_keyfile", keyFile},
			want: "HVV_WEB_PASSWORD_HASH",
		},
		{
			name: "network with the initial password and no obligation to change it",
			vars: map[string]string{"HVV_WEB_PASSWORD_HASH": initial},
			args: []string{"--host", "0.0.0.0", "--tls_certfile", certFile, "--tls_keyfile", keyFile},
			want: "individuelles Webpasswort",
		},
		{
			name: "network without TLS",
			vars: map[string]string{"HVV_WEB_PASSWORD_HASH": initial, "HVV_WEB_PASSWORD_MUST_CHANGE": "1"},
			args: []string{"--host", "0.0.0.0"},
			want: "muss TLS mit Zertifikat und Schlüssel aktiviert sein",
		},
		{
			name: "plain HTTP together with a certificate",
			args: []string{"--plain_http", "--tls_certfile", certFile, "--tls_keyfile", keyFile},
			want: "--plain_http und ein TLS-Zertifikat schließen sich aus",
		},
		{
			name: "plain HTTP requested through the environment together with a certificate",
			vars: map[string]string{"HVV_WEB_PLAIN_HTTP": "1"},
			args: []string{"--tls_certfile", certFile, "--tls_keyfile", keyFile},
			want: "--plain_http und ein TLS-Zertifikat schließen sich aus",
		},
		{
			name: "network behind a reverse proxy without password",
			args: []string{"--host", "0.0.0.0", "--plain_http"},
			want: "HVV_WEB_PASSWORD_HASH",
		},
		{
			name: "network behind a reverse proxy with the initial password and no obligation to change it",
			vars: map[string]string{"HVV_WEB_PASSWORD_HASH": initial},
			args: []string{"--host", "0.0.0.0", "--plain_http"},
			want: "individuelles Webpasswort",
		},
		{
			name: "announcement of a service behind a reverse proxy",
			vars: map[string]string{"HVV_WEB_PASSWORD_HASH": initial, "HVV_WEB_PASSWORD_MUST_CHANGE": "1"},
			args: []string{"--host", "0.0.0.0", "--plain_http", "--discovery"},
			want: "--discovery und --plain_http schließen sich aus",
		},
		{
			name: "announcement of a service that only this machine reaches",
			args: []string{"--discovery"},
			want: "--discovery kündigt einen Dienst im Netz an",
		},
		{
			name: "announcement requested through the environment",
			vars: map[string]string{"HVV_WEB_DISCOVERY": "1"},
			want: "--discovery kündigt einen Dienst im Netz an",
		},
		{
			name: "certificate file is missing",
			args: []string{"--tls_certfile", filepath.Join(t.TempDir(), "missing.crt"), "--tls_keyfile", keyFile},
			want: "TLS-Zertifikat",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			command, stderr := newServeCommand(t, test.vars, test.args...)
			flags := flag.NewFlagSet("serve", flag.ContinueOnError)

			got := command.Execute(context.Background(), flags)

			if got != 1 {
				t.Errorf("Execute() = %d, want 1", got)
			}
			if !strings.Contains(stderr.String(), "Dienst kann nicht starten") || !strings.Contains(stderr.String(), test.want) {
				t.Errorf("Execute() message = %q, want the reason %q", stderr.String(), test.want)
			}
		})
	}
}

func TestAccessSettingsCombineFileAndEnvironment(t *testing.T) {
	stored := webauth.Settings{PasswordHash: "stored-hash", DeviceToken: "stored-token"}

	tests := []struct {
		name string
		file *webauth.Settings // nil: no web.env
		vars map[string]string
		want webauth.Settings
	}{
		{
			name: "file only",
			file: &stored,
			want: stored,
		},
		{
			name: "environment only",
			vars: map[string]string{"HVV_WEB_PASSWORD_HASH": "env-hash", "HVV_WEB_PASSWORD_MUST_CHANGE": "1", "HVV_ESPHOME_API_TOKEN": "env-token"},
			want: webauth.Settings{PasswordHash: "env-hash", MustChange: true, DeviceToken: "env-token"},
		},
		{
			name: "hash from the environment wins, token from the file wins",
			file: &stored,
			vars: map[string]string{"HVV_WEB_PASSWORD_HASH": "env-hash", "HVV_ESPHOME_API_TOKEN": "env-token"},
			want: webauth.Settings{PasswordHash: "env-hash", DeviceToken: "stored-token"},
		},
		{
			name: "obligation from the environment is added",
			file: &stored,
			vars: map[string]string{"HVV_WEB_PASSWORD_MUST_CHANGE": "1"},
			want: webauth.Settings{PasswordHash: "stored-hash", MustChange: true, DeviceToken: "stored-token"},
		},
		{
			name: "other values do not oblige",
			file: &stored,
			vars: map[string]string{"HVV_WEB_PASSWORD_MUST_CHANGE": "0"},
			want: stored,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			command, _ := newServeCommand(t, test.vars)
			if test.file != nil {
				if err := test.file.Save(command.webEnv); err != nil {
					t.Fatalf("Save(%q) = %v", command.webEnv, err)
				}
			}

			got, err := command.accessSettings()

			if err != nil {
				t.Fatalf("accessSettings() = %v", err)
			}
			if got != test.want {
				t.Errorf("accessSettings() = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestLoopbackHost(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{host: "127.0.0.1", want: true},
		{host: "localhost", want: true},
		{host: "::1", want: true},
		{host: "0.0.0.0", want: false},
		{host: "", want: false},
		{host: "192.168.0.2", want: false},
		{host: "hvv.example.net", want: false},
	}
	for _, test := range tests {
		if got := loopbackHost(test.host); got != test.want {
			t.Errorf("loopbackHost(%q) = %t, want %t", test.host, got, test.want)
		}
	}
}
