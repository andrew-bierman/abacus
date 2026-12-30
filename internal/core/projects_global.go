package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// GlobalSource is the global view as one long-lived task source for a front-end that refreshes: it keeps each
// project's last snapshot and asks the cheap question (has the tracker's change fingerprint moved?) before it
// runs anything, so a refresh reads only the trackers that changed. It is also a TaskFingerprinter, so the
// front-end's own live refresh works on the whole. Safe for concurrent use.
type GlobalSource struct {
	// Source lists and reads the projects.
	Source ProjectSource
	// Where returns the folders to scan and the extra single trackers. It runs on every rescan, so a setting
	// changed meanwhile is honored; an error (no roots) is the error of the read.
	Where func() (roots, extra []string, err error)
	// Rules, when set, is the user's exclude and include setting, applied to each scan (an included folder
	// is scanned as one more single tracker). It runs on every rescan like Where.
	Rules func() ScanRules
	// Rescan is how long a found list is kept before the folders are listed again (default one minute).
	Rescan time.Duration
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Disk, when set, is also asked for (and given) each snapshot, so a new launch starts warm.
	Disk SnapshotStore
	// Progress, when set, is told how far a read is (done of total workspaces).
	Progress ReadProgress

	mu      sync.Mutex
	disc    ProjectDiscovery
	foundAt time.Time
	mem     MemorySnapshotStore
	memOnce sync.Once // gives mem the clock
	late    bool      // the last read stopped at its time limit with workspaces still unread
	failed  bool      // the last read left out a workspace that failed and may work at the next try
}

func (g *GlobalSource) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// discover returns the project list, scanning again when it is older than Rescan (or force).
func (g *GlobalSource) discover(force bool) (ProjectDiscovery, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	every := g.Rescan
	if every <= 0 {
		every = time.Minute
	}
	if !force && !g.foundAt.IsZero() && g.now().Sub(g.foundAt) < every {
		return g.disc, nil
	}
	roots, extra, err := g.Where()
	if err != nil {
		return ProjectDiscovery{}, err
	}
	var rules ScanRules
	if g.Rules != nil {
		rules = g.Rules()
	}
	g.disc, g.foundAt = rules.Apply(g.Source.DiscoverProjects(roots, append(extra[:len(extra):len(extra)], rules.IncludedDirs()...))), g.now()
	return g.disc, nil
}

func fingerprintOf(src TaskSource, ctx context.Context) string {
	if f, ok := src.(TaskFingerprinter); ok {
		if fp, err := f.Fingerprint(ctx); err == nil {
			return fp
		}
	}
	return ""
}

// Discovery is the last scan (rescanning if it is old), for a screen that names the projects.
func (g *GlobalSource) Discovery() (ProjectDiscovery, error) { return g.discover(false) }

// Snapshot is the merged snapshot of every project. A project whose fingerprint equals the one kept is not
// read again; one without a fingerprint is read every time. A forced rescan happens on every call, so a
// project added since shows at the next refresh.
func (g *GlobalSource) Snapshot(ctx context.Context) (TaskSnapshot, error) {
	disc, err := g.discover(true)
	if err != nil {
		return TaskSnapshot{}, err
	}
	g.memOnce.Do(func() { g.mem.Now = g.now })
	// This process stays up, so the long memory of a failure on disk (for command lines) is not for it.
	reads := ReadProjectsCached(ctx, disc.Projects, g.Source.SourceFor, layeredStore{&g.mem, RetrySoon(g.Disk)}, g.Progress)
	dirs := make([]string, len(disc.Projects))
	for i, p := range disc.Projects {
		dirs[i] = p.Dir
	}
	g.mem.Retain(dirs)
	late, failed := false, false
	for _, r := range reads {
		if errors.Is(r.Err, ErrNotRead) {
			late = true
		} else if r.Err != nil && !failed {
			failed = !projectNotSetUp(r)
		}
	}
	g.mu.Lock()
	g.late, g.failed = late, failed
	g.mu.Unlock()
	snap := MergeProjects(reads)
	snap.Warnings = append(snap.Warnings, disc.Notes...)
	if disc.Truncated {
		snap.Warnings = append(snap.Warnings, "a scan limit was reached: some workspaces may be missing")
	}
	return snap, nil
}

// Fingerprint is one token for the whole: it moves when any project's fingerprint moves or the project list
// does. A project with no fingerprint (a server-mode store) makes the token move every 30 seconds, so it is
// still re-read, as often as a single such tracker would be. So does a project whose last read failed: a lock or
// a busy machine passes without the tracker changing. A folder with no database has nothing to read until its
// files change. A check that ctx cut short is ErrFingerprintFailed, never a token.
func (g *GlobalSource) Fingerprint(ctx context.Context) (string, error) {
	disc, err := g.discover(false)
	if err != nil {
		return "", err
	}
	projects := disc.Projects
	fps := make([]string, len(projects))
	slow := false
	readOneFP := func(p Project) (fp string, isSlow bool, err error) {
		src := g.Source.SourceFor(p)
		if src != nil {
			fp = fingerprintOf(src, ctx)
		}
		if fp == "" && ctx.Err() != nil {
			return "", false, fmt.Errorf("%w: %v", ErrFingerprintFailed, ctx.Err())
		}
		if fp == "" && DiagnoseTracker(p.Dir, nil).NoDatabase() {
			fp = FolderFingerprint(p.Dir)
		}
		return fp, fp == "", nil
	}
	if len(projects) < ProjectReaders {
		for i, p := range projects {
			fp, isSlow, err := readOneFP(p)
			if err != nil {
				return "", err
			}
			fps[i] = fp
			slow = slow || isSlow
		}
	} else {
		var (
			next     atomic.Int64
			firstErr error
			errOnce  sync.Once
			anySlow  atomic.Bool
			wg       sync.WaitGroup
		)
		workers := min(len(projects), ProjectReaders)
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for {
					if ctx.Err() != nil {
						errOnce.Do(func() {
							firstErr = fmt.Errorf("%w: %v", ErrFingerprintFailed, ctx.Err())
						})
						return
					}
					idx := int(next.Add(1) - 1)
					if idx >= len(projects) {
						return
					}
					fp, isSlow, err := readOneFP(projects[idx])
					if err != nil {
						errOnce.Do(func() { firstErr = err })
						return
					}
					fps[idx] = fp
					if isSlow {
						anySlow.Store(true)
					}
				}
			}()
		}
		wg.Wait()
		if firstErr != nil {
			return "", firstErr
		}
		slow = anySlow.Load()
	}
	h := sha256.New()
	var buf []byte
	for i, p := range projects {
		buf = append(buf[:0], p.Dir...)
		buf = append(buf, 0)
		buf = append(buf, fps[i]...)
		buf = append(buf, 0)
		h.Write(buf)
	}
	g.mu.Lock()
	late, failed := g.late, g.failed
	g.mu.Unlock()
	switch {
	case late: // unread workspaces are waiting: let the next refresh carry on at once
		buf = append(buf[:0], g.now().Truncate(time.Second).String()...)
		h.Write(buf)
	case slow || failed:
		buf = append(buf[:0], g.now().Truncate(30*time.Second).String()...)
		h.Write(buf)
	}
	return hex.EncodeToString(h.Sum(nil)[:8]), nil
}
