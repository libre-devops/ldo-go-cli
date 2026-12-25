//go:build !windows

package tokenstore

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// tryLock takes the lock on an open file: false when another command has it.
func tryLock(file *os.File) (bool, error) {
	for {
		err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		switch {
		case errors.Is(err, unix.EINTR):
			continue
		case errors.Is(err, unix.EWOULDBLOCK):
			return false, nil
		case errors.Is(err, errors.ErrUnsupported), errors.Is(err, unix.ENOLCK):
			// Some network folders have no locks. Each write is still whole: at worst, of two
			// commands that sign in at the same moment, one signs in again later.
			return true, nil
		}
		return err == nil, err
	}
}
