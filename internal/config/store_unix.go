//go:build unix

package config

import (
	"io/fs"
	"os"
	"syscall"
)

// owner identifies the account a file belongs to.
type owner struct{ uid, gid int }

func ownerOf(info fs.FileInfo) owner {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return owner{uid: int(stat.Uid), gid: int(stat.Gid)}
	}
	return owner{uid: os.Getuid(), gid: os.Getgid()}
}

// openLockFile opens the lock file without following a symbolic link, so
// that a planted link cannot redirect the lock or the marker byte.
func openLockFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
}

// tryLock takes the exclusive lock if no other open file holds it.
func tryLock(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

func unlock(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
}
