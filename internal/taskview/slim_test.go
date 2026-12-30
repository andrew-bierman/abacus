package taskview

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
)

func slimFixture() core.TaskSnapshot {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	return core.TaskSnapshot{ReadAt: now, Tracker: "all workspaces", Issues: []core.TaskIssue{
		{ID: "a:1", Title: "Parent", Status: "open", Priority: 1, Description: "Long text.\nMore.", Notes: "notes", Workspace: "a",
			Comments: []core.TaskComment{{Author: "x", Text: "one", CreatedAt: now}, {Author: "y", Text: "two", CreatedAt: now}}},
		{ID: "a:2", Title: "Child", Status: "open", Priority: 2, Workspace: "a", Deps: []core.TaskDep{{DependsOn: "a:1", Type: "parent-child"}}},
		{ID: "a:3", Title: "Blocked", Status: "open", Priority: 2, Workspace: "a", Design: "design", Deps: []core.TaskDep{{DependsOn: "a:1", Type: "blocks"}}},
	}}
}

// Lists, trees and boards are the same from a slim snapshot (what the engine keeps for the all-projects view); the
// text is gone, the flags that show it are not, and the original is untouched.
func TestSlimSnapshotReadsTheSameAndDropsTheText(t *testing.T) {
	full := slimFixture()
	slim := full.Slim()
	if !slim.Slimmed || full.Slimmed || full.Issues[0].Description == "" || len(full.Issues[0].Comments) != 2 {
		t.Fatalf("slim %v, original changed: %+v", slim.Slimmed, full.Issues[0])
	}
	if it := slim.Issues[0]; it.Description != "" || it.Notes != "" || it.Comments != nil || !it.HasDescription || it.CommentCount != 2 {
		t.Errorf("slim issue %+v", it)
	}
	if slim.Slim().Issues[0].CommentCount != 2 {
		t.Error("slimming twice lost the flags")
	}
	vf, vs := Build(full, full.ReadAt), Build(slim, slim.ReadAt)
	for _, q := range []string{"", "has:description", "has:comments", "title:child"} {
		pq, err := query.Parse(q)
		if err != nil {
			t.Fatal(err)
		}
		o := ListOptions{Query: pq, Sort: DefaultSort(), Preset: PresetAll}
		same(t, "list "+q, vf.List(o), vs.List(o))
	}
	same(t, "tree", vf.Tree(TreeOptions{ListOptions: ListOptions{Sort: DefaultSort(), Preset: PresetAll}}), vs.Tree(TreeOptions{ListOptions: ListOptions{Sort: DefaultSort(), Preset: PresetAll}}))
	same(t, "board", vf.Board(BoardOptions{Group: GroupStatus}), vs.Board(BoardOptions{Group: GroupStatus}))
	if !vf.HasDetail() || vs.HasDetail() {
		t.Errorf("HasDetail: full %v slim %v", vf.HasDetail(), vs.HasDetail())
	}
	if _, ok := vs.Detail("a:1"); ok {
		t.Error("a slim snapshot answered a detail it has no text for")
	}
	if docs := vs.SearchDocs(); docs != nil {
		t.Errorf("a slim snapshot answered a text search: %d docs", len(docs))
	}
}

func same(t *testing.T, what string, a, b any) {
	t.Helper()
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) {
		t.Errorf("%s differs:\nfull %s\nslim %s", what, ja, jb)
	}
}
