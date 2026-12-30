package taskview

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The live refresh asks two cheap questions before it pays for a full read: has the tracker's own
// fingerprint moved (Changed), and, once a new snapshot is in, which tasks differ from the last one
// (Diff). Both are pure.

// Changed reports whether a fingerprint read now means the tracker changed since the one kept from
// the last full read. An empty cur (no fingerprint could be read) never counts as a change: the
// caller falls back to its slow poll instead of reading on a guess. An empty prev (nothing read yet)
// is a change.
func Changed(prev, cur string) bool { return cur != "" && cur != prev }

// cmpNullPair matches strings.Compare(ak+"\x00"+av, bk+"\x00"+bv) with zero allocations.
func cmpNullPair(ak, av, bk, bv string) int {
	if ak == bk {
		return strings.Compare(av, bv)
	}
	na, nb := len(ak)+1+len(av), len(bk)+1+len(bv)
	n := min(na, nb)
	for i := 0; i < n; i++ {
		var ba, bb byte
		if i < len(ak) {
			ba = ak[i]
		} else if i > len(ak) {
			ba = av[i-len(ak)-1]
		}
		if i < len(bk) {
			bb = bk[i]
		} else if i > len(bk) {
			bb = bv[i-len(bk)-1]
		}
		if ba != bb {
			if ba < bb {
				return -1
			}
			return 1
		}
	}
	if na < nb {
		return -1
	}
	if na > nb {
		return 1
	}
	return 0
}

func cmpTaskDep(a, b core.TaskDep) int {
	return cmpNullPair(a.Type, a.DependsOn, b.Type, b.DependsOn)
}

// IssueHash is a digest of everything the snapshot holds about one issue, so two reads of an
// unchanged issue hash alike and any edited field (including a comment or a dependency) does not.
func IssueHash(i core.TaskIssue) string {
	if len(i.Deps) > 1 && !slices.IsSortedFunc(i.Deps, cmpTaskDep) {
		deps := slices.Clone(i.Deps)
		slices.SortFunc(deps, cmpTaskDep)
		i.Deps = deps
	}
	if len(i.Labels) > 1 && !slices.IsSorted(i.Labels) {
		labels := slices.Clone(i.Labels)
		slices.Sort(labels)
		i.Labels = labels
	}
	b, _ := json.Marshal(i)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

// IssueHashes is IssueHash of every issue, in order. Each is independent, so a large list is hashed on several cores.
func IssueHashes(issues []core.TaskIssue) []string {
	n := len(issues)
	out := make([]string, n)
	workers := min(runtime.GOMAXPROCS(0), 8, n/parallelRows)
	if workers < 2 {
		for i := range issues {
			out[i] = IssueHash(issues[i])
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
				out[i] = IssueHash(issues[i])
			}
		}()
	}
	wg.Wait()
	return out
}

// Change is what differs between two snapshots of one tracker.
type Change struct {
	Added, Removed, Changed []string // task ids, sorted
	// Newest is the added or changed task with the latest update time (ties: the smaller id): where
	// `F` takes the cursor. Empty when nothing was added or changed.
	Newest string
}

// Empty is whether the two snapshots held the same tasks.
func (c Change) Empty() bool { return len(c.Added)+len(c.Removed)+len(c.Changed) == 0 }

// Touched is the ids that exist in the new snapshot and differ from the old.
func (c Change) Touched() []string { return append(slices.Clone(c.Added), c.Changed...) }

func timeJSONEqual(a, b time.Time) bool {
	return a.Equal(b) && a.Location() == b.Location()
}

// taskIssueEqual is a reflection-free sound equality check matching every field serialized by IssueHash.
// Returning false conservatively falls back to IssueHash comparison.
func taskIssueEqual(a, b *core.TaskIssue) bool {
	if a.ID != b.ID ||
		a.Title != b.Title ||
		a.Status != b.Status ||
		a.Priority != b.Priority ||
		a.Type != b.Type ||
		a.Assignee != b.Assignee ||
		a.Workspace != b.Workspace ||
		a.CloseReason != b.CloseReason ||
		a.HasDescription != b.HasDescription ||
		a.CommentCount != b.CommentCount ||
		a.ReportedDeps != b.ReportedDeps ||
		a.ReportedComments != b.ReportedComments ||
		a.HasReportedDeps != b.HasReportedDeps ||
		a.Description != b.Description ||
		a.Design != b.Design ||
		a.Notes != b.Notes ||
		a.Acceptance != b.Acceptance ||
		!timeJSONEqual(a.UpdatedAt, b.UpdatedAt) ||
		!timeJSONEqual(a.CreatedAt, b.CreatedAt) ||
		!timeJSONEqual(a.ClosedAt, b.ClosedAt) ||
		!timeJSONEqual(a.DeferUntil, b.DeferUntil) {
		return false
	}
	if (a.Labels == nil) != (b.Labels == nil) || !slices.Equal(a.Labels, b.Labels) {
		return false
	}
	if (a.Deps == nil) != (b.Deps == nil) || !slices.Equal(a.Deps, b.Deps) {
		return false
	}
	if (a.Comments == nil) != (b.Comments == nil) || len(a.Comments) != len(b.Comments) {
		return false
	}
	for i := range a.Comments {
		ca, cb := &a.Comments[i], &b.Comments[i]
		if ca.Author != cb.Author || ca.Text != cb.Text || !timeJSONEqual(ca.CreatedAt, cb.CreatedAt) {
			return false
		}
	}
	return true
}

// Diff compares two snapshots by issue id and content. The hash decides, but an issue read again unchanged is
// deeply equal to itself, and on a refresh nearly all are: only the others are hashed.
func Diff(old, cur core.TaskSnapshot) Change {
	was := make(map[string]*core.TaskIssue, len(old.Issues))
	for i := range old.Issues {
		was[old.Issues[i].ID] = &old.Issues[i]
	}
	var c Change
	var newest core.TaskIssue
	seen := make(map[string]bool, len(cur.Issues))
	for n := range cur.Issues {
		i := &cur.Issues[n]
		seen[i.ID] = true
		prev, existed := was[i.ID]
		switch {
		case !existed:
			c.Added = append(c.Added, i.ID)
		case !taskIssueEqual(prev, i) && IssueHash(*prev) != IssueHash(*i):
			c.Changed = append(c.Changed, i.ID)
		default:
			continue
		}
		if newest.ID == "" || i.UpdatedAt.After(newest.UpdatedAt) || (i.UpdatedAt.Equal(newest.UpdatedAt) && i.ID < newest.ID) {
			newest = *i
		}
	}
	for id := range was {
		if !seen[id] {
			c.Removed = append(c.Removed, id)
		}
	}
	slices.Sort(c.Added)
	slices.Sort(c.Changed)
	slices.Sort(c.Removed)
	c.Newest = newest.ID
	return c
}
