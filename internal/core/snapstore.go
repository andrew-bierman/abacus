package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
)

// A read of every workspace is one tracker-tool process per workspace: about a second each. What makes it
// usable at a thousand is not running them again. Each workspace's last snapshot is kept under the change
// fingerprint it was read at (a stat of the store's manifest, no process); a workspace whose fingerprint has
// not moved is not read. The TUI and the Mac app keep that in memory (GlobalSource); a command line that runs
// once and exits, and the next launch of either, keep it in a folder under the app's state (DiskSnapshotStore).

// SnapshotStore keeps a workspace's snapshot under the fingerprint it was read at.
type SnapshotStore interface {
	// Load returns the snapshot kept for dir when it was read at fingerprint fp.
	Load(dir, fp string) (TaskSnapshot, bool)
	// Save keeps snap for dir at fp. A failure to keep it is not an error: the next read is just slower.
	Save(dir, fp string, snap TaskSnapshot)
}

// ErrNotRead marks a workspace the time limit stopped before it was read. It is not a fault of the workspace:
// the read is simply carried on at the next refresh or run.
var ErrNotRead = errors.New("not read before the time limit")

// ReadProgress is told how many of total workspaces are done (read, loaded or given up on).
type ReadProgress func(done, total int)

// ReadProjectsCached is ReadProjects with the store: each project's fingerprint is taken first, and a project
// whose stored snapshot matches it is not read. A project that fails is its own error and is never stored.
// Once ctx ends, the projects not yet started are returned as errors ("not read before the time limit") and
// everything already read is kept, so a rerun carries on from there. store and progress may be nil.
func ReadProjectsCached(ctx context.Context, projects []Project, source func(Project) TaskSource, store SnapshotStore, progress ReadProgress) []ProjectRead {
	out := make([]ProjectRead, len(projects))
	sem := make(chan struct{}, ProjectReaders)
	var wg sync.WaitGroup
	var done atomic.Int64
	tick := func() {
		if n := int(done.Add(1)); progress != nil {
			progress(n, len(projects))
		}
	}
	for i, p := range projects {
		out[i].Project = p
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			out[i].Err = fmt.Errorf("%w: %v", ErrNotRead, ctx.Err())
			tick()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			defer tick()
			pctx, cancel := context.WithTimeout(ctx, ProjectReadTimeout)
			defer cancel()
			out[i].Snapshot, out[i].Err = readOne(pctx, p, source, store)
			if errors.Is(out[i].Err, ErrNotRead) && ctx.Err() == nil { // this tracker's own limit, not the caller's
				out[i].Err = fmt.Errorf("took longer than %s to read, skipped", ProjectReadTimeout)
			}
		}()
	}
	wg.Wait()
	return out
}

func readOne(ctx context.Context, p Project, source func(Project) TaskSource, store SnapshotStore) (TaskSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return TaskSnapshot{}, fmt.Errorf("%w: %v", ErrNotRead, err)
	}
	src := source(p)
	if src == nil {
		return TaskSnapshot{}, errors.New("no reader")
	}
	fp := ""
	if store != nil {
		fp = fingerprintOf(src, ctx)
		if s, ok := store.Load(p.Dir, fp); ok && fp != "" {
			s.Tracker = p.Name // a name can change when another workspace with the same folder name appears
			return s, nil
		}
	}
	snap, err := src.Snapshot(ctx)
	if err != nil && ctx.Err() != nil { // cut off by the time limit, not a fault of the workspace
		return snap, fmt.Errorf("%w: %v", ErrNotRead, err)
	}
	if err == nil && store != nil && fp != "" {
		store.Save(p.Dir, fp, snap)
	}
	return snap, err
}

// MemorySnapshotStore is the in-process store of a front-end that refreshes. Safe for concurrent use.
type MemorySnapshotStore struct {
	mu sync.Mutex
	m  map[string]memEntry
}

type memEntry struct {
	fp   string
	snap TaskSnapshot
}

func (s *MemorySnapshotStore) Load(dir, fp string) (TaskSnapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.m[dir]; ok && fp != "" && e.fp == fp {
		return e.snap, true
	}
	return TaskSnapshot{}, false
}

func (s *MemorySnapshotStore) Save(dir, fp string, snap TaskSnapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]memEntry{}
	}
	s.m[dir] = memEntry{fp, snap}
}

// Retain drops what is kept for every directory not in keep (a workspace that went away).
func (s *MemorySnapshotStore) Retain(keep []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := make(map[string]bool, len(keep))
	for _, d := range keep {
		k[d] = true
	}
	for d := range s.m {
		if !k[d] {
			delete(s.m, d)
		}
	}
}

// NewLayeredStore is mem first, then disk (nil for none); a hit on disk is kept in mem too.
func NewLayeredStore(mem SnapshotStore, disk SnapshotStore) SnapshotStore {
	return layeredStore{mem, disk}
}

type layeredStore struct{ mem, disk SnapshotStore }

func (l layeredStore) Load(dir, fp string) (TaskSnapshot, bool) {
	if s, ok := l.mem.Load(dir, fp); ok {
		return s, true
	}
	if l.disk != nil {
		if s, ok := l.disk.Load(dir, fp); ok {
			l.mem.Save(dir, fp, s)
			return s, true
		}
	}
	return TaskSnapshot{}, false
}

func (l layeredStore) Save(dir, fp string, snap TaskSnapshot) {
	l.mem.Save(dir, fp, snap)
	if l.disk != nil {
		l.disk.Save(dir, fp, snap)
	}
}

// DiskSnapshotStore keeps one file per workspace in Dir (mode 0600, the folder 0700), named by a hash of the
// workspace directory and written atomically. A file that is missing, damaged, from another build, for another
// directory or another fingerprint is a miss. The files hold task text the tracker already holds, so they are
// as private as the tracker and are listed by `abacus where`; deleting the folder only makes the next read slower.
type DiskSnapshotStore struct {
	Dir     string // the folder
	Version string // the build; a snapshot read by another build is not trusted
}

const (
	snapFileVersion = 1
	maxSnapFile     = 8 << 20 // a bigger snapshot is not kept: reading it back would cost what the tracker read does
)

type snapFile struct {
	V        int          `json:"v"`
	Build    string       `json:"build"`
	Dir      string       `json:"dir"`
	FP       string       `json:"fp"`
	Snapshot TaskSnapshot `json:"snapshot"`
}

func (s DiskSnapshotStore) path(dir string) string {
	h := sha256.Sum256([]byte(dir))
	return filepath.Join(s.Dir, hex.EncodeToString(h[:10])+".json")
}

func (s DiskSnapshotStore) Load(dir, fp string) (TaskSnapshot, bool) {
	if s.Dir == "" || fp == "" {
		return TaskSnapshot{}, false
	}
	p := s.path(dir)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxSnapFile {
		return TaskSnapshot{}, false
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return TaskSnapshot{}, false
	}
	var f snapFile
	if json.Unmarshal(b, &f) != nil || f.V != snapFileVersion || f.Build != s.Version || f.Dir != dir || f.FP != fp {
		return TaskSnapshot{}, false
	}
	return f.Snapshot, true
}

func (s DiskSnapshotStore) Save(dir, fp string, snap TaskSnapshot) {
	if s.Dir == "" || fp == "" {
		return
	}
	b, err := json.Marshal(snapFile{V: snapFileVersion, Build: s.Version, Dir: dir, FP: fp, Snapshot: snap})
	if err != nil || len(b) > maxSnapFile || os.MkdirAll(s.Dir, 0o700) != nil {
		return
	}
	_ = writeAtomic(s.path(dir), b, 0o600)
}

// Prune removes the files of workspaces that are not in keep, for a scan that finished. It leaves anything
// that is not one of its own files alone.
func (s DiskSnapshotStore) Prune(keep []string) {
	if s.Dir == "" {
		return
	}
	want := make(map[string]bool, len(keep))
	for _, d := range keep {
		want[filepath.Base(s.path(d))] = true
	}
	ents, err := os.ReadDir(s.Dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		n := e.Name()
		if e.Type().IsRegular() && len(n) == 25 && filepath.Ext(n) == ".json" && !want[n] {
			_ = os.Remove(filepath.Join(s.Dir, n))
		}
	}
}

// SnapshotCacheDir is the folder the default store keeps its files in, under the app's state folder.
func SnapshotCacheDir() (string, error) {
	p, err := DefaultRecentTrackersPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), "workspace-cache"), nil
}

// DefaultSnapshotStore is the disk store for this build, or nil when there is no home to keep it in or the
// user turned it off with ABACUS_SNAPSHOT_CACHE=0.
func DefaultSnapshotStore(version string, getenv func(string) string) SnapshotStore {
	if getenv != nil && getenv("ABACUS_SNAPSHOT_CACHE") == "0" {
		return nil
	}
	d, err := SnapshotCacheDir()
	if err != nil {
		return nil
	}
	return DiskSnapshotStore{Dir: d, Version: version}
}
