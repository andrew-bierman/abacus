//go:build unix

package bd

import (
	"errors"
	"os"
	"syscall"
)

// openLiveState opens without blocking or following a symlink at the last path element.
func openLiveState(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}

// isSymlinkRefusal is the error O_NOFOLLOW gives for a symlink.
func isSymlinkRefusal(err error) bool { return errors.Is(err, syscall.ELOOP) }
