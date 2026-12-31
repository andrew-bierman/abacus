//go:build unix

package trackerstore

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// acquireServeLock takes an exclusive flock on <dir>/.serve.lock, held
// until the returned function runs. taskstore v0.4.0 locks .tasks/.lock
// per call, so a guard (Get) followed by a write is not atomic across
// processes; one lock here, around the whole dispatch, makes it atomic.
func acquireServeLock(ctx context.Context, dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, ".serve.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			break
		} else if err != syscall.EWOULDBLOCK && err != syscall.EINTR {
			_ = f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
