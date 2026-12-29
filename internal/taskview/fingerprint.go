package taskview

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"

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

// IssueHash is a digest of everything the snapshot holds about one issue, so two reads of an
// unchanged issue hash alike and any edited field (including a comment or a dependency) does not.
func IssueHash(i core.TaskIssue) string {
	deps := slices.Clone(i.Deps)
	slices.SortFunc(deps, func(a, b core.TaskDep) int {
		return strings.Compare(a.Type+"\x00"+a.DependsOn, b.Type+"\x00"+b.DependsOn)
	})
	labels := slices.Clone(i.Labels)
	slices.Sort(labels)
	i.Labels, i.Deps = labels, deps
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
		case !reflect.DeepEqual(prev, i) && IssueHash(*prev) != IssueHash(*i):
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
