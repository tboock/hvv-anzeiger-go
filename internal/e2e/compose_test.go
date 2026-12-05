//go:build smoke

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	// serviceUID is the user the image runs as and that owns the data files.
	serviceUID = 10001
	// project names the Compose project, so that a leftover of an aborted
	// run is replaced instead of joined.
	project = "hvv-smoke"

	// healthTimeout covers the 30 s interval of the health check in
	// compose.yaml plus its start period.
	healthTimeout = 90 * time.Second
)

// image returns the image under test: $HVV_SMOKE_IMAGE, or the name the
// build instructions use.
func image() string {
	if name := os.Getenv("HVV_SMOKE_IMAGE"); name != "" {
		return name
	}
	return "hvv-backend"
}

// helperImage returns an image with chown, find and stat:
// $HVV_SMOKE_HELPER_IMAGE, or a small public one. The image under test has
// none of these tools, because it holds nothing but the service.
func helperImage() string {
	if name := os.Getenv("HVV_SMOKE_HELPER_IMAGE"); name != "" {
		return name
	}
	return "busybox:1.37"
}

// docker runs the docker command line and returns its standard output.
func docker(ctx context.Context, args ...string) (string, error) {
	return run(ctx, nil, "docker", args...)
}

// processUID returns the effective user ID of the process pid as the kernel
// of this machine reports it.
func processUID(pid string) (int, error) {
	status, err := os.ReadFile(filepath.Join("/proc", pid, "status"))
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(status), "\n") {
		fields := strings.Fields(line)
		// "Uid:" is followed by the real, effective, saved and file
		// system user ID.
		if len(fields) >= 3 && fields[0] == "Uid:" {
			return strconv.Atoi(fields[2])
		}
	}
	return 0, fmt.Errorf("/proc/%s/status has no Uid line", pid)
}

// TestComposeInstallation installs the service the way the container guide
// describes, with the published Compose files and an image built beforehand,
// and checks what a user and an attacker on the network would see.
//
// TestProcessInstallation walks through the same steps without Docker.
func TestComposeInstallation(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the test reads the service process and the owners of the data files, which this machine sees only if the containers run on its own kernel")
	}
	ctx := t.Context()
	if _, err := docker(ctx, "version", "--format", "{{.Server.Version}}"); err != nil {
		t.Fatalf("Docker is required for the smoke test: %v", err)
	}
	if _, err := docker(ctx, "image", "inspect", "--format", "{{.Id}}", image()); err != nil {
		t.Fatalf("image %q is missing; build it first with \"docker build -t %s .\": %v", image(), image(), err)
	}
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("locate the repository: %v", err)
	}
	lan, err := hostAddress()
	if err != nil {
		t.Fatalf("find an address other clients would use: %v", err)
	}

	tests := []struct {
		name string
		// files are the Compose files of this way to run the service,
		// relative to the repository.
		files []string
		// ownCertificate reports whether the service terminates TLS itself
		// and is reachable from the network. Otherwise it speaks plain
		// HTTP on a port that is published on this machine only.
		ownCertificate bool
	}{
		{name: "port published on this machine", files: []string{"compose.yaml"}},
		{name: "host network with own certificate", files: []string{"compose.yaml", "compose.host.yaml"}, ownCertificate: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()

			// The data directory of a new installation.
			data := filepath.Join(t.TempDir(), "data")
			if err := prepareData(root, data); err != nil {
				t.Fatalf("prepare the data directory: %v", err)
			}
			wantFiles := dataFiles
			var certPEM []byte
			if test.ownCertificate {
				certificate, err := writeCertificate(data, net.IPv4(127, 0, 0, 1), lan)
				if err != nil {
					t.Fatalf("add a certificate to the data directory: %v", err)
				}
				certPEM = certificate
				wantFiles = slices.Concat(dataFiles, certificateFiles)
			}

			// Hand the directory to the user of the service, as the guide
			// does with chown, and take it back at the end so that the
			// test can remove it.
			owner := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
			mount := data + ":/data"
			chown := func(ctx context.Context, owner string) error {
				_, err := docker(ctx, "run", "--rm", "--user", "0:0", "-v", mount, helperImage(), "chown", "-R", owner, "/data")
				return err
			}
			t.Cleanup(func() {
				// t.Context is cancelled by now.
				if err := chown(context.Background(), owner); err != nil {
					t.Errorf("return the data directory to the test user: %v", err)
				}
			})
			if err := chown(ctx, fmt.Sprintf("%d:%d", serviceUID, serviceUID)); err != nil {
				t.Fatalf("give the data directory to the service user: %v", err)
			}

			// The published Compose files with the image under test and
			// the temporary data directory, on a free port. JSON is valid
			// YAML.
			port, err := freePort()
			if err != nil {
				t.Fatalf("find a free port: %v", err)
			}
			t.Setenv("HVV_PORT", strconv.Itoa(port))
			override, err := json.Marshal(map[string]any{
				"services": map[string]any{
					"hvv": map[string]any{
						"image":   image(),
						"volumes": []string{mount},
					},
				},
			})
			if err != nil {
				t.Fatalf("encode the Compose override: %v", err)
			}
			overridePath := filepath.Join(t.TempDir(), "compose.override.json")
			if err := os.WriteFile(overridePath, override, 0o600); err != nil {
				t.Fatalf("write the Compose override: %v", err)
			}
			base := []string{"compose", "-p", project}
			for _, file := range test.files {
				base = append(base, "-f", filepath.Join(root, file))
			}
			base = append(base, "-f", overridePath)
			compose := func(ctx context.Context, args ...string) (string, error) {
				return docker(ctx, append(slices.Clone(base), args...)...)
			}
			t.Cleanup(func() {
				if _, err := compose(context.Background(), "down", "--timeout", "10"); err != nil {
					t.Errorf("stop the service: %v", err)
				}
			})
			t.Cleanup(func() {
				if !t.Failed() {
					return
				}
				logs, err := compose(context.Background(), "logs", "--no-color", "--tail", "200")
				t.Logf("service log (error: %v):\n%s", err, logs)
			})

			// "init" creates web.env with the initial password and a
			// device token, as the user of the service.
			initOutput, err := compose(ctx, "run", "--rm", "--no-deps", "hvv", "init", "--show_device_token")
			if err != nil {
				t.Fatalf("init: %v", err)
			}
			token, err := deviceTokenIn(initOutput)
			if err != nil {
				t.Fatalf("init: %v", err)
			}

			c, err := newCaller(certPEM)
			if err != nil {
				t.Fatalf("prepare the HTTP client: %v", err)
			}
			scheme := "http"
			if test.ownCertificate {
				scheme = "https"
			}
			svc := installation{
				caller: c,
				base:   scheme + "://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
				bearer: "Bearer " + token,
			}
			// up starts or recreates the service and waits until it answers.
			up := func(args ...string) error {
				if _, err := compose(ctx, append([]string{"up", "-d", "--no-build"}, args...)...); err != nil {
					return err
				}
				return svc.waitUntilUp(ctx)
			}
			if err := up(); err != nil {
				t.Fatalf("start the service: %v", err)
			}

			if err := svc.changeInitialPassword(ctx); err != nil {
				t.Fatalf("first login: %v", err)
			}
			if err := svc.checkAccess(ctx); err != nil {
				t.Errorf("after the password change: %v", err)
			}

			// What the network sees. With its own certificate the service
			// answers there, but the health probe does not. Without one
			// the port must not be reachable from the network at all, and
			// a client of the published port is not the container itself.
			remote := scheme + "://" + net.JoinHostPort(lan.String(), strconv.Itoa(port))
			if test.ownCertificate {
				got, err := c.do(ctx, remote+"/_healthz", "", nil)
				if err != nil {
					t.Fatalf("GET /_healthz through %v: %v", lan, err)
				}
				if got.Status != 401 {
					t.Errorf("GET /_healthz through %v: status %d, want 401; the probe is exposed to the network", lan, got.Status)
				}
			} else {
				if got, err := c.do(ctx, remote+"/", "", nil); err == nil {
					t.Errorf("GET / through %v: status %d, want no connection; plain HTTP is exposed to the network", lan, got.Status)
				}
				got, err := c.do(ctx, svc.base+"/_healthz", "", nil)
				if err != nil {
					t.Fatalf("GET /_healthz through the published port: %v", err)
				}
				if got.Status != 401 {
					t.Errorf("GET /_healthz through the published port: status %d, want 401; the probe is exposed outside the container", got.Status)
				}
			}
			if _, err := compose(ctx, "exec", "-T", "hvv", "/hvv-anzeiger", "healthcheck"); err != nil {
				t.Errorf("healthcheck inside the container: %v", err)
			}

			// The container is confined as compose.yaml promises.
			id, err := compose(ctx, "ps", "-q", "hvv")
			if err != nil || strings.TrimSpace(id) == "" {
				t.Fatalf("find the container: %q, %v", id, err)
			}
			id = strings.TrimSpace(id)
			inspected, err := docker(ctx, "inspect", "--format", "{{.HostConfig.ReadonlyRootfs}} {{.State.Pid}}", id)
			if err != nil {
				t.Fatalf("inspect the container: %v", err)
			}
			facts := strings.Fields(inspected)
			if len(facts) != 2 {
				t.Fatalf("docker inspect printed %q, want the read-only flag and the process ID", inspected)
			}
			if facts[0] != "true" {
				t.Errorf("root file system read-only = %s, want true", facts[0])
			}
			if uid, err := processUID(facts[1]); err != nil {
				t.Errorf("read the user of the service process: %v", err)
			} else if uid != serviceUID {
				t.Errorf("service process runs as UID %d, want %d", uid, serviceUID)
			}

			// "init" created web.env and the service rewrote it when the
			// password changed. Every file is private and owned by the
			// service user. The test user cannot look into the directory
			// any more, so a helper does.
			listing, err := docker(ctx, "run", "--rm", "--user", "0:0", "-v", mount, helperImage(),
				"find", "/data", "-exec", "stat", "-c", "%u %a %F %n", "{}", ";")
			if err != nil {
				t.Fatalf("list the data directory: %v", err)
			}
			wantOwner := strconv.Itoa(serviceUID)
			seen := make(map[string]bool)
			for _, line := range strings.Split(strings.TrimSpace(listing), "\n") {
				// For example "10001 600 regular file /data/web.env".
				fields := strings.Fields(line)
				if len(fields) < 4 {
					t.Errorf("unexpected line in the directory listing: %q", line)
					continue
				}
				name := fields[len(fields)-1]
				kind := strings.Join(fields[2:len(fields)-1], " ")
				seen[name] = true
				wantMode := "600"
				if kind == "directory" {
					wantMode = "700"
				}
				if fields[0] != wantOwner || fields[1] != wantMode {
					t.Errorf("%s (%s): owner %s mode %s, want owner %s mode %s", name, kind, fields[0], fields[1], wantOwner, wantMode)
				}
			}
			for _, name := range wantFiles {
				if path := "/data/" + name; !seen[path] {
					t.Errorf("%s is missing from the directory listing:\n%s", path, listing)
				}
			}

			// Docker's own health check agrees.
			err = waitFor(ctx, healthTimeout, func(ctx context.Context) error {
				status, err := docker(ctx, "inspect", "--format", "{{.State.Health.Status}}", id)
				if err != nil {
					return err
				}
				if status = strings.TrimSpace(status); status != "healthy" {
					return fmt.Errorf("health status is %q", status)
				}
				return nil
			})
			if err != nil {
				t.Errorf("container health: %v", err)
			}

			// Recreating the container is the documented update. The
			// password, the device token and the configuration must
			// survive it.
			if err := up("--force-recreate"); err != nil {
				t.Fatalf("recreate the service: %v", err)
			}
			if err := svc.checkAccess(ctx); err != nil {
				t.Errorf("after recreating the container: %v", err)
			}
			if _, err := compose(ctx, "exec", "-T", "hvv", "/hvv-anzeiger", "healthcheck"); err != nil {
				t.Errorf("healthcheck inside the recreated container: %v", err)
			}
		})
	}
}
