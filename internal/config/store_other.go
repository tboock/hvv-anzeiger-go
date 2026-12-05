//go:build !unix

package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// owner identifies the account a file belongs to.
type owner struct{ uid, gid int }

func ownerOf(fs.FileInfo) owner { return owner{uid: os.Getuid(), gid: os.Getgid()} }

// openLockFile fails on platforms without advisory file locks: a change is
// refused rather than applied without protection against a second writer.
func openLockFile(string) (*os.File, error) {
	return nil, fmt.Errorf("lock configuration: %w", errors.ErrUnsupported)
}

func tryLock(*os.File) error { return errors.ErrUnsupported }

func unlock(*os.File) error { return nil }
