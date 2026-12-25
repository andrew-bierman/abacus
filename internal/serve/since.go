package serve

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// maxSinceStates is how many states tasks.since remembers (one per fingerprint it handed out, the oldest
// forgotten first): a client that names an older fingerprint is told "full" and refetches.
const maxSinceStates = 8

// sinceEntry is one remembered state, with what an "unchanged" answer needs without reading the tracker.
type sinceEntry struct {
	st      taskview.RowState
	bare    bool   // st was not kept (too many tasks, or an id twice): this can only say "unchanged"
	cheap   string // the tracker's own change fingerprint when the state was read ("" when it has none or moved while reading)
	total   int
	tracker string
	readAt  string
	wake    time.Time // when the clock alone changes a row (a deferral ends): the state is not "unchanged" past it
}

type sinceStore struct {
	mu    sync.Mutex
	order []string
	by    map[string]sinceEntry
}

func (s *sinceStore) get(fp string) (sinceEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.by[fp]
	return e, ok
}

func (s *sinceStore) put(fp string, e sinceEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.by[fp]; ok {
		// The same rows, read again: the state is already kept. What is renewed is the tracker's own fingerprint
		// they were read at; kept stale, it would never match again and every later call would read the tracker whole.
		if e.cheap != "" {
			old.cheap, old.readAt, old.wake = e.cheap, e.readAt, e.wake
			s.by[fp] = old
		}
		// handed out again, so it is the newest: the tracker is back at an earlier state and the client holds it
		s.order = append(slices.DeleteFunc(s.order, func(o string) bool { return o == fp }), fp)
		return
	}
	if s.by == nil {
		s.by = map[string]sinceEntry{}
	}
	s.by[fp] = e
	s.order = append(s.order, fp)
	for len(s.order) > maxSinceStates {
		delete(s.by, s.order[0])
		s.order = s.order[1:]
	}
}

// cheapFingerprint is the tracker's own change check, or that of every project when they are shown together; ""
// when there is none or it could not be read now.
func cheapFingerprint(ctx context.Context, pr core.Providers, timeout time.Duration) string {
	if pr.Fingerprint == nil {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	fp, err := pr.Fingerprint.Fingerprint(cctx)
	if pf, ok := pr.Fingerprint.(projectsFingerprinter); ok && errors.Is(err, core.ErrNoFingerprint) {
		fp, err = pf.ProjectsFingerprint(cctx)
		if fp != "" {
			fp = "projects\x00" + fp // never equal to one tracker's
		}
	}
	if err != nil {
		return ""
	}
	return fp
}

// tasksSince answers which task rows changed since a fingerprint this server handed out. When the tracker's
// own cheap fingerprint says nothing was written since that state was read, the answer is "unchanged" without
// reading the tracker at all. Otherwise the tracker is read whole (under the request's deadline, as tasks.list
// reads it) and compared with the state kept under that fingerprint. The answer is "full", with every row from
// the same snapshot, when the fingerprint is empty, unknown or forgotten, when it came from another tracker,
// when the snapshot holds a task id twice (a by-id comparison would hide a change), and for a tracker with more
// than maxWatchTasks tasks (too many to keep and compare by task, the watcher's own bound; the size is only
// known once it is read). The rows of an over-cap or duplicate-id snapshot are not kept, only its token and cheap
// fingerprint, so it can still be "unchanged".
func (e *Engine) tasksSince(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		Fingerprint string `json:"fingerprint"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	pr := core.ResolveProviders(e.entries(ctx, core.DomainTasks))
	if pr.Source == nil {
		return nil, failErr(core.CodeNotConnected, "tasks: not connected. %s", core.HowToConnectFor(core.DomainTasks))
	}
	cheap := cheapFingerprint(ctx, pr, e.cfg.PollSlow)
	prev, known := e.since.get(p.Fingerprint)
	if known && cheap != "" && prev.cheap == cheap && (prev.wake.IsZero() || e.cfg.Now().Before(prev.wake)) {
		return core.TasksSince{Kind: core.SinceDelta, Fingerprint: p.Fingerprint, Rows: []core.TaskRow{}, Removed: []string{}, Total: prev.total, Tracker: prev.tracker, ReadAt: prev.readAt}, nil
	}
	snap, err := pr.Source.Snapshot(ctx)
	if err != nil {
		return nil, fromErr(err)
	}
	e.tasks.Store(int64(len(snap.Issues)))
	if cheap != "" && cheapFingerprint(ctx, pr, e.cfg.PollSlow) != cheap {
		cheap = "" // it moved while it was read: the state cannot be tied to that fingerprint
	}
	if len(snap.Unread) > 0 {
		cheap = "" // a project that could not be read can come back with no fingerprint moving
	}
	rep := core.TasksSince{Kind: core.SinceFull, Total: len(snap.Issues), Tracker: snap.Tracker}
	if !snap.ReadAt.IsZero() {
		rep.ReadAt = snap.ReadAt.UTC().Format(time.RFC3339)
	}
	v := taskview.Build(snap, e.cfg.Now())
	now := v.State()
	if ctx.Err() == nil {
		e.unread.set(snap.Unread)
	}
	fits := len(snap.Issues) <= maxWatchTasks && !now.Duplicates()
	delta := fits && known && !prev.bare && prev.st.Ident() == now.Ident()
	if delta {
		// a project that could not be read this time has not lost its tasks: the client keeps the rows it has
		var kept int
		now, kept = now.KeepUnread(prev.st, snap.Unread)
		rep.Total += kept
	}
	rep.Fingerprint = now.Fingerprint()
	var base taskview.RowState // empty: every row is new
	if fits {
		if delta {
			rep.Kind, base = core.SinceDelta, prev.st
		}
		e.since.put(rep.Fingerprint, sinceEntry{now, false, cheap, rep.Total, rep.Tracker, rep.ReadAt, v.NextWake()})
	} else if cheap != "" {
		e.since.put(rep.Fingerprint, sinceEntry{taskview.RowState{}, true, cheap, rep.Total, rep.Tracker, rep.ReadAt, v.NextWake()})
	}
	rep.Rows, rep.Removed = v.Since(base, now)
	return rep, nil
}
