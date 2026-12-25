package taskview

import (
	"fmt"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
)

// row is a TaskRow with the values sorting and filtering need.
type row struct {
	core.TaskRow
	created, updated, deferUntil time.Time
	hasDesc                      bool
}

// View is one snapshot with everything derived from it. Build once per snapshot; List and Detail
// are cheap and pure after that.
type View struct {
	snap   core.TaskSnapshot
	now    time.Time
	rows   []row
	byID   map[string]int
	blkBy  map[string][]string // blocking dependencies, unfinished or not, in snapshot order
	blks   map[string][]string // what each task blocks (all dependents)
	kids   map[string][]string
	parent map[string]string   // the parent a task is shown under: the first it names
	above  map[string][]string // every parent a task names; a hold on any of them reaches it
	open   []int               // unfinished blockers in the snapshot, by issue index
	heldBy map[string]string   // task -> the nearest ancestor held by an unfinished blocker
	ready  int
}

// blocking is whether a dependency type holds the dependent back. Verified against bd 1.3.4 (see
// testdata/README.md): blocks and conditional-blocks hold; waits-for, related, discovered-from and
// every other kind do not, and a blocker outside the tracker (external:project:capability) never
// holds.
func blocking(t string) bool { return t == "blocks" || t == "conditional-blocks" }

// maxDepth bounds the walk up parent-child links, so a cycle in them cannot hang a read.
const maxDepth = 64

// notWork are bd's own bookkeeping types, which bd ready never lists (ReadyWorkExcludeTypes in bd 1.3.4).
var notWork = map[string]bool{"gate": true, "molecule": true, "merge-request": true, "rig": true, "agent": true, "role": true, "message": true}

// Build derives blocked, ready, parents and children from the snapshot (KTD4), as bd ready does:
//
//   - a blocker is a blocking dependency whose target is in the snapshot and neither closed nor pinned
//   - a task is also held while an ancestor (through any of its parent-child links) is held by a blocker
//   - closed and pinned work is never held and never ready
//   - ready: stored status open, not held, not one of bd's bookkeeping types, and neither the task nor a direct
//     parent of it deferred into the future
//   - a parent is the target of a "parent-child" dependency; progress counts direct children
//
// A snapshot without dependency data (DepsUnknown) claims nothing is held or ready.
func Build(snap core.TaskSnapshot, now time.Time) *View {
	v := &View{snap: snap, now: now, byID: make(map[string]int, len(snap.Issues)), open: make([]int, len(snap.Issues)), rows: make([]row, 0, len(snap.Issues)), blkBy: map[string][]string{}, blks: map[string][]string{},
		kids: map[string][]string{}, parent: map[string]string{}, above: map[string][]string{}, heldBy: map[string]string{}}
	for i, it := range snap.Issues {
		v.byID[it.ID] = i
	}
	for i, it := range snap.Issues {
		if v.byID[it.ID] != i { // a duplicate id: only the record that is shown contributes links
			continue
		}
		for _, d := range it.Deps {
			switch {
			case blocking(d.Type):
				v.blkBy[it.ID] = append(v.blkBy[it.ID], d.DependsOn)
				v.blks[d.DependsOn] = append(v.blks[d.DependsOn], it.ID)
			case d.Type == "parent-child":
				v.above[it.ID] = append(v.above[it.ID], d.DependsOn)
				if _, ok := v.parent[it.ID]; !ok {
					v.parent[it.ID] = d.DependsOn
					v.kids[d.DependsOn] = append(v.kids[d.DependsOn], it.ID)
				}
			}
		}
	}
	// Counted once per task: every child of a task asks for its count, and an epic may have thousands of both.
	for id, by := range v.blkBy {
		n := 0
		for _, b := range by {
			if v.active(b) {
				n++
			}
		}
		v.open[v.byID[id]] = n
	}
	if !snap.DepsUnknown {
		for i := range snap.Issues {
			it := &snap.Issues[i]
			if !v.active(it.ID) {
				continue
			}
			if by := v.heldAbove(it.ID); by != "" {
				v.heldBy[it.ID] = by
			}
		}
	}
	for i := range snap.Issues {
		r := v.rowOf(&snap.Issues[i])
		if r.Ready {
			v.ready++
		}
		v.rows = append(v.rows, r)
	}
	return v
}

func (v *View) closed(id string) bool {
	i, ok := v.byID[id]
	return ok && v.snap.Issues[i].Status == "closed"
}

func (v *View) known(id string) bool { _, ok := v.byID[id]; return ok }

// active is whether id is in the snapshot and takes part in holding: closed work is finished, and a pinned task is a
// standing note that holds nothing and is never held.
func (v *View) active(id string) bool {
	i, ok := v.byID[id]
	return ok && v.snap.Issues[i].Status != "closed" && v.snap.Issues[i].Status != "pinned"
}

// heldAbove is the nearest ancestor of id with an unfinished blocker of its own, "" for none.
func (v *View) heldAbove(id string) string {
	level := v.above[id]
	var seen map[string]bool // only where a task has several parents: a single line of them is bounded by maxDepth
	for depth := 0; depth < maxDepth && len(level) > 0; depth++ {
		var next []string
		for _, p := range level {
			if !v.active(p) {
				continue
			}
			if v.openBlockers(p) > 0 {
				return p
			}
			if len(level) == 1 {
				next = v.above[p]
				break
			}
			if seen[p] {
				continue
			}
			if seen == nil {
				seen = map[string]bool{}
			}
			seen[p] = true
			next = append(next, v.above[p]...)
		}
		level = next
	}
	return ""
}

// deferredAbove is whether a direct parent of id is deferred into the future: bd ready leaves its children out, and
// only those, whatever the parent's status.
func (v *View) deferredAbove(id string) bool {
	for _, p := range v.above[id] {
		if i, ok := v.byID[p]; ok && v.snap.Issues[i].DeferUntil.After(v.now) {
			return true
		}
	}
	return false
}

// openBlockers counts the unfinished blockers of id that are in the snapshot.
func (v *View) openBlockers(id string) int {
	if i, ok := v.byID[id]; ok {
		return v.open[i]
	}
	return 0
}

func (v *View) rowOf(it *core.TaskIssue) row {
	open, dependents, held := 0, 0, ""
	if !v.snap.DepsUnknown {
		if v.active(it.ID) {
			open, held = v.openBlockers(it.ID), v.heldBy[it.ID]
		}
		for _, d := range v.blks[it.ID] {
			if !v.closed(d) {
				dependents++
			}
		}
	}
	blocked := open > 0 || held != ""
	deferred := it.DeferUntil.After(v.now) || v.deferredAbove(it.ID)
	r := core.TaskRow{
		ID: it.ID, Title: it.Title, Status: it.Status, Priority: it.Priority, Type: it.Type, Assignee: it.Assignee,
		Labels: it.Labels, CreatedAt: rfc(it.CreatedAt), UpdatedAt: rfc(it.UpdatedAt), DeferUntil: rfc(it.DeferUntil),
		Age: Age(it.CreatedAt, v.now), BlockedBy: open, Blocks: dependents, Blocked: blocked, HeldBy: held,
		Ready:  !v.snap.DepsUnknown && it.Status == "open" && !blocked && !deferred && !notWork[it.Type],
		Parent: v.parent[it.ID], Comments: max(len(it.Comments), it.CommentCount), Workspace: it.Workspace,
	}
	for _, k := range v.kids[it.ID] {
		r.ChildTotal++
		if v.closed(k) {
			r.ChildDone++
		}
	}
	return row{TaskRow: r, created: it.CreatedAt, updated: it.UpdatedAt, deferUntil: it.DeferUntil, hasDesc: it.HasDescription || strings.TrimSpace(it.Description) != ""}
}

func rfc(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// Age is a compact age: minutes under an hour, hours under a day, then days (under 100), months
// and years. A zero time or one in the future has no age.
func Age(t, now time.Time) string {
	if t.IsZero() || t.After(now) {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	case d < 100*24*time.Hour:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%dmo", int(d/(30*24*time.Hour)))
	}
	return fmt.Sprintf("%dy", int(d/(365*24*time.Hour)))
}

// Total and Ready are the counts of the whole tracker.
func (v *View) Total() int { return len(v.rows) }

func (v *View) Ready() int { return v.ready }

// Counts are the tracker's totals by stored status plus the derived ready count: what the strip,
// the list and the Insights summary all show, from the one snapshot. A closed or open status is
// bd's own; any other status (pinned, hooked) is in Total only.
func (v *View) Counts() core.TaskCounts {
	c := core.TaskCounts{Total: len(v.rows), Ready: v.ready}
	for _, r := range v.rows {
		switch r.Status {
		case "open":
			c.Open++
		case "in_progress":
			c.InProgress++
		case "blocked":
			c.Blocked++
		case "deferred":
			c.Deferred++
		case "closed":
			c.Closed++
		}
	}
	return c
}

// Doc makes a row searchable by the shared query grammar.
func (r *row) Field(name string) (query.Value, bool) {
	switch name {
	case "id":
		return query.Value{Strs: []string{r.ID}}, true
	case "title":
		return query.Value{Strs: []string{r.Title}}, true
	case "status":
		return query.Value{Strs: []string{r.Status}}, true
	case "who":
		return one(r.Assignee), true
	case "type":
		return one(r.Type), true
	case "workspace":
		return one(r.Workspace), true
	case "parent":
		return one(r.Parent), true
	case "label":
		return query.Value{Strs: r.Labels}, true
	case "priority":
		return query.Value{Num: r.Priority, HasNum: true}, true
	case "blocked":
		return boolValue(r.Blocked), true
	case "ready":
		return boolValue(r.Ready), true
	case "in":
		return query.Value{Strs: []string{"tasks"}}, true
	case "is":
		var s []string
		if r.Blocked {
			s = append(s, "blocked")
		}
		if r.Ready {
			s = append(s, "ready")
		}
		return query.Value{Strs: s}, true
	case "has":
		var s []string
		for _, h := range []struct {
			has  bool
			name string
		}{{r.Comments > 0, "comments"}, {r.hasDesc, "description"}, {len(r.Labels) > 0, "labels"}, {r.Parent != "", "parent"}, {r.ChildTotal > 0, "children"}, {r.Assignee != "", "assignee"}} {
			if h.has {
				s = append(s, h.name)
			}
		}
		return query.Value{Strs: s}, true
	case "updated":
		return query.Value{Time: r.updated, HasTime: !r.updated.IsZero()}, true
	case "created":
		return query.Value{Time: r.created, HasTime: !r.created.IsZero()}, true
	}
	return query.Value{}, false
}

func one(s string) query.Value {
	if s == "" {
		return query.Value{}
	}
	return query.Value{Strs: []string{s}}
}

func boolValue(b bool) query.Value { return query.Value{Bool: b, HasBool: true} }

// Text is what free words search: the id, the title and the labels.
func (r *row) Text() []string {
	return append(append(make([]string, 0, 2+len(r.Labels)), r.ID, r.Title), r.Labels...)
}
