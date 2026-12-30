package bd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// History reads one task's event log (`bd --readonly history ID --events --json --limit=N`), newest
// first, at most limit events (the report says when there were more). It is a read of the tracker's
// own history; a comment is not an event in bd 1.3.4, so a comment alone does not appear.
func (m *Module) History(ctx context.Context, id string, limit int) (core.TaskHistoryReport, error) {
	if !core.TaskIDRE.MatchString(id) {
		return core.TaskHistoryReport{}, fmt.Errorf("invalid issue id %q", id)
	}
	if limit < 1 || limit > core.HistoryMaxLimit {
		limit = core.HistoryDefaultLimit
	}
	// One more than asked for, so "there is more" is known without a second read.
	out, errOut, exit, err := m.readSplit(ctx, m.TrackerDir(), []string{"--readonly", "history", id, "--events", "--json", fmt.Sprintf("--limit=%d", limit+1)})
	switch {
	case errors.Is(err, core.ErrTimedOut):
		return core.TaskHistoryReport{}, fmt.Errorf("bd history timed out: %w", core.ErrTimedOut)
	case errors.Is(err, core.ErrCanceled): // typed, as a timeout is
		return core.TaskHistoryReport{}, fmt.Errorf("bd history could not run: %w", err)
	case err != nil:
		return core.TaskHistoryReport{}, fmt.Errorf("bd history could not run: %s", core.Sanitize(err.Error()))
	case exit != 0:
		return core.TaskHistoryReport{}, readFailed("bd history", out, errOut, exit, nil) // in bd's own words when it gave any
	}
	return taskview.ParseHistory(out, id, limit, time.Now())
}

var dbNameRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

var errGuardedLiveRead = fmt.Errorf("%w: nonblocking, no-follow Beads live-state reads are unavailable on this build: %w", core.ErrNoFingerprint, errors.ErrUnsupported)

// Fingerprint is a cheap change check that runs no process: the content of the embedded Dolt store's
// manifest, a file of about 150 bytes that bd rewrites on every write and never on a read (measured
// against bd 1.3.4, see testdata/README.md). Two equal fingerprints mean nothing was written between.
//
// core.ErrNoFingerprint says the tracker has no usable manifest or the build cannot guard the read.
// An unusable manifest may be absent, oversized, or something other than a regular file. core.ErrFingerprintFailed
// says only this read failed (I/O error, timeout). The read runs in its own goroutine and gives up when
// ctx does, so a hung filesystem cannot hold the caller past its deadline. The files are found through
// the tracker directory abacus was pointed at. A tracker with a .beads/redirect has no fingerprint: bd reads and
// writes the store it points to, and a manifest left here would say "unchanged" for ever.
func (m *Module) Fingerprint(ctx context.Context) (string, error) {
	return fingerprintOf(ctx, m.TrackerDir())
}

// ExactFingerprint is Fingerprint with the tracker's folder: the manifest names the content of the store (its root
// hashes), so the same one in the same folder is the same tasks. There is none where Snapshot would not read that
// tracker: a configured one that is gone, and the all-projects view, which keeps each project's read by itself.
func (m *Module) ExactFingerprint(ctx context.Context) (string, error) {
	if m.configMissing() != nil {
		return "", core.ErrNoFingerprint
	}
	dir := m.TrackerDir()
	fp, err := fingerprintOf(ctx, dir)
	if err != nil || fp == "" {
		return "", err
	}
	return core.TrackerRoot(dir) + "\x00" + fp, nil
}

func fingerprintOf(ctx context.Context, dir string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("%w: %w", core.ErrFingerprintFailed, err)
	}
	if !core.UnixSafeguardsAvailable {
		return "", errGuardedLiveRead
	}
	type result struct {
		fp  string
		err error
	}
	ch := make(chan result, 1)
	go func() {
		fp, err := fingerprint(dir)
		ch <- result{fp, err}
	}()
	select {
	case r := <-ch:
		return r.fp, r.err
	case <-ctx.Done():
		return "", fmt.Errorf("%w: %w", core.ErrFingerprintFailed, ctx.Err())
	}
}

func fingerprint(dir string) (string, error) {
	root := core.TrackerRoot(dir)
	if root == "" {
		return "", core.ErrNoFingerprint
	}
	if _, err := os.Lstat(filepath.Join(root, ".beads", "redirect")); err == nil {
		return "", core.ErrNoFingerprint
	}
	b, err := readSmall(filepath.Join(root, ".beads", "metadata.json"), 64<<10)
	if err != nil {
		return "", err
	}
	var meta struct {
		Mode string `json:"dolt_mode"`
		DB   string `json:"dolt_database"`
	}
	if json.Unmarshal(b, &meta) != nil || meta.Mode != "embedded" || !dbNameRE.MatchString(meta.DB) {
		return "", core.ErrNoFingerprint
	}
	man, err := readSmall(filepath.Join(root, ".beads", "embeddeddolt", meta.DB, ".dolt", "noms", "manifest"), 8<<10)
	if err != nil {
		return "", err
	}
	if len(man) == 0 {
		return "", core.ErrNoFingerprint
	}
	h := sha256.Sum256(man)
	return hex.EncodeToString(h[:8]), nil
}

// maxFingerprintWorkers caps simultaneous per-project manifest reads in ProjectsFingerprint.
const maxFingerprintWorkers = 8

// ProjectsFingerprint is the change check of the all-projects view, with no process run: it moves when any
// project's fingerprint moves or the list of projects does. core.ErrNoFingerprint says a tracker is selected,
// none was found, or one with a database has no cheap fingerprint (server mode), so only a read can tell.
func (m *Module) ProjectsFingerprint(ctx context.Context) (string, error) {
	if !m.noTracker() {
		return "", core.ErrNoFingerprint
	}
	projects := m.Found().Projects
	if len(projects) == 0 {
		return "", core.ErrNoFingerprint
	}
	readOne := func(c context.Context, p core.Project) (string, error) {
		fp, err := m.SourceFor(p).(projectSource).Fingerprint(c)
		if errors.Is(err, core.ErrNoFingerprint) && core.DiagnoseTracker(p.Dir, nil).NoDatabase() {
			fp, err = core.FolderFingerprint(p.Dir), nil // nothing to read until the folder changes
		}
		return fp, err
	}
	h := sha256.New()
	if len(projects) == 1 {
		fp, err := readOne(ctx, projects[0])
		if err != nil {
			return "", err
		}
		h.Write([]byte(projects[0].Dir + "\x00" + fp + "\x00"))
		return hex.EncodeToString(h.Sum(nil)[:8]), nil
	}
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	fps := make([]string, len(projects))
	errs := make([]error, len(projects))
	var next atomic.Int32
	workers := min(len(projects), maxFingerprintWorkers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= len(projects) {
					return
				}
				if workCtx.Err() != nil {
					return
				}
				fp, err := readOne(workCtx, projects[i])
				if err != nil {
					// Ignore synthetic cancellation caused by a sibling worker's fail-fast cancel().
					if ctx.Err() == nil && workCtx.Err() != nil && errors.Is(err, context.Canceled) {
						return
					}
					errs[i] = err
					cancel()
					return
				}
				fps[i] = fp
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("%w: %v", core.ErrFingerprintFailed, err)
	}
	for i, p := range projects {
		if errs[i] != nil {
			return "", errs[i]
		}
		h.Write([]byte(p.Dir + "\x00" + fps[i] + "\x00"))
	}
	return hex.EncodeToString(h.Sum(nil)[:8]), nil
}

// readSmall reads a regular file of at most max bytes and nothing else. The type is checked before
// the file is opened (a FIFO would block the open for ever), the file is opened without following a
// symlink and without blocking, and the type and size are checked again on the open descriptor.
func readSmall(path string, max int64) ([]byte, error) {
	if !core.UnixSafeguardsAvailable {
		return nil, errGuardedLiveRead
	}
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, core.ErrNoFingerprint
	case err != nil:
		return nil, fmt.Errorf("%w: %v", core.ErrFingerprintFailed, err)
	case !fi.Mode().IsRegular() || fi.Size() > max:
		return nil, core.ErrNoFingerprint
	}
	f, err := openLiveState(path)
	switch {
	case errors.Is(err, os.ErrNotExist) || isSymlinkRefusal(err):
		return nil, core.ErrNoFingerprint
	case err != nil:
		return nil, fmt.Errorf("%w: %v", core.ErrFingerprintFailed, err)
	}
	defer f.Close()
	fi, err = f.Stat()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", core.ErrFingerprintFailed, err)
	}
	if !fi.Mode().IsRegular() || fi.Size() > max {
		return nil, core.ErrNoFingerprint
	}
	if fi.Size() == 0 {
		b, err := io.ReadAll(io.LimitReader(f, max))
		if err != nil {
			return nil, fmt.Errorf("%w: %v", core.ErrFingerprintFailed, err)
		}
		return b, nil
	}
	buf := make([]byte, min(fi.Size()+1, max))
	total := 0
	for total < len(buf) {
		k, rerr := f.Read(buf[total:])
		total += k
		if rerr == io.EOF {
			return buf[:total], nil
		}
		if rerr != nil {
			return nil, fmt.Errorf("%w: %v", core.ErrFingerprintFailed, rerr)
		}
	}
	if int64(total) < max {
		rest, rerr := io.ReadAll(io.LimitReader(f, max-int64(total)))
		if rerr != nil {
			return nil, fmt.Errorf("%w: %v", core.ErrFingerprintFailed, rerr)
		}
		if len(rest) > 0 {
			buf = append(buf[:total], rest...)
			return buf, nil
		}
	}
	return buf[:total], nil
}

// SetTrackerDir re-points every module that shares the tracker reference at dir. Core has already
// validated and confirmed the switch; this only refuses a module that was built without a shared
// reference, and a directory that is not a tracker.
func (m *Module) SetTrackerDir(dir string) error {
	if m.o.Ref == nil {
		return errors.New("this session cannot switch tracker")
	}
	if _, err := core.ValidateTrackerDir(dir); err != nil {
		return err
	}
	m.o.Ref.Set(dir)
	return nil
}
