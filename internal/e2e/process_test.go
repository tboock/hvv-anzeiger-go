//go:build smoke

package e2e

import (
	"bytes"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"
)

// stopTimeout is how long the service may take to stop after a signal. The
// service itself waits a few seconds for requests in flight.
const stopTimeout = 20 * time.Second

// TestProcessInstallation walks through the first login of a new installation
// with the program as an ordinary process on the loopback interface. It
// checks the same steps as TestComposeInstallation without Docker, so the
// steps themselves are verified wherever Go runs.
func TestProcessInstallation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test stops the service with an interrupt signal")
	}
	ctx := t.Context()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("locate the repository: %v", err)
	}
	program := filepath.Join(t.TempDir(), "hvv-anzeiger")
	if _, err := run(ctx, nil, "go", "build", "-C", root, "-o", program, "./cmd/hvv-anzeiger"); err != nil {
		t.Fatalf("build the program: %v", err)
	}

	data := filepath.Join(t.TempDir(), "data")
	if err := prepareData(root, data); err != nil {
		t.Fatalf("prepare the data directory: %v", err)
	}
	certPEM, err := writeCertificate(data, net.IPv4(127, 0, 0, 1))
	if err != nil {
		t.Fatalf("add a certificate to the data directory: %v", err)
	}
	port, err := freePort()
	if err != nil {
		t.Fatalf("find a free port: %v", err)
	}
	// The environment of the image, pointed at the temporary directory.
	// Nothing else is passed on, so settings of the developer's shell do
	// not leak into the test.
	env := []string{
		"HVV_CONFIG=" + filepath.Join(data, "config.json"),
		"HVV_GEOFOX_RATE_LIMIT_FILE=" + filepath.Join(data, "geofox-rate-limit.json"),
		"HVV_CREDENTIALS_FILE=" + filepath.Join(data, "credentials.env"),
		"HVV_STATION_CACHE=" + filepath.Join(data, "stations.json"),
		"HVV_DEPARTURE_CACHE=" + filepath.Join(data, "departures.json"),
		"HVV_WEB_ENV_FILE=" + filepath.Join(data, "web.env"),
		"HVV_WEB_HOST=127.0.0.1",
		"HVV_WEB_PORT=" + strconv.Itoa(port),
		"HVV_WEB_TLS_CERTFILE=" + filepath.Join(data, "tls.crt"),
		"HVV_WEB_TLS_KEYFILE=" + filepath.Join(data, "tls.key"),
	}

	initOutput, err := run(ctx, env, program, "init", "--show_device_token")
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	token, err := deviceTokenIn(initOutput)
	if err != nil {
		t.Fatalf("init: %v", err)
	}

	// The service runs until the test interrupts it.
	var log bytes.Buffer
	serve := exec.Command(program, "serve")
	serve.Env = env
	serve.Stdout = &log
	serve.Stderr = &log
	if err := serve.Start(); err != nil {
		t.Fatalf("start the service: %v", err)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- serve.Wait() }()
	running := true
	t.Cleanup(func() {
		if running {
			serve.Process.Kill()
			<-stopped
		}
		if t.Failed() {
			t.Logf("service log:\n%s", log.String())
		}
	})

	c, err := newCaller(certPEM)
	if err != nil {
		t.Fatalf("prepare the HTTPS client: %v", err)
	}
	svc := installation{
		caller: c,
		base:   "https://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
		bearer: "Bearer " + token,
	}
	if err := svc.waitUntilUp(ctx); err != nil {
		t.Fatalf("start the service: %v", err)
	}
	if err := svc.changeInitialPassword(ctx); err != nil {
		t.Fatalf("first login: %v", err)
	}
	if err := svc.checkAccess(ctx); err != nil {
		t.Errorf("after the password change: %v", err)
	}
	if _, err := run(ctx, env, program, "healthcheck"); err != nil {
		t.Errorf("healthcheck: %v", err)
	}

	// The service rewrote web.env for the new password; every file of the
	// installation is still private.
	for _, name := range slices.Concat(dataFiles, certificateFiles) {
		info, err := os.Stat(filepath.Join(data, name))
		if err != nil {
			t.Errorf("os.Stat(%s) = %v", name, err)
			continue
		}
		if got, want := info.Mode().Perm(), fs.FileMode(0o600); got != want {
			t.Errorf("%s has mode %v, want %v", name, got, want)
		}
	}

	// An interrupt ends the service in order, as "docker stop" expects.
	if err := serve.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("interrupt the service: %v", err)
	}
	select {
	case err := <-stopped:
		running = false
		if err != nil {
			t.Errorf("the service ended with %v after an interrupt, want exit status 0", err)
		}
	case <-time.After(stopTimeout):
		t.Errorf("the service still runs %v after an interrupt", stopTimeout)
	}

	// A restart keeps the new password, the device token and the
	// configuration.
	restarted := exec.Command(program, "serve")
	restarted.Env = env
	restarted.Stdout = &log
	restarted.Stderr = &log
	if err := restarted.Start(); err != nil {
		t.Fatalf("restart the service: %v", err)
	}
	t.Cleanup(func() {
		restarted.Process.Kill()
		restarted.Wait()
	})
	if err := svc.waitUntilUp(ctx); err != nil {
		t.Fatalf("restart the service: %v", err)
	}
	if err := svc.checkAccess(ctx); err != nil {
		t.Errorf("after the restart: %v", err)
	}
}
