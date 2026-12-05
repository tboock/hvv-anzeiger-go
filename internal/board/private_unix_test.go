//go:build unix

package board

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestCacheRejectsFilesThatAreNotPrivate(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name string
		// expose changes the files of a cache that holds a valid snapshot.
		expose func(t *testing.T, c *cache)
	}{
		{
			name: "cache readable by the group",
			expose: func(t *testing.T, c *cache) {
				if err := os.Chmod(c.path, 0o640); err != nil {
					t.Fatalf("os.Chmod(cache) = %v", err)
				}
			},
		},
		{
			name: "key readable by everyone",
			expose: func(t *testing.T, c *cache) {
				if err := os.Chmod(c.keyPath, 0o644); err != nil {
					t.Fatalf("os.Chmod(key) = %v", err)
				}
			},
		},
		{
			name: "cache with a second name",
			expose: func(t *testing.T, c *cache) {
				if err := os.Link(c.path, c.path+".copy"); err != nil {
					t.Fatalf("os.Link(cache) = %v", err)
				}
			},
		},
		{
			name: "cache behind a symbolic link",
			expose: func(t *testing.T, c *cache) {
				moved := c.path + ".moved"
				if err := os.Rename(c.path, moved); err != nil {
					t.Fatalf("os.Rename(cache) = %v", err)
				}
				if err := os.Symlink(moved, c.path); err != nil {
					t.Fatalf("os.Symlink(cache) = %v", err)
				}
			},
		},
		{
			name: "key behind a symbolic link",
			expose: func(t *testing.T, c *cache) {
				moved := c.keyPath + ".moved"
				if err := os.Rename(c.keyPath, moved); err != nil {
					t.Fatalf("os.Rename(key) = %v", err)
				}
				if err := os.Symlink(moved, c.keyPath); err != nil {
					t.Fatalf("os.Symlink(key) = %v", err)
				}
			},
		},
		{
			name: "cache that is a directory",
			expose: func(t *testing.T, c *cache) {
				removeFile(t, c.path)
				if err := os.Mkdir(c.path, 0o700); err != nil {
					t.Fatalf("os.Mkdir(cache) = %v", err)
				}
			},
		},
		{
			name: "cache that is a FIFO",
			expose: func(t *testing.T, c *cache) {
				removeFile(t, c.path)
				if err := syscall.Mkfifo(c.path, 0o600); err != nil {
					t.Fatalf("syscall.Mkfifo(cache) = %v", err)
				}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c := newCache(filepath.Join(t.TempDir(), "departures.json"))
			if err := c.save(testSnapshot(now), testSource); err != nil {
				t.Fatalf("save() = %v", err)
			}
			test.expose(t, c)

			got, err := c.load(testSource, now)

			if !errors.Is(err, errNotPrivate) {
				t.Errorf("load() = %+v, %v; want an error wrapping errNotPrivate", got, err)
			}
		})
	}
}

func TestCacheSaveNeedsPrivateDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write everywhere")
	}
	now := time.Now()
	tests := []struct {
		name string
		// arrange returns the directory for the cache.
		arrange func(t *testing.T, base string) string
		wantErr error
	}{
		{
			name: "writable by the group",
			arrange: func(t *testing.T, base string) string {
				if err := os.Chmod(base, 0o770); err != nil {
					t.Fatalf("os.Chmod(%q) = %v", base, err)
				}
				return base
			},
			wantErr: errNotPrivate,
		},
		{
			name: "symbolic link to a directory",
			arrange: func(t *testing.T, base string) string {
				link := filepath.Join(base, "link")
				if err := os.Symlink(t.TempDir(), link); err != nil {
					t.Fatalf("os.Symlink = %v", err)
				}
				return link
			},
			wantErr: errNotPrivate,
		},
		{
			name: "below a file",
			arrange: func(t *testing.T, base string) string {
				writeFile(t, filepath.Join(base, "file"), "")
				return filepath.Join(base, "file", "sub")
			},
			wantErr: syscall.ENOTDIR,
		},
		{
			name: "read-only",
			arrange: func(t *testing.T, base string) string {
				if err := os.Chmod(base, 0o500); err != nil {
					t.Fatalf("os.Chmod(%q) = %v", base, err)
				}
				return base
			},
			wantErr: fs.ErrPermission,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := test.arrange(t, t.TempDir())
			c := newCache(filepath.Join(dir, "departures.json"))

			err := c.save(testSnapshot(now), testSource)

			if !errors.Is(err, test.wantErr) {
				t.Errorf("save() into a directory that is %s = %v, want an error wrapping %v", test.name, err, test.wantErr)
			}
		})
	}
}

func TestCacheSaveKeepsPreviousSnapshotWhenWriteFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write everywhere")
	}
	dir := t.TempDir()
	c := newCache(filepath.Join(dir, "departures.json"))
	first := time.Date(2026, 7, 27, 12, 0, 0, 0, time.UTC)
	if err := c.save(testSnapshot(first), testSource); err != nil {
		t.Fatalf("save() = %v", err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("os.Chmod(%q) = %v", dir, err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })

	if err := c.save(testSnapshot(first.Add(time.Minute)), testSource); err == nil {
		t.Fatalf("save() into a read-only directory = nil, want an error")
	}

	got, err := c.load(testSource, first.Add(time.Minute))
	if err != nil || !got.fetchedAt.Equal(first) {
		t.Errorf("load() after a failed save = fetched at %v, %v; want the snapshot of %v", got.fetchedAt, err, first)
	}
}

func TestCreatePrivateFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "departures.key")

	if err := createPrivateFile(path, []byte("secret")); err != nil {
		t.Fatalf("createPrivateFile() = %v", err)
	}
	if got := readFile(t, path); got != "secret" {
		t.Errorf("created file holds %q, want %q", got, "secret")
	}
	if err := createPrivateFile(path, []byte("other")); !errors.Is(err, fs.ErrExist) {
		t.Errorf("createPrivateFile(existing file) = %v, want an error wrapping fs.ErrExist", err)
	}
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "nowhere"), dangling); err != nil {
		t.Fatalf("os.Symlink = %v", err)
	}
	if err := createPrivateFile(dangling, []byte("other")); !errors.Is(err, fs.ErrExist) {
		t.Errorf("createPrivateFile(dangling link) = %v, want an error wrapping fs.ErrExist", err)
	}
}
