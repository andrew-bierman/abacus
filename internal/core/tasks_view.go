package core

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"
)

// The Tasks workspace reads one snapshot of the tracker and derives every view from it (list,
// detail, and the views later units add). TaskSnapshot is that snapshot: typed, sanitized and
// provider-neutral. The pure functions that derive blocked and ready, sort, filter and build
// the reports below live in internal/taskview, which imports core and never the reverse.

// TaskDep is one dependency edge as the tracker stores it: this issue depends on DependsOn.
// Type "blocks" holds work back and "parent-child" makes DependsOn the parent; other types are
// carried through unchanged. "waits-for" is a fanout gate: it holds while DependsOn has unclosed children.
type TaskDep struct {
	DependsOn string
	Type      string
	Gate      string `json:",omitempty"` // waits-for only: GateAnyChildren, or "" (all children)
}

// GateAnyChildren is the waits-for gate that opens when the first child is closed.
const GateAnyChildren = "any-children"

var (
	gateAnyChildrenBytes = []byte(GateAnyChildren)
	unicodeEscapePrefix  = []byte(`\u`)
)

// GateOf is the gate named in a waits-for dependency's metadata, which bd writes as JSON inside a string
// (a plain object is read too): GateAnyChildren, or "" for anything else, bd's default.
func GateOf(metadata json.RawMessage) string {
	if len(metadata) == 0 {
		return ""
	}
	if !bytes.Contains(metadata, gateAnyChildrenBytes) && !bytes.Contains(metadata, unicodeEscapePrefix) {
		return ""
	}
	var inner string
	if json.Unmarshal(metadata, &inner) == nil {
		metadata = json.RawMessage(inner)
	}
	var m struct {
		Gate string `json:"gate"`
	}
	if json.Unmarshal(metadata, &m) == nil && m.Gate == GateAnyChildren {
		return GateAnyChildren
	}
	return ""
}

// TaskComment is one comment on a task.
type TaskComment struct {
	Author    string
	Text      string
	CreatedAt time.Time
}

// TaskIssue is one issue of the snapshot. Every string was sanitized when the snapshot was
// read; Description, Design, Notes, Acceptance and comment text keep their line breaks.
type TaskIssue struct {
	ID          string
	Title       string
	Description string
	Design      string
	Notes       string
	Acceptance  string
	Status      string
	Priority    int
	Type        string
	Assignee    string
	Labels      []string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	ClosedAt    time.Time
	DeferUntil  time.Time
	CloseReason string
	Deps        []TaskDep
	Comments    []TaskComment
	// Workspace is the project the issue came from in the global view; "" in a single tracker.
	Workspace string `json:"workspace,omitempty"` // omitted when empty so a single tracker's issue hash is unchanged
	// What the export itself said it holds, to notice a snapshot that lost records.
	ReportedDeps     int // blocking dependencies
	ReportedComments int
	HasReportedDeps  bool
	// HasDescription and CommentCount say what a slim issue held before its text was dropped (see Slim); a
	// full issue leaves them zero and the text itself answers. Omitted when zero so a full issue's hash is unchanged.
	HasDescription bool `json:",omitempty"`
	CommentCount   int  `json:",omitempty"`
}

// TaskSnapshot is the whole tracker as read at ReadAt.
type TaskSnapshot struct {
	Issues  []TaskIssue
	ReadAt  time.Time
	Tracker string // display name of the tracker (its directory name), "" when unknown
	// Root is the absolute directory that holds the tracker, "" when unknown. Per-tracker state
	// (the tree's folds) is keyed on it: two projects can share a Tracker name, never a Root.
	Root string
	// Warnings say why the snapshot may be incomplete (a record that lost its dependencies,
	// an unreadable time); empty for a clean read.
	Warnings []string
	// DepsUnknown marks a snapshot built without dependency data (the summary's recent changes):
	// nothing may be called ready or blocked from it.
	DepsUnknown bool
	// Slimmed marks a snapshot whose issues lost their free text (Slim). Lists, trees and boards read the same from
	// it; a detail view or a text search would not, so they refuse one.
	Slimmed bool `json:",omitempty"`
	// Unread names the projects of a merged snapshot (MergeProjects) that could not be read this time. Their tasks
	// are missing from Issues, not gone from their trackers. It is about one read, so it is never stored.
	Unread []string `json:"-"`
}

// Slim is the snapshot with each issue's description, design, notes, acceptance and comments dropped, keeping
// whether there was a description and how many comments there were. That text is most of what a snapshot holds
// (about two thirds at 20,000 tasks) and the lists, trees and boards of the all-projects view never show it. The
// receiver is not changed: a snapshot may be shared with the disk copy and other readers.
func (s TaskSnapshot) Slim() TaskSnapshot {
	if s.Slimmed {
		return s
	}
	issues := make([]TaskIssue, len(s.Issues))
	for i, it := range s.Issues {
		it.HasDescription = it.HasDescription || strings.TrimSpace(it.Description) != ""
		it.CommentCount = max(it.CommentCount, len(it.Comments))
		it.Description, it.Design, it.Notes, it.Acceptance, it.Comments = "", "", "", "", nil
		issues[i] = it
	}
	s.Issues, s.Slimmed = issues, true
	return s
}

// TaskSource reads the tracker snapshot. It is separate from TaskProvider because it reads a
// different, richer surface than the compact counts do.
type TaskSource interface {
	Snapshot(ctx context.Context) (TaskSnapshot, error)
}

// TaskRow is one task in the list: its stored fields plus what is derived from the whole
// snapshot (KTD4). Blocked is derived (an unfinished blocking dependency) and is not the stored
// status "blocked"; Ready means open, not deferred and nothing unfinished in the way.
type TaskRow struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Status     string   `json:"status"`
	Priority   int      `json:"priority"`
	Type       string   `json:"type,omitempty"`
	Assignee   string   `json:"assignee,omitempty"`
	Labels     []string `json:"labels,omitempty"`
	CreatedAt  string   `json:"created_at,omitempty"`
	UpdatedAt  string   `json:"updated_at,omitempty"`
	DeferUntil string   `json:"defer_until,omitempty"`
	Age        string   `json:"age,omitempty"`
	BlockedBy  int      `json:"blocked_by,omitempty"`
	Blocks     int      `json:"blocks,omitempty"`
	Blocked    bool     `json:"blocked,omitempty"`
	Ready      bool     `json:"ready,omitempty"`
	Parent     string   `json:"parent,omitempty"`
	// HeldBy is the ancestor whose unfinished blocker holds this task (the hold is inherited down
	// parent-child links, as bd ready does); Blocked is then true with BlockedBy 0.
	HeldBy     string `json:"held_by,omitempty"`
	ChildDone  int    `json:"child_done,omitempty"`
	ChildTotal int    `json:"child_total,omitempty"`
	Comments   int    `json:"comments,omitempty"`
	// Workspace names the project the task belongs to in the global view (and then ID is qualified as
	// "workspace:id"); omitted for a single tracker.
	Workspace string `json:"workspace,omitempty"`
}

// TaskListReport is the filtered, sorted task list. Matched of Total is what "N of M" shows.
type TaskListReport struct {
	Header
	Query      string    `json:"query,omitempty"` // the normalized query
	Preset     string    `json:"preset"`
	Sort       string    `json:"sort"`
	Descending bool      `json:"descending,omitempty"`
	Rows       []TaskRow `json:"rows"`
	Matched    int       `json:"matched"`
	Total      int       `json:"total"`
	// Offset and Limit say which window of the Matched rows Rows holds, when the client asked for a window
	// (serve's tasks.list); both are absent for the whole list.
	Offset int `json:"offset,omitempty"`
	Limit  int `json:"limit,omitempty"`
	Ready  int `json:"ready"` // ready tasks in the whole tracker
	// DepsUnknown is set when the list is the summary's recent changes: dependencies were not read,
	// so no task is ready or blocked and Ready is 0.
	DepsUnknown bool     `json:"deps_unknown,omitempty"`
	Tracker     string   `json:"tracker,omitempty"`
	ReadAt      string   `json:"read_at,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
	// Progress is how far the read of every project has got, on a first-paint answer (serve's cached
	// tasks.list) while that read is still running; absent otherwise. The rows are what was read so far.
	Progress *ReadingProgress `json:"progress,omitempty"`
}

// ReadingProgress counts the projects of an all-projects read that are done (read, reused or given up on).
type ReadingProgress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// TaskRef is a task named from another task: a blocker, a dependent, a child or the parent.
// Status "missing" is a dependency on something that is not in this tracker.
type TaskRef struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	Status string `json:"status"`
}

// TaskCommentView is a comment as the detail shows it.
type TaskCommentView struct {
	Author    string `json:"author,omitempty"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at,omitempty"`
	Age       string `json:"age,omitempty"`
}

// TaskDetailReport is one task in full.
type TaskDetailReport struct {
	Header
	Row         TaskRow           `json:"row"`
	Description string            `json:"description,omitempty"`
	Design      string            `json:"design,omitempty"`
	Notes       string            `json:"notes,omitempty"`
	Acceptance  string            `json:"acceptance,omitempty"`
	CloseReason string            `json:"close_reason,omitempty"`
	ClosedAt    string            `json:"closed_at,omitempty"`
	Comments    []TaskCommentView `json:"comments,omitempty"`
	Parent      *TaskRef          `json:"parent,omitempty"`
	BlockedBy   []TaskRef         `json:"blocked_by,omitempty"`
	Blocks      []TaskRef         `json:"blocks,omitempty"`
	Children    []TaskRef         `json:"children,omitempty"`
}

// TaskTreeRow is one visible task of the tree: its row plus where it sits. Context marks a task
// shown only because a task below it matches the filter (it does not match itself); Folded marks
// an expanded-or-not parent whose children are hidden, and Hidden counts those children and
// everything under them. Guide is the drawing prefix (branch lines and the fold mark); it is a
// render hint and not part of the JSON.
type TaskTreeRow struct {
	TaskRow
	Depth       int    `json:"depth"`
	HasChildren bool   `json:"has_children,omitempty"`
	Folded      bool   `json:"folded,omitempty"`
	Hidden      int    `json:"hidden,omitempty"`
	Context     bool   `json:"context,omitempty"`
	Guide       string `json:"-"`
}

// TaskTreeReport is the tree of epics and children under the same preset, query and sort as the
// list. Matched is how many tasks match (context rows are not counted), Total the whole tracker,
// Shown the rows in Rows. Orphans are tasks whose parent is not in this tracker (shown as roots);
// ParentCycles lists one task per cycle of parent links, where the cycle was cut and shown as a root.
// FoldsPaused is set while a query is active: matches are never hidden inside a folded parent.
type TaskTreeReport struct {
	Header
	Query        string        `json:"query,omitempty"`
	Preset       string        `json:"preset"`
	Sort         string        `json:"sort"`
	Descending   bool          `json:"descending,omitempty"`
	Rows         []TaskTreeRow `json:"rows"`
	Matched      int           `json:"matched"`
	Total        int           `json:"total"`
	Shown        int           `json:"shown"`
	Ready        int           `json:"ready"`
	Folded       int           `json:"folded,omitempty"`
	FoldsPaused  bool          `json:"folds_paused,omitempty"`
	Orphans      int           `json:"orphans,omitempty"`
	ParentCycles []string      `json:"parent_cycles,omitempty"`
	Tracker      string        `json:"tracker,omitempty"`
	ReadAt       string        `json:"read_at,omitempty"`
	Warnings     []string      `json:"warnings,omitempty"`
}

// KanbanCard is one task as a board card: the fields a card shows, no more. Blocked is derived
// (an unfinished blocking dependency) and is a badge, never a column; the column is the stored status.
type KanbanCard struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Priority  int    `json:"priority"`
	Type      string `json:"type,omitempty"`
	Assignee  string `json:"assignee,omitempty"`
	Age       string `json:"age,omitempty"`
	BlockedBy int    `json:"blocked_by,omitempty"`
	Blocks    int    `json:"blocks,omitempty"`
	Blocked   bool   `json:"blocked,omitempty"`
	Ready     bool   `json:"ready,omitempty"`
	// Workspace is the project the card is from in the global view; omitted for a single tracker.
	Workspace string `json:"workspace,omitempty"`
}

// KanbanColumn is one column: its key (a stored status, a priority "p1" or a type), the cards in it
// and the counts a column header shows. Count is every card the column holds even when Folded hides
// them; P0P1 counts the urgent ones and Blocked the cards held by an unfinished dependency.
type KanbanColumn struct {
	Key     string       `json:"key"`
	Title   string       `json:"title"`
	Count   int          `json:"count"`
	P0P1    int          `json:"p0p1,omitempty"`
	Blocked int          `json:"blocked,omitempty"`
	Folded  bool         `json:"folded,omitempty"`
	Cards   []KanbanCard `json:"cards"`
}

// KanbanReport is the board: columns grouped by stored status (default), priority or type, with
// closed work folded to a count. Shown and Total are the cards the query matched and the whole
// tracker; ClosedHidden is how many closed cards the fold hides.
type KanbanReport struct {
	Header
	Group        string         `json:"group"`
	Query        string         `json:"query,omitempty"`
	Columns      []KanbanColumn `json:"columns"`
	Shown        int            `json:"shown"`
	Total        int            `json:"total"`
	ClosedHidden int            `json:"closed_hidden,omitempty"`
	Tracker      string         `json:"tracker,omitempty"`
	ReadAt       string         `json:"read_at,omitempty"`
	Warnings     []string       `json:"warnings,omitempty"`
	DepsUnknown  bool           `json:"deps_unknown,omitempty"`
}

// Window keeps Rows[offset:offset+limit] (limit 0 keeps every row from offset on) and records the window;
// Matched and Total still count the whole list. Offset 0 with limit 0 returns the report unchanged.
func (r TaskListReport) Window(offset, limit int) TaskListReport {
	if offset == 0 && limit == 0 {
		return r
	}
	offset = min(offset, len(r.Rows))
	end := len(r.Rows)
	if limit > 0 && limit < end-offset { // not offset+limit: a huge limit ("all the rest") would overflow
		end = offset + limit
	}
	r.Rows = r.Rows[offset:end:end]
	r.Offset, r.Limit = offset, limit
	return r
}
