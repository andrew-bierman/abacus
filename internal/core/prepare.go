package core

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// lockAcquisitions counts extraction-lock acquisitions (a test reads it).
var lockAcquisitions atomic.Int32

// lockHolder takes the extraction lock once for a whole preparation, so the tools of one root are
// not each queued behind another abacus for the full wait.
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

// First-run timing. Unpacking the built-in tools and the first start of a freshly unpacked
// program (the system scans a new executable before it runs) are slow on a loaded machine, and
// neither is a tool's fault. So unpacking happens first with its own deadline, no per-tool
// detection deadline runs while it does, and a tool that is still silent just after being
// unpacked is "preparing", never "broken".
var (
	// PrepareDeadline bounds unpacking every built-in tool, lock wait included (a start waits
	// up to lockTimeout for another abacus that is unpacking the same copy).
	PrepareDeadline = 5 * time.Minute
	// FreshWindow is how long after unpacking a silent tool still counts as starting for the first time.
	FreshWindow = 2 * time.Minute
	// PrepareProgress, when set, is told how many of the tools are unpacked, but only on a run
	// that had to unpack (the same run PrepareNotice speaks for).
	PrepareProgress func(done, total int)
)

// PrepareEmbedded unpacks the given built-in tools, one after another, under PrepareDeadline. It
// does nothing for a tool already unpacked and verified. A failure is remembered by the set and
// reported by the tool's own detection, so nothing is returned.
func PrepareEmbedded(ctx context.Context, tools []string) {
	s := embeddedSetNow()
	if s == nil || len(tools) == 0 {
		return
	}
	ctx, stop := interruptContext(ctx) // Ctrl-C removes a partial file, as in ResolveEmbedded
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, PrepareDeadline)
	defer cancel()
	h := &lockHolder{}
	defer func() { h.mu.Lock(); h.release(); h.mu.Unlock() }()
	ctx = context.WithValue(ctx, holderKey{}, h)
	s.mu.Lock()
	already := s.noticed // a later call over already-unpacked tools reports nothing
	s.mu.Unlock()
	for i, t := range tools {
		if ctx.Err() != nil { // Ctrl-C or the deadline: stop, do not try the rest
			return
		}
		ResolveEmbeddedCtx(ctx, t)
		s.mu.Lock()
		noticed := s.noticed
		s.mu.Unlock()
		if noticed && !already && PrepareProgress != nil {
			PrepareProgress(i+1, len(tools))
		}
	}
}

// FreshlyUnpacked reports whether the built-in tool was unpacked within FreshWindow, by this or
// another abacus (the marker written when an unpack finishes carries the time).
func FreshlyUnpacked(tool string) bool {
	p := ResolvedEmbedded(tool)
	if p == "" {
		return false
	}
	fi, err := os.Lstat(markerOf(p))
	return err == nil && time.Since(fi.ModTime()) < FreshWindow
}
