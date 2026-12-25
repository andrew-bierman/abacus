//go:build unix

package core

import (
	"os"
	"syscall"
	"time"
)

// configLockWait is how long a settings write waits for another one. A write takes milliseconds, so a lock held longer
// is a stuck process, and waiting for it for ever would also hold every other write and the shutdown of a server.
var configLockWait = 10 * time.Second

// lockConfig takes an exclusive advisory lock beside the config file, so a TUI and a CLI (or two
// of either) cannot interleave their read-modify-write. The lock is released when unlock runs
// or the process dies. errLockBusy says another process kept it for configLockWait.
func lockConfig(path string) (unlock func(), err error) { return lockWithin(path, configLockWait) }

// lockWithin takes the lock beside path, but gives up after wait instead of blocking: it retries a
// non-blocking lock every few milliseconds and returns errLockBusy when the time is up.
func lockWithin(path string, wait time.Duration) (unlock func(), err error) {
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, nil
		}
		if err != syscall.EWOULDBLOCK || !time.Now().Before(deadline) {
			f.Close()
			if err == syscall.EWOULDBLOCK {
				return nil, errLockBusy
			}
			return nil, err
		}
		time.Sleep(10 * time.Millisecond)
	}
}
