package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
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
	// Rescan is how long a found list is kept before the folders are listed again (default one minute).
	Rescan time.Duration
	// Now is the clock; nil means time.Now.
	Now func() time.Time

	mu      sync.Mutex
	disc    ProjectDiscovery
	foundAt time.Time
	cache   map[string]cachedRead
}

type cachedRead struct {
	fp   string
	read ProjectRead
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
	g.disc, g.foundAt = g.Source.DiscoverProjects(roots, extra), g.now()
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
	reads := make([]ProjectRead, len(disc.Projects))
	var todo []Project
	var todoAt []int
	fps := make([]string, len(disc.Projects))
	g.mu.Lock()
	cache := g.cache
	g.mu.Unlock()
	for i, p := range disc.Projects {
		src := g.Source.SourceFor(p)
		if src == nil {
			reads[i] = ProjectRead{Project: p, Err: errors.New("no reader")}
			continue
		}
		fps[i] = fingerprintOf(src, ctx)
		if c, ok := cache[p.Dir]; ok && fps[i] != "" && c.fp == fps[i] && c.read.Err == nil {
			reads[i] = c.read
			reads[i].Project = p
			continue
		}
		todo, todoAt = append(todo, p), append(todoAt, i)
	}
	for j, r := range ReadProjects(ctx, todo, g.Source.SourceFor) {
		reads[todoAt[j]] = r
	}
	next := make(map[string]cachedRead, len(reads))
	for i, r := range reads {
		if r.Err == nil {
			next[r.Project.Dir] = cachedRead{fp: fps[i], read: r}
		}
	}
	g.mu.Lock()
	g.cache = next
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
// still re-read, as often as a single such tracker would be.
func (g *GlobalSource) Fingerprint(ctx context.Context) (string, error) {
	disc, err := g.discover(false)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	slow := false
	for _, p := range disc.Projects {
		src := g.Source.SourceFor(p)
		fp := ""
		if src != nil {
			fp = fingerprintOf(src, ctx)
		}
		if fp == "" {
			slow = true
		}
		h.Write([]byte(p.Dir + "\x00" + fp + "\x00"))
	}
	if slow {
		h.Write([]byte(g.now().Truncate(30 * time.Second).String()))
	}
	return hex.EncodeToString(h.Sum(nil)[:8]), nil
}
