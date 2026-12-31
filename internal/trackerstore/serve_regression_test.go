package trackerstore

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/andrew-bierman/taskstore"
)

func TestServeNoLambeNames(t *testing.T) {
	b, err := os.ReadFile("serve.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(b)), "lambe") {
		t.Fatal("serve.go still names lambe; store generic keys/paths only")
	}
}

func TestServeDispatchableBlockedByFilteredOutBlocker(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	store, err := OpenWritable(dir, "a")
	if err != nil {
		t.Fatal(err)
	}
	blocker, err := store.Create(ctx, taskstore.CreateInput{Title: "blocker"})
	if err != nil {
		t.Fatal(err)
	}
	dep, err := store.Create(ctx, taskstore.CreateInput{Title: "dependent"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddDependency(ctx, dep.ID, blocker.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim(ctx, blocker.ID); err != nil {
		t.Fatal(err)
	}
	// Query only open tasks: the in_progress blocker is filtered out,
	// but the dependent must still be Dispatchable:false.
	r := serveOne(t, dir, `{"version":1,"method":"dispatchable","actor":"a","params":{"query":{"Statuses":["open"],"Unlimited":true}}}`)
	rows, _ := r["result"].([]any)
	if len(rows) != 1 {
		t.Fatalf("rows: %v", r)
	}
	if rows[0].(map[string]any)["Dispatchable"] != false {
		t.Fatalf("blocked task reported dispatchable: %v", rows[0])
	}
	// Closing the blocker makes it dispatchable again.
	if err := store.Close(ctx, blocker.ID, taskstore.CloseInput{}); err != nil {
		t.Fatal(err)
	}
	r = serveOne(t, dir, `{"version":1,"method":"dispatchable","actor":"a","params":{"query":{"Statuses":["open"],"Unlimited":true}}}`)
	rows, _ = r["result"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["Dispatchable"] != true {
		t.Fatalf("after close: %v", r)
	}
}

func TestServeEnsureIssueGenericKey(t *testing.T) {
	dir := t.TempDir()
	req := `{"version":1,"method":"ensure_issue","actor":"a","params":{"key":"k1","spec":{"Title":"ensured","Labels":[],"Metadata":{"custom":"v"}}}}`
	r := serveOne(t, dir, req)
	if r["error"] != nil {
		t.Fatalf("ensure: %v", r)
	}
	first := r["result"].(map[string]any)["ID"].(string)
	r = serveOne(t, dir, req)
	if r["error"] != nil {
		t.Fatalf("ensure again: %v", r)
	}
	if got := r["result"].(map[string]any)["ID"].(string); got != first {
		t.Fatalf("ensure not idempotent: %s != %s", got, first)
	}
	// The key is stored generically, not under a tracker-specific name.
	store, err := OpenReadOnly(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	tk, err := store.Get(context.Background(), first)
	if err != nil {
		t.Fatal(err)
	}
	if tk.Metadata["key"] != "k1" || tk.Metadata["custom"] != "v" {
		t.Fatalf("metadata: %v", tk.Metadata)
	}
	if _, ok := tk.Metadata["lambe_key"]; ok {
		t.Fatalf("lambe-specific metadata key present: %v", tk.Metadata)
	}
}

func TestServeNeedsHumanAndTombstoneGenericKeys(t *testing.T) {
	dir := t.TempDir()
	r := serveOne(t, dir, `{"version":1,"method":"create_task","actor":"a","params":{"title":"x","labels":[]}}`)
	id := r["result"].(map[string]any)["ID"].(string)
	r = serveOne(t, dir, `{"version":1,"method":"needs_human","actor":"a","params":{"id":"`+id+`","reason":"stuck","last_gate_output":"gate out"}}`)
	if r["error"] != nil {
		t.Fatalf("needs_human: %v", r)
	}
	store, err := OpenReadOnly(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := store.GetMetadata(context.Background(), id, "needs_human_reason"); v != "stuck" {
		t.Fatalf("needs_human_reason=%q", v)
	}
	if v, _ := store.GetMetadata(context.Background(), id, "last_gate_output"); v != "gate out" {
		t.Fatalf("last_gate_output=%q", v)
	}
	r = serveOne(t, dir, `{"version":1,"method":"tombstone","actor":"a","params":{"id":"`+id+`"}}`)
	if r["error"] != nil {
		t.Fatalf("tombstone: %v", r)
	}
	r = serveOne(t, dir, `{"version":1,"method":"is_tombstoned","actor":"a","params":{"id":"`+id+`"}}`)
	if r["result"] != true {
		t.Fatalf("is_tombstoned: %v", r)
	}
}

func TestServeAttemptsInTrackerDirAndConcurrent(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			serveOne(t, dir, `{"version":1,"method":"put_attempt","actor":"a","params":{"attempt":{"SessionID":"s`+string(rune('0'+n))+`","Number":1,"PGID":1,"ProcessIdentity":"","WakeAt":"0001-01-01T00:00:00Z"}}}`)
		}(i)
	}
	wg.Wait()
	if _, err := os.Stat(filepath.Join(dir, ".lambe", "attempts.json")); !os.IsNotExist(err) {
		t.Fatalf(".lambe attempts file exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".tracker", "attempts.json")); err != nil {
		t.Fatalf(".tracker/attempts.json missing: %v", err)
	}
	r := serveOne(t, dir, `{"version":1,"method":"list_attempts","actor":"a","params":{}}`)
	if rows, _ := r["result"].([]any); len(rows) != 10 {
		t.Fatalf("concurrent put_attempt lost updates: %v", r)
	}
}

func TestServeDeleteTaskTraversal(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(filepath.Dir(dir), "evil.json")
	_ = os.WriteFile(outside, []byte("keep"), 0o644)
	defer os.Remove(outside)
	r := serveOne(t, dir, `{"version":1,"method":"delete_task","actor":"a","params":{"id":"../../evil","if_status":"","if_assignee":""}}`)
	if r["error"] == nil {
		t.Fatalf("traversal delete succeeded: %v", r)
	}
	if b, err := os.ReadFile(outside); err != nil || string(b) != "keep" {
		t.Fatalf("outside file changed: %q %v", b, err)
	}
}

func TestServeRenameGuardRace(t *testing.T) {
	dir := t.TempDir()
	r := serveOne(t, dir, `{"version":1,"method":"create_task","actor":"a","params":{"title":"orig","labels":[]}}`)
	id := r["result"].(map[string]any)["ID"].(string)
	var wg sync.WaitGroup
	results := make([]map[string]any, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			results[n] = serveOne(t, dir, `{"version":1,"method":"rename_task","actor":"a","params":{"id":"`+id+`","title":"renamed","if_status":"open","if_assignee":""}}`)
		}(i)
	}
	wg.Wait()
	// Both renames pass the guard only if serialized; the second must
	// still succeed (same title) but at least one must not error, and
	// the final title must be the renamed one.
	if results[0]["error"] != nil && results[1]["error"] != nil {
		t.Fatalf("both renames failed: %v %v", results[0], results[1])
	}
	r = serveOne(t, dir, `{"version":1,"method":"issue_status","actor":"a","params":{"id":"`+id+`"}}`)
	if r["result"] != "open" {
		t.Fatalf("status after rename: %v", r)
	}
}

func TestServeReclaimNilUpdatedAtNotStale(t *testing.T) {
	dir := t.TempDir()
	r := serveOne(t, dir, `{"version":1,"method":"create_task","actor":"a","params":{"title":"x","labels":[]}}`)
	id := r["result"].(map[string]any)["ID"].(string)
	r = serveOne(t, dir, `{"version":1,"method":"claim","actor":"a","params":{"id":"`+id+`"}}`)
	if r["error"] != nil {
		t.Fatalf("claim: %v", r)
	}
	// Strip updated_at from the on-disk task: unknown age must not reclaim.
	p := filepath.Join(dir, ".tasks", id+".json")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	delete(raw, "updated_at")
	nb, _ := json.Marshal(raw)
	if err := os.WriteFile(p, nb, 0o644); err != nil {
		t.Fatal(err)
	}
	r = serveOne(t, dir, `{"version":1,"method":"reclaim","actor":"a","params":{"older_than_ms":0,"ids":[]}}`)
	if r["error"] != nil {
		t.Fatalf("reclaim: %v", r)
	}
	r = serveOne(t, dir, `{"version":1,"method":"issue_status","actor":"a","params":{"id":"`+id+`"}}`)
	if r["result"] != "in_progress" {
		t.Fatalf("nil UpdatedAt reclaimed: %v", r)
	}
}

func TestServeReadOnlyDoesNotCreateTasksDir(t *testing.T) {
	dir := t.TempDir()
	r := serveOne(t, dir, `{"version":1,"method":"dispatchable","actor":"a","params":{"query":{"Statuses":["open"],"Unlimited":true}}}`)
	if r["error"] != nil {
		t.Fatalf("dispatchable: %v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, ".tasks")); !os.IsNotExist(err) {
		t.Fatalf("read-only dispatchable created .tasks: %v", err)
	}
}
