package core

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// lockAcquisitions counts install-lock acquisitions (a test reads it).
var lockAcquisitions atomic.Int32

// lockHolder takes an install lock once for a whole operation.
type lockHolder struct {
	mu     sync.Mutex
	path   string
	unlock func()
}

type holderKey struct{}

func holderFrom(ctx context.Context) *lockHolder {
	h, _ := ctx.Value(holderKey{}).(*lockHolder)
	return h
}

func (h *lockHolder) acquire(ctx context.Context, path string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.unlock != nil && h.path == path {
		return nil
	}
	h.release()
	unlock, err := lockWait(ctx, path, lockTimeout)
	if err != nil {
		return err
	}
	lockAcquisitions.Add(1)
	h.path, h.unlock = path, unlock
	return nil
}

func (h *lockHolder) release() {
	if h.unlock != nil {
		h.unlock()
		h.unlock = nil
	}
}

// FreshWindow is how long after an add-on was installed a silent tool still counts as
// starting for the first time (the system scans a new executable before it runs).
var FreshWindow = 2 * time.Minute

// FreshlyInstalled reports whether the add-on was installed within FreshWindow.
func FreshlyInstalled(tool string) bool {
	p := InstalledAddon(tool)
	if p == "" {
		return false
	}
	fi, err := os.Lstat(markerOf(p))
	return err == nil && time.Since(fi.ModTime()) < FreshWindow
}
