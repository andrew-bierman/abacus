package trackerstore

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func serveOne(t *testing.T, dir, req string) map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := Serve(context.Background(), dir, strings.NewReader(req), &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	var resp map[string]any
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("response not JSON: %q: %v", out.String(), err)
	}
	if resp["version"] != float64(1) {
		t.Fatalf("version: %v", resp)
	}
	return resp
}

func TestServeCapabilitiesAndCreate(t *testing.T) {
	dir := t.TempDir()
	r := serveOne(t, dir, `{"version":1,"method":"capabilities","actor":"lambe@test","params":{}}`)
	if r["error"] != nil {
		t.Fatalf("capabilities error: %v", r)
	}
	r = serveOne(t, dir, `{"version":1,"method":"create_task","actor":"lambe@test","params":{"title":"first","labels":["x"]}}`)
	res, _ := r["result"].(map[string]any)
	if res["Title"] != "first" || res["Status"] != "open" || res["ID"] == "" {
		t.Fatalf("create_task result: %v", res)
	}
	id := res["ID"].(string)
	r = serveOne(t, dir, `{"version":1,"method":"dispatchable","actor":"lambe@test","params":{"query":{"Statuses":["open"],"Unlimited":true}}}`)
	rows, _ := r["result"].([]any)
	if len(rows) != 1 {
		t.Fatalf("dispatchable rows: %v", r)
	}
	// Claim by the actor, then a second claim loses the race.
	r = serveOne(t, dir, `{"version":1,"method":"claim","actor":"lambe@test","params":{"id":"`+id+`"}}`)
	res, _ = r["result"].(map[string]any)
	if res["Status"] != "in_progress" || res["Assignee"] != "lambe@test" {
		t.Fatalf("claim result: %v", res)
	}
	r = serveOne(t, dir, `{"version":1,"method":"claim","actor":"other@test","params":{"id":"`+id+`"}}`)
	if e, _ := r["error"].(map[string]any); e["code"] != "lost_race" {
		t.Fatalf("second claim: %v", r)
	}
	// Release by a non-owner fails; by the owner succeeds.
	r = serveOne(t, dir, `{"version":1,"method":"release","actor":"other@test","params":{"id":"`+id+`"}}`)
	if e, _ := r["error"].(map[string]any); e["code"] != "not_owner" {
		t.Fatalf("release by non-owner: %v", r)
	}
	r = serveOne(t, dir, `{"version":1,"method":"release","actor":"lambe@test","params":{"id":"`+id+`"}}`)
	if r["error"] != nil {
		t.Fatalf("release: %v", r)
	}
	// Close with a guard, then issue_status reports closed.
	r = serveOne(t, dir, `{"version":1,"method":"close","actor":"lambe@test","params":{"id":"`+id+`","if_assignee":"","reason":"done"}}`)
	if r["error"] != nil {
		t.Fatalf("close: %v", r)
	}
	r = serveOne(t, dir, `{"version":1,"method":"issue_status","actor":"lambe@test","params":{"id":"`+id+`"}}`)
	if r["result"] != "closed" {
		t.Fatalf("issue_status: %v", r)
	}
}

func TestServeUnknownMethodAndVersion(t *testing.T) {
	dir := t.TempDir()
	r := serveOne(t, dir, `{"version":1,"method":"nope","actor":"a","params":{}}`)
	if e, _ := r["error"].(map[string]any); e["code"] != "unsupported" {
		t.Fatalf("unknown method: %v", r)
	}
	var out bytes.Buffer
	if err := Serve(context.Background(), dir, strings.NewReader(`{"version":2,"method":"capabilities","actor":"a","params":{}}`), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"unsupported"`) {
		t.Fatalf("version 2: %s", out.String())
	}
}

func TestServeAttemptsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	r := serveOne(t, dir, `{"version":1,"method":"put_attempt","actor":"a","params":{"attempt":{"SessionID":"s1","Number":1,"PGID":42,"ProcessIdentity":"p1","WakeAt":"0001-01-01T00:00:00Z"}}}`)
	if r["error"] != nil {
		t.Fatalf("put_attempt: %v", r)
	}
	r = serveOne(t, dir, `{"version":1,"method":"attempts","actor":"a","params":{"session_id":"s1"}}`)
	rows, _ := r["result"].([]any)
	if len(rows) != 1 {
		t.Fatalf("attempts: %v", r)
	}
	// Re-put with PGID 0 keeps the recorded group and identity.
	r = serveOne(t, dir, `{"version":1,"method":"put_attempt","actor":"a","params":{"attempt":{"SessionID":"s1","Number":1,"PGID":0,"ProcessIdentity":"","WakeAt":"0001-01-01T00:00:00Z"}}}`)
	if r["error"] != nil {
		t.Fatalf("re-put: %v", r)
	}
	r = serveOne(t, dir, `{"version":1,"method":"attempts","actor":"a","params":{"session_id":"s1"}}`)
	rows, _ = r["result"].([]any)
	if len(rows) != 1 {
		t.Fatalf("attempts after re-put: %v", r)
	}
	row, _ := rows[0].(map[string]any)
	if row["PGID"] != float64(42) || row["ProcessIdentity"] != "p1" {
		t.Fatalf("re-put lost identity: %v", row)
	}
}

func TestServeSymphonyReads(t *testing.T) {
	dir := t.TempDir()
	r := serveOne(t, dir, `{"version":1,"method":"create_task","actor":"a","params":{"title":"sym","labels":[]}}`)
	id := r["result"].(map[string]any)["ID"].(string)
	r = serveOne(t, dir, `{"version":1,"method":"fetch_issues_by_states","actor":"","params":{"state_names":["Todo"]}}`)
	rows, _ := r["result"].([]any)
	if len(rows) != 1 {
		t.Fatalf("fetch by states: %v", r)
	}
	row, _ := rows[0].(map[string]any)
	if row["id"] != id || row["state"] != "Todo" || row["dispatchable"] != true {
		t.Fatalf("symphony row: %v", row)
	}
	r = serveOne(t, dir, `{"version":1,"method":"fetch_issues_by_ids","actor":"","params":{"issue_ids":["`+id+`","missing"]}}`)
	rows, _ = r["result"].([]any)
	if len(rows) != 1 {
		t.Fatalf("fetch by ids: %v", r)
	}
	r = serveOne(t, dir, `{"version":1,"method":"fetch_issues_by_states","actor":"","params":{"state_names":[]}}`)
	if rows, _ := r["result"].([]any); len(rows) != 0 {
		t.Fatalf("empty states: %v", r)
	}
}

func TestServeDispatchableNestedQuery(t *testing.T) {
	dir := t.TempDir()
	r := serveOne(t, dir, `{"version":1,"method":"create_task","actor":"a","params":{"title":"one","labels":[]}}`)
	id1 := r["result"].(map[string]any)["ID"].(string)
	serveOne(t, dir, `{"version":1,"method":"create_task","actor":"a","params":{"title":"two","labels":[]}}`)
	// Status query: both open tasks.
	r = serveOne(t, dir, `{"version":1,"method":"dispatchable","actor":"a","params":{"query":{"Statuses":["open"],"Unlimited":true}}}`)
	if rows, _ := r["result"].([]any); len(rows) != 2 {
		t.Fatalf("status dispatchable: %v", r)
	}
	// ID refresh: only the requested ID, even though both are open.
	r = serveOne(t, dir, `{"version":1,"method":"dispatchable","actor":"a","params":{"query":{"IDs":["`+id1+`"],"IncludeClosed":true}}}`)
	rows, _ := r["result"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["ID"] != id1 {
		t.Fatalf("id dispatchable: %v", r)
	}
	// A future defer hides the task from the dispatch front but not from an ID lookup.
	future := "2999-01-01T00:00:00Z"
	r = serveOne(t, dir, `{"version":1,"method":"defer","actor":"a","params":{"id":"`+id1+`","until":"`+future+`","reason":"later"}}`)
	if r["error"] != nil {
		t.Fatalf("defer: %v", r)
	}
	r = serveOne(t, dir, `{"version":1,"method":"dispatchable","actor":"a","params":{"query":{"Statuses":["open"],"Unlimited":true}}}`)
	if rows, _ := r["result"].([]any); len(rows) != 1 {
		t.Fatalf("deferred task still dispatchable: %v", r)
	}
	r = serveOne(t, dir, `{"version":1,"method":"dispatchable","actor":"a","params":{"query":{"IDs":["`+id1+`"],"IncludeClosed":true}}}`)
	if rows, _ := r["result"].([]any); len(rows) != 1 {
		t.Fatalf("deferred task missing from id lookup: %v", r)
	}
}
