// Package atomicfile publishes complete private files.
//
// Writers replace a file in one step, so a reader observes either the previous
// content or the new content, never a partial write, even if the process or
// the machine stops in between.
package atomicfile

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// ErrTooLarge reports that a file exceeds the limit given to [ReadLimited].
var ErrTooLarge = errors.New("file exceeds the size limit")

// ErrNotRegular reports that a path does not name a regular file, for example
// because it is a symbolic link or a directory.
var ErrNotRegular = errors.New("not a regular file")

// Write replaces the file at path with data.
//
// The new content is written to a temporary file in the same directory with
// mode 0600, flushed to stable storage and renamed over path. A symbolic link
// at path is replaced, not followed. Missing parent directories are created
// with mode 0700.
func Write(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			// The rename did not happen; the temporary file is garbage.
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return syncDir(dir)
}

// syncDir makes a completed rename in dir durable.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		d.Close()
		return fmt.Errorf("sync directory %s: %w", dir, err)
	}
	return d.Close()
}

// ReadLimited returns the content of the regular file at path.
//
// It returns an error wrapping [ErrNotRegular] if path is a symbolic link or
// not a regular file, and an error wrapping [ErrTooLarge] if the file holds
// more than limit bytes. A missing file is reported as [fs.ErrNotExist].
func ReadLimited(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s", ErrNotRegular, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Read one byte past the limit: the size may change after Lstat.
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: %s holds more than %d bytes", ErrTooLarge, path, limit)
	}
	return data, nil
}
