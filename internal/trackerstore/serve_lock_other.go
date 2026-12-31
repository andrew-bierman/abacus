//go:build !unix

package trackerstore

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// acquireServeLock on non-unix builds: an O_EXCL lock file, held until
// the returned function runs. See serve_lock_unix.go for why one lock
// around the whole dispatch is needed.
func acquireServeLock(ctx context.Context, dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	p := filepath.Join(dir, ".serve.lock")
	for {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err == nil {
			return func() { _ = f.Close(); _ = os.Remove(p) }, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}
