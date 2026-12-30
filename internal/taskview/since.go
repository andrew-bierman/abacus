package taskview

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// RowState is what a client was last told about the tracker, kept small: one digest per task of everything it
// shows (the stored issue and the row derived from it, so a task freed by a closed blocker counts as changed,
// not only a task that was edited). It lets a later read say which rows differ without keeping the snapshot.
type RowState struct {
	hashes map[string]string
	ident  string // a digest of which tracker this is (its project directory): a state of one is never compared with another's
	dup    bool   // the snapshot held an id twice: by-id digests would hide a change, so no delta is made from it
}

// Ident is the tracker identity of the state; equal only for states of the same tracker.
func (s RowState) Ident() string { return s.ident }

// Duplicates reports a snapshot with a repeated task id (a state that cannot be compared by id).
func (s RowState) Duplicates() bool { return s.dup }

// State is the state of this view.
func (v *View) State() RowState {
	sums := v.rowDigests()
	h := make(map[string]string, len(v.rows))
	dup := false
	for i, r := range v.rows {
		if _, seen := h[r.ID]; seen {
			dup = true
		}
		h[r.ID] = sums[i]
	}
	who := v.snap.Root
	if who == "" {
		who = v.snap.Tracker
	}
	id := sha256.Sum256([]byte(who))
	return RowState{h, hex.EncodeToString(id[:6]), dup}
}

// parallelRows is the row count from which the digests are computed on several cores: below it the
// goroutine start-up costs more than it saves.
const parallelRows = 512

// rowDigest is the state digest of row i: the stored issue's hash and the displayed row's.
func (v *View) rowDigest(i int) string {
	row := v.rows[i].TaskRow
	row.Age = "" // the age moves with the clock, not with the task
	b, _ := json.Marshal(row)
	sum := sha256.Sum256(b)
	return IssueHash(v.snap.Issues[i]) + hex.EncodeToString(sum[:6])
}

// rowDigests is rowDigest of every row. Each is independent and the hashing (a JSON encode and a
// SHA-256 per task) is the whole cost of State, so a large view is split over the available cores.
func (v *View) rowDigests() []string {
	n := len(v.rows)
	out := make([]string, n)
	workers := min(runtime.GOMAXPROCS(0), 8, n/parallelRows)
	if workers < 2 {
		for i := range out {
			out[i] = v.rowDigest(i)
		}
		return out
	}
	var wg sync.WaitGroup
	chunk := (n + workers - 1) / workers
	for lo := 0; lo < n; lo += chunk {
		hi := min(lo+chunk, n)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := lo; i < hi; i++ {
				out[i] = v.rowDigest(i)
			}
		}()
	}
	wg.Wait()
	return out
}

// Fingerprint is an opaque token of the state: equal tokens mean nothing shown differs.
func (s RowState) Fingerprint() string {
	lines := make([]string, 0, len(s.hashes)+1)
	lines = append(lines, "tracker\x00"+s.ident)
	for id, h := range s.hashes {
		lines = append(lines, id+"\x00"+h)
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:16])
}

// Since is the rows of this view that are new or differ from prev, sorted by id, and the ids in prev that are
// no longer here. now is v.State(), passed in so a caller that has it does not compute it twice.
func (v *View) Since(prev, now RowState) (changed []core.TaskRow, removed []string) {
	changed, removed = []core.TaskRow{}, []string{}
	for _, r := range v.rows {
		if h, had := prev.hashes[r.ID]; !had || h != now.hashes[r.ID] {
			changed = append(changed, r.TaskRow)
		}
	}
	for id := range prev.hashes {
		if _, still := now.hashes[id]; !still {
			removed = append(removed, id)
		}
	}
	slices.SortFunc(changed, func(a, b core.TaskRow) int { return strings.Compare(a.ID, b.ID) })
	slices.Sort(removed)
	return changed, removed
}

// KeepUnread is s with the tasks prev knew in projects (named as in a qualified id) that are missing from s: those
// projects could not be read this time, so their tasks are unknown, not gone. kept is how many were carried over.
func (s RowState) KeepUnread(prev RowState, projects []string) (out RowState, kept int) {
	if len(projects) == 0 {
		return s, 0
	}
	h := maps.Clone(s.hashes)
	for id, was := range prev.hashes {
		if _, here := h[id]; !here && slices.Contains(projects, ProjectOf(id)) {
			h[id] = was
			kept++
		}
	}
	return RowState{h, s.ident, s.dup}, kept
}

// ProjectOf is the project a task of a merged snapshot is qualified with, "" for a bare id. Unlike
// core.SplitQualifiedID it does not ask that the rest be an id a write accepts: a tracker may hold any.
func ProjectOf(id string) string { return id[:max(0, strings.LastIndexByte(id, ':'))] }

// Moved is the ids whose row differs between two states, or that only one of them has, sorted.
func (s RowState) Moved(prev RowState) []string {
	var ids []string
	for id, h := range s.hashes {
		if was, had := prev.hashes[id]; !had || was != h {
			ids = append(ids, id)
		}
	}
	for id := range prev.hashes {
		if _, still := s.hashes[id]; !still {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// NextWake is when the clock alone next changes a row (the earliest deferral still ahead), zero when nothing waits.
func (v *View) NextWake() time.Time {
	var at time.Time
	parents := map[string]bool{} // a deferred parent holds its children back even when it is closed (deferredAbove)
	for _, above := range v.above {
		for _, p := range above {
			parents[p] = true
		}
	}
	for _, r := range v.rows {
		if (r.Status != "closed" || parents[r.ID]) && r.deferUntil.After(v.now) && (at.IsZero() || r.deferUntil.Before(at)) {
			at = r.deferUntil
		}
	}
	return at
}
