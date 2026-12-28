//go:build !windows

package profile

import (
	"golang.org/x/sys/unix"
	"os"
)

// TryLockState acquires the same state lock without waiting for another process.
func TryLockState(path string) (func(), error) {
	return NewStore(path).lockWith(func(file *os.File) error {
		return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	})
}

func lockFile(file *os.File) error {
	for {
		err := unix.Flock(int(file.Fd()), unix.LOCK_EX)
		if err != unix.EINTR {
			return err
		}
	}
}
func unlockFile(file *os.File) error { return unix.Flock(int(file.Fd()), unix.LOCK_UN) }
