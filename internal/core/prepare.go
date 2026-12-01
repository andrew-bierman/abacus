package core

import (
	"context"
	"os"
	"time"
)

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
	s.mu.Lock()
	already := s.noticed // a later call over already-unpacked tools reports nothing
	s.mu.Unlock()
	for i, t := range tools {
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
