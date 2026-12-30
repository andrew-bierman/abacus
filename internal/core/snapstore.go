package core

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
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
	var tickMu sync.Mutex // counting and telling are one step: two workers finishing together must not report 13 before 11
	done := 0
	tick := func() {
		tickMu.Lock()
		defer tickMu.Unlock()
		done++
		if progress != nil {
			progress(done, len(projects))
		}
	}
	for _, i := range readOrder(projects, store) {
		p := projects[i]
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
			out[i].Snapshot, out[i].Err = recoveredRead(func() (TaskSnapshot, error) { return readOne(pctx, p, source, store) })
			if errors.Is(out[i].Err, ErrNotRead) && ctx.Err() == nil { // this tracker's own limit, not the caller's
				out[i].Err = fmt.Errorf("took longer than %s to read, skipped", ProjectReadTimeout)
			}
		}()
	}
	wg.Wait()
	return out
}

// readOrder is the order the projects are started in: the ones whose tracker changed most recently first (the
// active work, which a partial answer should show before the rest), and the ones that failed their last read
// last, so a broken tracker never holds a working one back: that is also so once its failure is too old to answer
// with, which is when reading it costs something. A folder that changed since may work again, so it is not held back.
// The result of the read stays indexed as given.
func readOrder(projects []Project, store SnapshotStore) []int {
	type key struct {
		failed bool
		mod    int64
	}
	keys := make([]key, len(projects))
	fm, _ := store.(failureMemo)
	for i, p := range projects {
		if fi, err := os.Stat(filepath.Join(p.Dir, ".beads")); err == nil {
			keys[i].mod = fi.ModTime().UnixNano()
		}
		if fm != nil {
			keys[i].failed = fm.FailedLast(p.Dir, FolderFingerprint(p.Dir))
		}
	}
	order := make([]int, len(projects))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ka, kb := keys[order[a]], keys[order[b]]
		if ka.failed != kb.failed {
			return kb.failed
		}
		return ka.mod > kb.mod
	})
	return order
}

func readOne(ctx context.Context, p Project, source func(Project) TaskSource, store SnapshotStore) (TaskSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return TaskSnapshot{}, fmt.Errorf("%w: %v", ErrNotRead, err)
	}
	src := source(p)
	if src == nil {
		return TaskSnapshot{}, errors.New("no reader")
	}
	if d := DiagnoseTracker(p.Dir, nil); d.NoDatabase() { // a tracker with no database can only fail: do not start a process for it
		return TaskSnapshot{}, errors.New(d.Reason)
	}
	fp, ffp := "", ""
	if store != nil {
		fp = fingerprintOf(src, ctx)
		ffp = fp + "|" + FolderFingerprint(p.Dir)
		if s, ok := store.Load(p.Dir, fp); ok && fp != "" {
			if s.Tracker != p.Name { // a name can change when another workspace with the same folder name appears
				s.Tracker = p.Name
				if r, ok := store.(renamer); ok { // or the next LastGood would answer under the old name
					r.Rename(p.Dir, p.Name)
				}
			}
			return s, nil
		}
		if fm, ok := store.(failureMemo); ok { // a tracker that just failed is not asked again before it could have changed
			if err, ok := fm.LoadFailure(p.Dir, ffp); ok {
				return TaskSnapshot{}, err
			}
		}
	}
	snap, err := src.Snapshot(ctx)
	err = ExplainRead(p, err)
	if err != nil && ctx.Err() != nil { // cut off by the time limit, not a fault of the workspace
		return snap, fmt.Errorf("%w: %v", ErrNotRead, err)
	}
	if err == nil && store != nil { // with no fingerprint the memory still keeps it as the last good read, never as a hit
		store.Save(p.Dir, fp, snap)
	}
	if err != nil && store != nil {
		if fm, ok := store.(failureMemo); ok {
			fm.SaveFailure(p.Dir, ffp, err)
		}
	}
	return snap, err
}

// FolderFingerprint is what a failed read is remembered under, taken with a few stats and no process: the
// size and modification time of the tracker folder, its metadata and its stores. A tracker that was repaired,
// restarted or written to changes it, so its failure is read again; one nobody touched keeps its memo.
func FolderFingerprint(dir string) string {
	var b strings.Builder
	for _, rel := range []string{".beads", ".beads/metadata.json", ".beads/embeddeddolt", ".beads/dolt", ".beads/config.yaml"} {
		if fi, err := os.Lstat(filepath.Join(dir, rel)); err == nil {
			fmt.Fprintf(&b, "%s:%d:%d;", rel, fi.Size(), fi.ModTime().UnixNano())
		}
	}
	return b.String()
}

type lightKey struct{}

// WithLightReads marks a read that only needs counts and readability: a provider may answer from a cheap count
// instead of reading every task (doctor does not list tasks).
func WithLightReads(ctx context.Context) context.Context {
	return context.WithValue(ctx, lightKey{}, true)
}

// LightReads reports whether ctx asks for the cheap read.
func LightReads(ctx context.Context) bool { v, _ := ctx.Value(lightKey{}).(bool); return v }

// ProjectCount is one project's task counts, or why there are none.
type ProjectCount struct {
	Project Project
	Counts  TaskCounts
	Err     error
}

// ReadCountsCached asks count for each project's counts, ProjectReaders at once, with the same failure memo and
// per-project time limit as ReadProjectsCached. It reads no task.
func ReadCountsCached(ctx context.Context, projects []Project, count func(context.Context, Project) (TaskCounts, error), store SnapshotStore) []ProjectCount {
	out := make([]ProjectCount, len(projects))
	sem := make(chan struct{}, ProjectReaders)
	var wg sync.WaitGroup
	for i, p := range projects {
		out[i].Project = p
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			out[i].Err = fmt.Errorf("%w: %v", ErrNotRead, ctx.Err())
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			pctx, cancel := context.WithTimeout(ctx, ProjectReadTimeout)
			defer cancel()
			fm, _ := store.(failureMemo)
			slot, key := p.Dir+countsSlot, FolderFingerprint(p.Dir)
			if fm != nil {
				if err, ok := fm.LoadFailure(slot, key); ok {
					out[i].Err = err
					return
				}
			}
			var c TaskCounts
			var err error
			if d := DiagnoseTracker(p.Dir, nil); d.NoDatabase() {
				err = errors.New(d.Reason)
			} else {
				c, err = recoveredRead(func() (TaskCounts, error) { return count(pctx, p) })
				err = ExplainRead(p, err)
			}
			switch {
			case err != nil && pctx.Err() != nil:
				if ctx.Err() == nil {
					err = fmt.Errorf("took longer than %s to read, skipped", ProjectReadTimeout)
				} else {
					err = fmt.Errorf("%w: %v", ErrNotRead, err)
				}
			case err != nil && fm != nil:
				fm.SaveFailure(slot, key, err)
			}
			out[i].Counts, out[i].Err = c, err
		}()
	}
	wg.Wait()
	return out
}

// FailureMemoTTL is how long a failed read of one workspace is remembered. Without it every refresh runs the
// tracker tool again for each broken workspace (a stopped server, a folder left behind), seconds of work that
// can only fail again; a changed fingerprint or this much time ends the memory.
const FailureMemoTTL = 30 * time.Second

// failedIn is whether a failure kept under fp was of the folder state folder (the keys end with it, see readOne).
func failedIn(fp, folder string) bool { return strings.HasSuffix(fp, "|"+folder) }

// countsSlot after a workspace's folder names the memory of its failed count reads (ReadCountsCached). It is apart
// from the one of whole reads: the error is the vaguer one ("no tracker found here"), and doctor and a task list
// run in turn would otherwise each forget what the other learned.
const countsSlot = "\x00counts"

// failureMemo is an optional part of a SnapshotStore: it remembers failed reads for FailureMemoTTL.
type failureMemo interface {
	// FailedLast reports whether the last read of dir failed, however long ago, with its folder as it is now
	// (FolderFingerprint). The tracker's own fingerprint is not asked: taking it for every project only to order them
	// would cost too much.
	FailedLast(dir, folder string) bool
	LoadFailure(dir, fp string) (error, bool)
	SaveFailure(dir, fp string, err error)
}

// renamer is an optional part of a SnapshotStore: it changes the name a kept snapshot is under. The disk store has
// none: its files are shared by processes that may each see another set of workspaces, and so other names.
type renamer interface{ Rename(dir, name string) }

// MemorySnapshotStore is the in-process store of a front-end that refreshes. Safe for concurrent use.
type MemorySnapshotStore struct {
	mu    sync.Mutex
	m     map[string]memEntry
	fails map[string]failEntry
	// Now is the clock of the failure memory (nil: the wall clock); tests set it.
	Now func() time.Time
}

type failEntry struct {
	fp  string
	err error
	at  time.Time
}

func (s *MemorySnapshotStore) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// LoadFailure returns the error a workspace's last failed read gave, while it is fresh and the fingerprint is the same.
// A failure stamped after now (the clock was set back) has no known age, so it is not remembered, as on disk.
func (s *MemorySnapshotStore) LoadFailure(dir, fp string) (error, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.fails[dir]; ok && e.fp == fp {
		if age := s.now().Sub(e.at); age >= 0 && age < FailureMemoTTL {
			return e.err, true
		}
	}
	return nil, false
}

// FailedLast reports whether the last read of dir failed with its folder in the state folder.
func (s *MemorySnapshotStore) FailedLast(dir, folder string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.fails[dir]
	return ok && failedIn(e.fp, folder)
}

// SaveFailure remembers that reading dir at fp failed with err.
func (s *MemorySnapshotStore) SaveFailure(dir, fp string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fails == nil {
		s.fails = map[string]failEntry{}
	}
	s.fails[dir] = failEntry{fp, err, s.now()}
}

// all is every kept snapshot with its folder.
func (s *MemorySnapshotStore) all() []keptSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]keptSnapshot, 0, len(s.m))
	for d, e := range s.m {
		out = append(out, keptSnapshot{d, e.snap})
	}
	return out
}

type keptSnapshot struct {
	dir  string
	snap TaskSnapshot
}

// LastGood is the merged snapshot of every workspace's last kept read, taken from mem and then from disk (for
// the folders mem does not have), with no process run and no fingerprint checked. It is what a client paints
// first while the real read runs, so it can be out of date. A folder that a keep refuses is left out: it was
// excluded or removed since it was read. ok is false when nothing is kept.
func LastGood(mem *MemorySnapshotStore, disk SnapshotStore, keep ...func(dir string) bool) (TaskSnapshot, bool) {
	have := map[string]bool{}
	var reads []ProjectRead
	add := func(k keptSnapshot) {
		if have[k.dir] {
			return
		}
		have[k.dir] = true
		for _, f := range keep {
			if !f(k.dir) {
				return
			}
		}
		reads = append(reads, ProjectRead{Project: Project{Name: k.snap.Tracker, Dir: k.dir}, Snapshot: k.snap})
	}
	if mem != nil {
		for _, k := range mem.all() {
			add(k)
		}
	}
	if d, ok := disk.(DiskSnapshotStore); ok {
		for _, k := range d.all(have) {
			add(k)
		}
	}
	if len(reads) == 0 {
		return TaskSnapshot{}, false
	}
	sort.Slice(reads, func(i, j int) bool { return reads[i].Project.Dir < reads[j].Project.Dir })
	nameApart(reads)
	return MergeProjects(reads), true
}

// nameApart names reads (sorted by folder) as a scan of all of them would when two were kept under one name, by runs
// that each saw only one of the two: with the same name their task ids would be the same as well.
func nameApart(reads []ProjectRead) {
	seen := map[string]bool{}
	clash := false
	ps := make([]Project, len(reads))
	for i, r := range reads {
		clash = clash || seen[r.Project.Name]
		seen[r.Project.Name] = true
		ps[i] = r.Project
	}
	if !clash {
		return
	}
	for i, p := range nameProjects(ps) {
		reads[i].Project = p
	}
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
	delete(s.fails, dir) // it was read: whatever failed before is over
	delete(s.fails, dir+countsSlot)
}

// Rename keeps dir's snapshot under another tracker name.
func (s *MemorySnapshotStore) Rename(dir, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.m[dir]; ok {
		e.snap.Tracker = name
		s.m[dir] = e
	}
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
	for d := range s.fails {
		if !k[strings.TrimSuffix(d, countsSlot)] {
			delete(s.fails, d)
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

func (l layeredStore) FailedLast(dir, folder string) bool {
	if fm, ok := l.mem.(failureMemo); ok && fm.FailedLast(dir, folder) {
		return true
	}
	fm, ok := l.disk.(failureMemo)
	return ok && fm.FailedLast(dir, folder)
}

func (l layeredStore) LoadFailure(dir, fp string) (error, bool) {
	if fm, ok := l.mem.(failureMemo); ok {
		if err, ok := fm.LoadFailure(dir, fp); ok {
			return err, true
		}
	}
	if fm, ok := l.disk.(failureMemo); ok {
		return fm.LoadFailure(dir, fp)
	}
	return nil, false
}

func (l layeredStore) Rename(dir, name string) {
	if r, ok := l.mem.(renamer); ok {
		r.Rename(dir, name)
	}
}

func (l layeredStore) SaveFailure(dir, fp string, err error) {
	if fm, ok := l.mem.(failureMemo); ok {
		fm.SaveFailure(dir, fp, err)
	}
	if fm, ok := l.disk.(failureMemo); ok {
		fm.SaveFailure(dir, fp, err)
	}
}

func (l layeredStore) LoadDiscovery(key string) (ProjectDiscovery, bool) {
	if dm, ok := l.disk.(discoveryMemo); ok {
		return dm.LoadDiscovery(key)
	}
	return ProjectDiscovery{}, false
}

func (l layeredStore) SaveDiscovery(key string, d ProjectDiscovery) {
	if dm, ok := l.disk.(discoveryMemo); ok {
		dm.SaveDiscovery(key, d)
	}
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
	Version string // the build: the failure and discovery memos are not trusted across builds (snapshots are, see snapFileVersion)
	// Now is the clock of the failure and discovery memos (nil: the wall clock); tests set it.
	Now func() time.Time
	// FailureTTL is how long a failed read is trusted (0: DiskFailureTTL). A process that stays up and keeps
	// refreshing sets FailureMemoTTL, so a project that failed once is tried again soon.
	FailureTTL time.Duration
	// Slim answers with snapshots without their free text (TaskSnapshot.Slim), which is then not even read from disk.
	// What is saved is always the whole.
	Slim bool
}

// SlimReads is store for a reader that shows no free text: its disk copies come back slim (see DiskSnapshotStore.Slim).
// A store that is not the disk one is returned as it is.
func SlimReads(store SnapshotStore) SnapshotStore {
	if d, ok := store.(DiskSnapshotStore); ok {
		d.Slim = true
		return d
	}
	return store
}

// RetrySoon is store for a process that stays up: a failed read kept on disk is trusted only as long as one kept in
// memory (FailureMemoTTL). A store that is not the disk one is returned as it is.
func RetrySoon(store SnapshotStore) SnapshotStore {
	if d, ok := store.(DiskSnapshotStore); ok {
		d.FailureTTL = FailureMemoTTL
		return d
	}
	return store
}

func (s DiskSnapshotStore) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// DiskFailureTTL is how long a failed read is remembered on disk: a command line is a new process every time,
// so without this each `doctor` or `status` runs the tracker tool again for every broken workspace. The memo
// also ends when the folder's FolderFingerprint moves.
const DiskFailureTTL = 10 * time.Minute

// DiscoveryTTL is how long a scan of the roots is reused by the next command.
const DiscoveryTTL = 60 * time.Second

type failFile struct {
	V     int    `json:"v"`
	Build string `json:"build"`
	Dir   string `json:"dir"`
	FP    string `json:"fp"`
	Err   string `json:"err"`
	At    int64  `json:"at"` // unix nanoseconds
}

func (s DiskSnapshotStore) failPath(dir string) string {
	return strings.TrimSuffix(s.path(dir), snapExt) + ".fail"
}

// FailedLast reports whether the last read of dir failed with its folder in the state folder: Save removes the file.
func (s DiskSnapshotStore) FailedLast(dir, folder string) bool {
	f, ok := s.failure(dir)
	return ok && failedIn(f.FP, folder)
}

// LoadFailure returns the error dir's last failed read gave while it is fresh and the folder is unchanged.
func (s DiskSnapshotStore) LoadFailure(dir, fp string) (error, bool) {
	f, ok := s.failure(dir)
	if !ok || f.FP != fp {
		return nil, false
	}
	ttl := s.FailureTTL
	if ttl <= 0 {
		ttl = DiskFailureTTL
	}
	if age := s.now().Sub(time.Unix(0, f.At)); age < 0 || age >= ttl {
		return nil, false
	}
	return errors.New(f.Err), true
}

// failure is the failed read kept for dir, however old.
func (s DiskSnapshotStore) failure(dir string) (failFile, bool) {
	if s.Dir == "" {
		return failFile{}, false
	}
	b, err := os.ReadFile(s.failPath(dir))
	var f failFile
	if err != nil || len(b) > 64<<10 || json.Unmarshal(b, &f) != nil || f.V != snapFileVersion || f.Build != s.Version || f.Dir != dir {
		return failFile{}, false
	}
	return f, true
}

// SaveFailure remembers that reading dir at fp failed with err.
func (s DiskSnapshotStore) SaveFailure(dir, fp string, err error) {
	if s.Dir == "" || err == nil || os.MkdirAll(s.Dir, 0o700) != nil {
		return
	}
	b, merr := json.Marshal(failFile{V: snapFileVersion, Build: s.Version, Dir: dir, FP: fp, Err: err.Error(), At: s.now().UnixNano()})
	if merr == nil {
		_ = writeAtomic(s.failPath(dir), b, 0o600)
	}
}

// discoveryMemo is an optional part of a SnapshotStore: it keeps the last scan of the roots for DiscoveryTTL.
type discoveryMemo interface {
	LoadDiscovery(key string) (ProjectDiscovery, bool)
	SaveDiscovery(key string, d ProjectDiscovery)
}

type discoveryFile struct {
	V     int              `json:"v"`
	Build string           `json:"build"`
	Key   string           `json:"key"`
	At    int64            `json:"at"`
	Disc  ProjectDiscovery `json:"disc"`
}

func (s DiskSnapshotStore) discoveryPath() string { return filepath.Join(s.Dir, "discovery.json") }

func (s DiskSnapshotStore) LoadDiscovery(key string) (ProjectDiscovery, bool) {
	if s.Dir == "" {
		return ProjectDiscovery{}, false
	}
	b, err := os.ReadFile(s.discoveryPath())
	var f discoveryFile
	if err != nil || len(b) > 8<<20 || json.Unmarshal(b, &f) != nil || f.V != snapFileVersion || f.Build != s.Version || f.Key != key {
		return ProjectDiscovery{}, false
	}
	if age := s.now().Sub(time.Unix(0, f.At)); age < 0 || age >= DiscoveryTTL {
		return ProjectDiscovery{}, false
	}
	return f.Disc, true
}

func (s DiskSnapshotStore) SaveDiscovery(key string, d ProjectDiscovery) {
	if s.Dir == "" || os.MkdirAll(s.Dir, 0o700) != nil {
		return
	}
	if b, err := json.Marshal(discoveryFile{V: snapFileVersion, Build: s.Version, Key: key, At: s.now().UnixNano(), Disc: d}); err == nil && len(b) <= 8<<20 {
		_ = writeAtomic(s.discoveryPath(), b, 0o600)
	}
}

// DiscoverProjectsCached is DiscoverProjects through the store's discovery memo (a store without one, or nil,
// scans every time): a command line is a new process, so the scan of the last 60 seconds is reused from disk.
func DiscoverProjectsCached(store SnapshotStore, roots, extra []string) ProjectDiscovery {
	dm, ok := store.(discoveryMemo)
	if !ok {
		return DiscoverProjects(roots, extra)
	}
	key := strings.Join(roots, "\x00") + "\x01" + strings.Join(extra, "\x00")
	if d, ok := dm.LoadDiscovery(key); ok {
		return d
	}
	d := DiscoverProjects(roots, extra)
	dm.SaveDiscovery(key, d)
	return d
}

const (
	// snapFileVersion is the schema of the files this store writes (snapcodec.go, the shape of TaskSnapshot and what
	// reading a tracker makes of it). Bump it only when that changes: a snapshot is kept under the tracker's change
	// fingerprint, so a new build of abacus reuses it, and a file of another schema is ignored and rewritten.
	// The failure and discovery memos are short lived and stay tied to the build.
	snapFileVersion = 3
	maxSnapFile     = 32 << 20 // a bigger snapshot is not kept: reading it back would cost about what the tracker read does
	snapExt         = ".snap"
)

// snapNameLen is the length of a kept file's name: 20 hex digits and an extension of five.
const snapNameLen = 25

func (s DiskSnapshotStore) path(dir string) string {
	h := sha256.Sum256([]byte(dir))
	return filepath.Join(s.Dir, hex.EncodeToString(h[:10])+snapExt)
}

func (s DiskSnapshotStore) Load(dir, fp string) (TaskSnapshot, bool) {
	if s.Dir == "" || fp == "" {
		return TaskSnapshot{}, false
	}
	file, size, err := openSnapFile(s.path(dir))
	if err != nil {
		return TaskSnapshot{}, false
	}
	defer file.Close()
	want := snapHeader(dir, fp)
	head := make([]byte, len(want))
	if _, err := io.ReadFull(file, head); err != nil || !bytes.Equal(head, want) { // the usual miss: the tracker changed since
		return TaskSnapshot{}, false
	}
	snap, err := readSnapshotBody(file, want, size-int64(len(want)), s.Slim)
	return snap, err == nil
}

// openSnapFile opens a kept file, which is a regular one of at most maxSnapFile bytes, and tells its size.
func openSnapFile(p string) (*os.File, int64, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, 0, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxSnapFile {
		return nil, 0, errSnapDamaged
	}
	f, err := os.Open(p)
	return f, fi.Size(), err
}

// readKept is the snapshot in the file p, whatever its fingerprint, and the folder it is of.
func (s DiskSnapshotStore) readKept(p string) (keptSnapshot, error) {
	f, size, err := openSnapFile(p)
	if err != nil {
		return keptSnapshot{}, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, maxSnapHeader)
	h, head, err := readSnapHeader(r)
	if err != nil {
		return keptSnapshot{}, err
	}
	if s.path(h.Dir) != p {
		return keptSnapshot{}, errSnapDamaged
	}
	snap, err := readSnapshotBody(r, head, size-int64(len(head)), s.Slim)
	return keptSnapshot{h.Dir, snap}, err
}

// all is every readable file of this build, whatever its fingerprint, for LastGood. The files of the
// directories in skip are not read: a client asks while a first read is in flight, and by then most of the
// files are also in memory, so decoding them again each time was most of the cost of the answer. The rest are
// read side by side: this is what a new process does before it can show anything.
func (s DiskSnapshotStore) all(skip map[string]bool) []keptSnapshot {
	if s.Dir == "" {
		return nil
	}
	skipFile := make(map[string]bool, len(skip))
	for d := range skip {
		skipFile[s.path(d)] = true
	}
	ents, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil
	}
	var files []string
	for _, e := range ents {
		n := e.Name()
		if p := filepath.Join(s.Dir, n); e.Type().IsRegular() && len(n) == snapNameLen && filepath.Ext(n) == snapExt && !skipFile[p] {
			files = append(files, p)
		}
	}
	reads := make([]*keptSnapshot, len(files))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(len(files), runtime.GOMAXPROCS(0), maxKeptReaders) {
		wg.Go(func() {
			for i := next.Add(1) - 1; i < int64(len(files)); i = next.Add(1) - 1 {
				if k, err := s.readKept(files[i]); err == nil {
					reads[i] = &k
				}
			}
		})
	}
	wg.Wait()
	out := make([]keptSnapshot, 0, len(files))
	for _, k := range reads {
		if k != nil {
			out = append(out, *k)
		}
	}
	return out
}

// maxKeptReaders bounds the files read at once for a first paint.
const maxKeptReaders = 8

func (s DiskSnapshotStore) Save(dir, fp string, snap TaskSnapshot) {
	if s.Dir == "" {
		return
	}
	// It was read, so whatever failed before is over, also when the snapshot itself cannot be kept.
	_ = os.Remove(s.failPath(dir))
	_ = os.Remove(s.failPath(dir + countsSlot))
	if fp == "" {
		return
	}
	b := encodeSnapshot(dir, fp, snap)
	if b == nil || os.MkdirAll(s.Dir, 0o700) != nil {
		return
	}
	// Not synced: a file a power cut left short or blank fails its length or checksum and is read again, and waiting
	// for the disk was most of the cost of keeping a small tracker.
	_ = replaceFile(s.path(dir), b, 0o600, false)
}

// staleTempAge is how old a writeAtomic temp file (.tmp-*) is before Prune takes it for the leftover of a
// process that died mid-save; a live save renames or removes its temp within moments.
const staleTempAge = time.Hour

// Prune removes the files of workspaces that are not in keep, for a scan that finished, the .json files builds
// before schema 3 kept (nothing reads them any more), and the temp files a killed save left behind. It leaves anything that is not one of its own files alone.
func (s DiskSnapshotStore) Prune(keep []string) {
	if s.Dir == "" {
		return
	}
	want := make(map[string]bool, len(keep))
	for _, d := range keep {
		want[filepath.Base(s.path(d))] = true
		want[filepath.Base(s.failPath(d))] = true
		want[filepath.Base(s.failPath(d+countsSlot))] = true
	}
	ents, err := os.ReadDir(s.Dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		n := e.Name()
		if e.Type().IsRegular() && len(n) == snapNameLen && (filepath.Ext(n) == snapExt || filepath.Ext(n) == ".fail" || filepath.Ext(n) == ".json") && !want[n] {
			_ = os.Remove(filepath.Join(s.Dir, n))
		}
		if e.Type().IsRegular() && strings.HasPrefix(n, ".tmp-") {
			if fi, err := e.Info(); err == nil && s.now().Sub(fi.ModTime()) > staleTempAge {
				_ = os.Remove(filepath.Join(s.Dir, n))
			}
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
