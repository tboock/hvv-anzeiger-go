//go:build unix

package board

import (
	"fmt"
	"io"
	"os"
	"syscall"
)

// readPrivateFile returns the content of a regular file that belongs to the
// current user, has no other name and grants nothing to group and others.
// It never follows a symbolic link and never blocks on a FIFO or device.
func readPrivateFile(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", errNotPrivate, path)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Check the opened file: the name may point elsewhere by now.
	info, err = f.Stat()
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	switch {
	case !ok || !info.Mode().IsRegular():
		return nil, fmt.Errorf("%w: %s is not a regular file", errNotPrivate, path)
	case stat.Nlink != 1:
		return nil, fmt.Errorf("%w: %s has more than one name", errNotPrivate, path)
	case stat.Uid != uint32(os.Getuid()):
		return nil, fmt.Errorf("%w: %s belongs to another user", errNotPrivate, path)
	case info.Mode().Perm()&0o077 != 0:
		return nil, fmt.Errorf("%w: %s is accessible to others", errNotPrivate, path)
	case info.Size() > limit:
		return nil, fmt.Errorf("%s holds more than %d bytes", path, limit)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s holds more than %d bytes", path, limit)
	}
	return data, nil
}

// checkPrivateDir creates dir if necessary and makes sure that it is a real
// directory of the current user that group and others cannot write, so that
// nobody else can exchange the files in it.
func checkPrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	switch {
	case !ok || !info.IsDir():
		return fmt.Errorf("%w: %s is not a directory", errNotPrivate, dir)
	case stat.Uid != uint32(os.Getuid()):
		return fmt.Errorf("%w: %s belongs to another user", errNotPrivate, dir)
	case info.Mode().Perm()&0o022 != 0:
		return fmt.Errorf("%w: %s is writable by others", errNotPrivate, dir)
	}
	return nil
}

// createPrivateFile writes data to a new file that only the current user
// can access. It fails with an error wrapping fs.ErrExist if path exists,
// even as a dangling symbolic link.
func createPrivateFile(path string, data []byte) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			// A partial file would look like a damaged one later.
			f.Close()
			os.Remove(path)
		}
	}()
	// Make the mode independent of an unusual umask.
	if err := f.Chmod(0o600); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return f.Close()
}
