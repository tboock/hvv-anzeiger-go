//go:build !unix

package board

import (
	"fmt"
	"os"

	"github.com/tboock/hvv-anzeiger-go/internal/atomicfile"
)

// readPrivateFile returns the content of a regular file. Ownership and
// permissions cannot be checked on this platform.
func readPrivateFile(path string, limit int64) ([]byte, error) {
	return atomicfile.ReadLimited(path, limit)
}

// checkPrivateDir creates dir if necessary and makes sure it is a directory.
func checkPrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s is not a directory", errNotPrivate, dir)
	}
	return nil
}

// createPrivateFile writes data to a new file. It fails with an error
// wrapping fs.ErrExist if path exists.
func createPrivateFile(path string, data []byte) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(path)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return f.Close()
}
