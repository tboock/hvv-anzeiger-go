//go:build unix

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestStationsWriteWhileConfigurationIsLocked(t *testing.T) {
	dir := workIn(t, map[string]string{"config.json": configFile(15), "stations.json": oneStation})
	// Hold the lock of the store the way another process would while it
	// changes the configuration.
	path := filepath.Join(dir, "var", "config-backups", ".lock")
	writeFiles(t, dir, map[string]string{filepath.Join("var", "config-backups", ".lock"): "0"})
	lock, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("os.OpenFile(%q) = %v", path, err)
	}
	t.Cleanup(func() { lock.Close() })
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("syscall.Flock(%q) = %v", path, err)
	}

	got := invoke(nil, "config-stations", "--stations_file", "stations.json", "--write")

	want := result{Status: int(exitConflict), Stderr: "Fehler: Konfiguration wird gerade geändert; erneut versuchen\n"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("config-stations --write while locked (-want +got):\n%s", diff)
	}
	active, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("os.ReadFile(config.json) = %v", err)
	}
	if string(active) != configFile(15) {
		t.Errorf("refused write changed the active configuration:\n%s", active)
	}
}
