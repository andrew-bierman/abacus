//go:build unix

package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// tryFlock opens (creating) path and takes an exclusive or shared flock without blocking. ok is false
// when someone else holds a conflicting lock.
func tryFlock(path string, exclusive bool) (f *os.File, ok bool, err error) {
	f, err = os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	if err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return f, true, nil
}

func closeLock(f *os.File) {
	if f != nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}
}

// lockWait takes the exclusive lock on path, polling for up to timeout or until ctx ends. Waiting
// for another abacus that is installing the same add-ons is normal; waiting forever, or past a
// Ctrl-C, is not.
func lockWait(ctx context.Context, path string, timeout time.Duration) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("could not create %s: %w", filepath.Dir(path), err)
	}
	deadline := time.Now().Add(timeout)
	for {
		if ctx.Err() != nil {
			return nil, errors.New("stopped while waiting for another abacus to install the add-ons")
		}
		f, ok, err := tryFlock(path, true)
		if err != nil {
			return nil, fmt.Errorf("could not lock %s: %w", path, err)
		}
		if ok {
			return func() { closeLock(f) }, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("another abacus has been installing add-ons for %s (lock file %s): wait for it to finish, or delete that lock file if no other abacus is running", timeout.Round(time.Second), path)
		}
		select {
		case <-ctx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
}

var (
	useMu   sync.Mutex
	useHeld = map[string]*os.File{}
)

// holdInUse runs verify with a shared lock. Keep the lock for the life of the process after
// verification succeeds, or release a provisional lock before the caller attempts extraction.
func holdInUse(path string, verify func() error) error {
	useMu.Lock()
	_, held := useHeld[path]
	useMu.Unlock()
	if held {
		return verify()
	}

	f, ok, err := tryFlock(path, false)
	if err != nil {
		return fmt.Errorf("could not acquire the in-use lock %s: %w", path, err)
	}
	if !ok {
		return fmt.Errorf("could not acquire the in-use lock %s: another abacus holds it exclusively", path)
	}
	defer func() { closeLock(f) }()
	if err := verify(); err != nil {
		return err
	}

	useMu.Lock()
	if _, held := useHeld[path]; !held {
		useHeld[path] = f
		f = nil
	}
	useMu.Unlock()
	return nil
}

// killSelf re-delivers a caught signal to this process (a var so a test can observe it).
var killSelf = func(sg syscall.Signal) { _ = syscall.Kill(os.Getpid(), sg) }

// interruptContext cancels on SIGINT or SIGTERM, so an install can remove its partial file.
// done stops listening and, when a signal arrived, delivers it again with the default action: the
// process ends as it would have without the cleanup.
func interruptContext(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
	var got os.Signal // written by the watcher goroutine, read after it has exited
	stop, exited := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case got = <-ch:
			cancel()
		case <-stop:
		}
	}()
	return ctx, func() {
		close(stop)
		signal.Stop(ch)
		<-exited
		if got == nil { // a signal that arrived as done ran is still in the channel: it must not be lost
			select {
			case got = <-ch:
			default:
			}
		}
		cancel()
		if sg, ok := got.(syscall.Signal); ok {
			signal.Reset(syscall.SIGINT, syscall.SIGTERM)
			killSelf(sg)
		}
	}
}
