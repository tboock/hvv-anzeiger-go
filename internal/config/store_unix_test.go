//go:build unix

package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/fstest"
)

func TestLockRefusesLockFileThatIsNotRegular(t *testing.T) {
	store := newTestStore(t, exampleFile(t))
	if err := os.MkdirAll(store.BackupDir(), 0o700); err != nil {
		t.Fatalf("create backup directory: %v", err)
	}
	// A named pipe can be opened for reading and writing without blocking.
	if err := syscall.Mkfifo(filepath.Join(store.BackupDir(), ".lock"), 0o600); err != nil {
		t.Fatalf("create named pipe: %v", err)
	}

	_, err := store.Backup()

	if got := messageOf(err); got != "Sperrdatei muss eine reguläre Datei sein" {
		t.Errorf("Backup() message = %q, want %q", got, "Sperrdatei muss eine reguläre Datei sein")
	}
}

func TestLockIsReleasedWhenHolderCloses(t *testing.T) {
	store := newTestStore(t, exampleFile(t))
	holder, err := store.lock()
	if err != nil {
		t.Fatalf("lock() = %v", err)
	}
	if err := tryLock(holder.file); err != nil {
		t.Errorf("tryLock() on the holder's own file = %v, want nil", err)
	}
	second, err := openLockFile(filepath.Join(store.BackupDir(), ".lock"))
	if err != nil {
		t.Fatalf("openLockFile() = %v", err)
	}
	defer second.Close()
	if err := tryLock(second); err == nil {
		t.Errorf("tryLock() through a second open file = nil, want the lock refused")
	}

	holder.unlock()

	if err := tryLock(second); err != nil {
		t.Errorf("tryLock() after unlock = %v, want nil", err)
	}
}

func TestOwnerOfFallsBackToCurrentUser(t *testing.T) {
	// A file system in memory reports no owner.
	info, err := fs.Stat(fstest.MapFS{"config.json": &fstest.MapFile{}}, "config.json")
	if err != nil {
		t.Fatalf("stat file in memory: %v", err)
	}
	want := owner{uid: os.Getuid(), gid: os.Getgid()}
	if got := ownerOf(info); got != want {
		t.Errorf("ownerOf(file without owner) = %+v, want %+v", got, want)
	}
}
