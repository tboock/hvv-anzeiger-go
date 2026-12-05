package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteCreatesPrivateFileAndParents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "state", "web.env")

	if err := Write(path, []byte("first\n")); err != nil {
		t.Fatalf("Write(%q) = %v, want nil", path, err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	if string(got) != "first\n" {
		t.Errorf("content = %q, want %q", got, "first\n")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%q) = %v", path, err)
	}
	if got, want := info.Mode().Perm(), fs.FileMode(0o600); got != want {
		t.Errorf("file mode = %v, want %v", got, want)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("os.Stat(parent) = %v", err)
	}
	if got, want := dirInfo.Mode().Perm(), fs.FileMode(0o700); got != want {
		t.Errorf("parent mode = %v, want %v", got, want)
	}
}

func TestWriteReplacesContentWithoutLeftovers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte("old content that is longer"), 0o644); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", path, err)
	}

	if err := Write(path, []byte("new")); err != nil {
		t.Fatalf("Write(%q) = %v, want nil", path, err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	if string(got) != "new" {
		t.Errorf("content = %q, want %q", got, "new")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%q) = %v", path, err)
	}
	if got, want := info.Mode().Perm(), fs.FileMode(0o600); got != want {
		t.Errorf("file mode after replace = %v, want %v", got, want)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("os.ReadDir(%q) = %v", dir, err)
	}
	if len(entries) != 1 {
		t.Errorf("directory holds %d entries, want only config.json", len(entries))
	}
}

func TestWriteReplacesSymlinkInsteadOfFollowingIt(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("untouched"), 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", target, err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("os.Symlink = %v", err)
	}

	if err := Write(link, []byte("replaced")); err != nil {
		t.Fatalf("Write(%q) = %v, want nil", link, err)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", target, err)
	}
	if string(got) != "untouched" {
		t.Errorf("symlink target = %q, want it untouched", got)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("os.Lstat(%q) = %v", link, err)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("link mode = %v, want a regular file", info.Mode())
	}
}

func TestWriteFailsCleanly(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", blocker, err)
	}
	occupied := filepath.Join(dir, "occupied")
	if err := os.MkdirAll(filepath.Join(occupied, "child"), 0o700); err != nil {
		t.Fatalf("os.MkdirAll = %v", err)
	}
	readOnly := filepath.Join(dir, "readonly")
	if err := os.Mkdir(readOnly, 0o500); err != nil {
		t.Fatalf("os.Mkdir(%q) = %v", readOnly, err)
	}

	tests := []struct {
		name string
		path string
		dir  string
	}{
		{name: "parent is a file", path: filepath.Join(blocker, "file"), dir: dir},
		{name: "target is a non-empty directory", path: occupied, dir: dir},
		{name: "directory is not writable", path: filepath.Join(readOnly, "file"), dir: readOnly},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if os.Geteuid() == 0 && test.dir == readOnly {
				t.Skip("root ignores directory permissions")
			}
			if err := Write(test.path, []byte("data")); err == nil {
				t.Fatalf("Write(%q) = nil, want an error", test.path)
			}
			matches, err := filepath.Glob(filepath.Join(test.dir, ".*.tmp"))
			if err != nil {
				t.Fatalf("filepath.Glob = %v", err)
			}
			if len(matches) != 0 {
				t.Errorf("temporary files left behind: %v", matches)
			}
		})
	}
}

func TestReadLimited(t *testing.T) {
	dir := t.TempDir()
	regular := filepath.Join(dir, "regular")
	if err := os.WriteFile(regular, []byte("12345"), 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", regular, err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(regular, link); err != nil {
		t.Fatalf("os.Symlink = %v", err)
	}

	tests := []struct {
		name    string
		path    string
		limit   int64
		want    string
		wantErr error
	}{
		{name: "below limit", path: regular, limit: 10, want: "12345"},
		{name: "exactly at limit", path: regular, limit: 5, want: "12345"},
		{name: "above limit", path: regular, limit: 4, wantErr: ErrTooLarge},
		{name: "symbolic link", path: link, limit: 10, wantErr: ErrNotRegular},
		{name: "directory", path: dir, limit: 10, wantErr: ErrNotRegular},
		{name: "missing", path: filepath.Join(dir, "missing"), limit: 10, wantErr: fs.ErrNotExist},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ReadLimited(test.path, test.limit)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("ReadLimited(%q, %d) error = %v, want %v", test.path, test.limit, err, test.wantErr)
			}
			if string(got) != test.want {
				t.Errorf("ReadLimited(%q, %d) = %q, want %q", test.path, test.limit, got, test.want)
			}
		})
	}
}
