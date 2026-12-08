package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// snapMod is a module that provides the tracker snapshot from the captured real export.
type snapMod struct {
	*modtest.Fake
	err error
}

func (m snapMod) Snapshot(context.Context) (core.TaskSnapshot, error) {
	if m.err != nil {
		return core.TaskSnapshot{}, m.err
	}
	b, err := os.ReadFile(filepath.Join("..", "taskview", "testdata", "export.jsonl"))
	if err != nil {
		return core.TaskSnapshot{}, err
	}
	return taskview.Parse(bytes.NewReader(b), time.Date(2026, 11, 23, 4, 20, 0, 0, time.UTC), "tracker")
}

func snap() []core.Module {
	return []core.Module{snapMod{Fake: &modtest.Fake{IDStr: "bd", Det: core.Detection{State: core.Ready, Version: "1"}}}}
}

func runTasks(t *testing.T, mods []core.Module, args ...string) (int, string, string) {
	t.Helper()
	var o, e bytes.Buffer
	code := cli.Run(args, cli.Deps{Out: &o, Err: &e, Version: "t", Now: func() time.Time { return time.Date(2026, 11, 23, 4, 20, 0, 0, time.UTC) },
		Build: func(cli.Options) *core.Registry { return core.NewRegistry(mods...) }})
	return code, o.String(), e.String()
}

func TestTasksListTextAndFilters(t *testing.T) {
	code, out, errOut := runTasks(t, snap(), "tasks", "list")
	if code != 0 || errOut != "" {
		t.Fatalf("code %d err %q", code, errOut)
	}
	if !strings.Contains(out, "8 of 9  (open, sort: priority ↑)") || !strings.Contains(out, "Lease heartbeat bug") || strings.Contains(out, "Snapshot reader") {
		t.Errorf("default list is the open tasks by priority:\n%s", out)
	}
	if first := strings.Split(out, "\n")[1]; !strings.HasPrefix(first, "tk-tbr") {
		t.Errorf("P0 first: %q", first)
	}
	_, out, _ = runTasks(t, snap(), "tasks", "list", "--preset", "all", "-q", "label:ui !status:open", "--sort", "title")
	if !strings.Contains(out, "1 of 9") || !strings.Contains(out, "Snapshot reader") || !strings.Contains(out, "query: label:ui !status:open") {
		t.Errorf("query and preset:\n%s", out)
	}
	_, out, _ = runTasks(t, snap(), "tasks", "list", "--preset", "ready", "--sort", "title", "--reverse")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if !strings.Contains(lines[0], "sort: title ↓") || !strings.HasPrefix(lines[1], "tk-0at ") || !strings.HasPrefix(lines[len(lines)-1], "tk-1rz") {
		t.Errorf("reverse title:\n%s", out)
	}
}

func TestTasksListUsageErrors(t *testing.T) {
	for _, c := range []struct {
		args []string
		sub  string
	}{
		{[]string{"-q", "nosuch:x"}, `unknown field "nosuch" (column 1)`},
		{[]string{"-q", "status:open priority:9"}, "column 22"},
		{[]string{"--sort", "color"}, "unknown sort"},
		{[]string{"--preset", "soon"}, "unknown preset"},
		{[]string{"extra"}, "unexpected argument"},
	} {
		code, out, errOut := runTasks(t, snap(), append([]string{"tasks", "list"}, c.args...)...)
		if code != core.ExitUsage || out != "" || !strings.Contains(errOut, c.sub) {
			t.Errorf("%v: code %d out %q err %q", c.args, code, out, errOut)
		}
	}
}

func TestTasksShow(t *testing.T) {
	code, out, _ := runTasks(t, snap(), "tasks", "show", "tk-0at.2")
	if code != 0 {
		t.Fatal(code)
	}
	for _, want := range []string{"tk-0at.2  feature", "List view", "labels ui", "parent tk-0at Tasks workspace", "Blocked by (1)", "tk-0at.1", "Snapshot reader", "Blocks (1)", "Render list.", "Comments (2)", "Agreed, after tk-0at.1"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	for _, c := range []struct {
		args []string
		code int
		sub  string
	}{
		{[]string{"tasks", "show"}, core.ExitUsage, "needs a task id"},
		{[]string{"tasks", "show", "--json"}, core.ExitUsage, "needs a task id"},
		{[]string{"tasks", "show", "tk-nope"}, core.ExitFail, `no task "tk-nope"`},
		{[]string{"tasks", "show", "tk-0at", "extra"}, core.ExitUsage, "unexpected argument"},
	} {
		code, _, errOut := runTasks(t, snap(), c.args...)
		if code != c.code || !strings.Contains(errOut, c.sub) {
			t.Errorf("%v: code %d err %q", c.args, code, errOut)
		}
	}
}

func TestTasksViewNotConnectedAndReadFailure(t *testing.T) {
	for _, verb := range []string{"list", "show tk-1"} {
		code, out, errOut := runTasks(t, nil, append([]string{"tasks"}, strings.Fields(verb)...)...)
		if code != core.ExitFail || out != "" || !strings.Contains(errOut, "not connected") {
			t.Errorf("%s: %d %q %q", verb, code, out, errOut)
		}
	}
	bad := []core.Module{snapMod{Fake: &modtest.Fake{IDStr: "bd", Det: core.Detection{State: core.Ready, Version: "1"}}, err: &core.NotConnectedError{Reason: "no tracker", HowToConnect: "set a directory"}}}
	if code, _, errOut := runTasks(t, bad, "tasks", "list"); code != core.ExitFail || !strings.Contains(errOut, "no tracker") {
		t.Errorf("%d %q", code, errOut)
	}
}

// The JSON of both commands is a contract: schema_version 1 first-class, additive keys only.
func TestTasksViewJSONContract(t *testing.T) {
	_, out, _ := runTasks(t, snap(), "tasks", "list", "--json", "--preset", "all")
	checkGoldenFile(t, "tasks-list.golden.json", out)
	_, out2, _ := runTasks(t, snap(), "tasks", "show", "tk-0at.2", "--json")
	checkGoldenFile(t, "tasks-show.golden.json", out2)
	for _, js := range []string{out, out2} {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(js), &m); err != nil || string(m["schema_version"]) != "1" {
			t.Errorf("schema_version: %v %s", err, m["schema_version"])
		}
	}
}

func checkGoldenFile(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(got), &m); err != nil || string(m["schema_version"]) != "1" {
			t.Fatalf("%s: not rewritten, the output is not a schema_version 1 object (%v)", name, err)
		}
		for _, k := range []string{"domain", "state"} {
			if _, ok := m[k]; !ok {
				t.Fatalf("%s: not rewritten, the report lacks %q", name, k)
			}
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (go test ./internal/cli -update-golden creates it)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs (-update-golden accepts):\n--- want\n%s\n--- got\n%s", name, want, got)
	}
}

// Each sort key starts in its natural direction (newest first for times, most dependencies first for
// deps, A to Z and P0 first for the rest); --reverse flips it.
func TestTasksListSortNaturalDirections(t *testing.T) {
	for key, want := range map[string]string{"priority": "↑", "title": "↑", "status": "↑", "type": "↑", "deferred": "↑", "created": "↓", "updated": "↓", "deps": "↓"} {
		_, out, _ := runTasks(t, snap(), "tasks", "list", "--sort", key)
		if !strings.Contains(strings.Split(out, "\n")[0], "sort: "+key+" "+want) {
			t.Errorf("--sort %s: %q, want direction %s", key, strings.Split(out, "\n")[0], want)
		}
		flip := map[string]string{"↑": "↓", "↓": "↑"}[want]
		_, out, _ = runTasks(t, snap(), "tasks", "list", "--sort", key, "--reverse")
		if !strings.Contains(strings.Split(out, "\n")[0], "sort: "+key+" "+flip) {
			t.Errorf("--sort %s --reverse: %q, want direction %s", key, strings.Split(out, "\n")[0], flip)
		}
	}
}

func TestTasksBoardTextJSONAndUsage(t *testing.T) {
	code, out, errOut := runTasks(t, snap(), "tasks", "board")
	if code != 0 || errOut != "" {
		t.Fatalf("code %d err %q", code, errOut)
	}
	for _, want := range []string{"Board  8 of 9 tasks  (by status", "1 closed folded", "\nOpen  ", "\nIn progress  ", "\nBlocked  ", "\nDeferred  ", "\nClosed  1  (1 urgent)\n", "Lease heartbeat bug"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Snapshot reader") {
		t.Error("closed cards are folded to a count")
	}
	_, out, _ = runTasks(t, snap(), "tasks", "board", "--closed", "--group", "priority", "-q", "label:ui")
	if !strings.Contains(out, "by priority, query: label:ui") || !strings.Contains(out, "Snapshot reader") {
		t.Errorf("closed shown, grouped by priority, narrowed:\n%s", out)
	}
	_, js, _ := runTasks(t, snap(), "tasks", "board", "--json")
	checkGoldenFile(t, "tasks-board.golden.json", js)
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(js), &m); err != nil || string(m["schema_version"]) != "1" || m["columns"] == nil {
		t.Errorf("contract: %v %s", err, js)
	}
	for _, c := range []struct {
		args []string
		sub  string
	}{
		{[]string{"--group", "color"}, "unknown grouping"},
		{[]string{"-q", "nosuch:x"}, "bad query"},
		{[]string{"extra"}, "unexpected argument"},
	} {
		code, o, e := runTasks(t, snap(), append([]string{"tasks", "board"}, c.args...)...)
		if code != core.ExitUsage || o != "" || !strings.Contains(e, c.sub) {
			t.Errorf("%v: %d %q %q", c.args, code, o, e)
		}
	}
	if code, _, e := runTasks(t, nil, "tasks", "board"); code != core.ExitFail || !strings.Contains(e, "not connected") {
		t.Errorf("not connected: %d %q", code, e)
	}
}

func TestTasksBoardReadFailureExitsNonZeroWithNoJSON(t *testing.T) {
	bad := []core.Module{snapMod{Fake: &modtest.Fake{IDStr: "bd", Det: core.Detection{State: core.Ready, Version: "1"}}, err: errors.New("export failed")}}
	for _, args := range [][]string{{"tasks", "board"}, {"tasks", "board", "--json"}} {
		code, out, errOut := runTasks(t, bad, args...)
		if code != core.ExitFail || (out != "") != strings.Contains(strings.Join(args, " "), "--json") || !strings.Contains(errOut, "export failed") {
			t.Errorf("%v: %d %q %q", args, code, out, errOut)
		}
	}
}

// `tasks show --json` is core.ReportJSON of the task's detail report: the TUI's JSON panel prints
// the same function over the same report, so the two cannot drift.
func TestTasksShowJSONIsTheSharedReportJSON(t *testing.T) {
	_, out, _ := runTasks(t, snap(), "tasks", "show", "tk-0at.2", "--json")
	s, err := snap()[0].(snapMod).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rep, ok := taskview.Build(s, time.Date(2026, 11, 23, 4, 20, 0, 0, time.UTC)).Detail("tk-0at.2")
	if !ok {
		t.Fatal("no detail")
	}
	want, err := core.ReportJSON(rep)
	if err != nil || out != string(want) || !strings.Contains(out, `"schema_version": 1`) {
		t.Errorf("CLI JSON differs from core.ReportJSON:\n%s\n--- want\n%s", out, want)
	}
}

// --limit and --offset window the rows like serve's tasks.list: matched and total still count the whole list,
// the JSON says which window it holds, and the windows tile the list.
func TestTasksListWindow(t *testing.T) {
	_, whole, _ := runTasks(t, snap(), "tasks", "list", "--preset", "all", "--json")
	var all core.TaskListReport
	if err := json.Unmarshal([]byte(whole), &all); err != nil || len(all.Rows) != 9 || all.Limit != 0 {
		t.Fatalf("whole list: %v %+v", err, all)
	}
	var got []string
	for off := 0; off < 9; off += 4 {
		code, out, errOut := runTasks(t, snap(), "tasks", "list", "--preset", "all", "--limit", "4", "--offset", strconv.Itoa(off), "--json")
		var w core.TaskListReport
		if code != 0 || errOut != "" || json.Unmarshal([]byte(out), &w) != nil || w.Matched != 9 || w.Total != 9 || w.Limit != 4 || w.Offset != off {
			t.Fatalf("window at %d: code %d %q %+v", off, code, errOut, w)
		}
		for _, r := range w.Rows {
			got = append(got, r.ID)
		}
	}
	if len(got) != 9 {
		t.Fatalf("windows hold %d rows, want 9", len(got))
	}
	for i, r := range all.Rows {
		if got[i] != r.ID {
			t.Errorf("row %d: window %s, whole %s", i, got[i], r.ID)
		}
	}
	_, out, _ := runTasks(t, snap(), "tasks", "list", "--preset", "all", "--limit", "4", "--offset", "4")
	if !strings.Contains(out, "Task list  9 of 9") || !strings.Contains(out, "showing 5-8 of 9 matched") {
		t.Errorf("text names the window:\n%s", out)
	}
	_, out, _ = runTasks(t, snap(), "tasks", "list", "--preset", "all", "--offset", "40")
	if !strings.Contains(out, "no rows in this window of 9 matched") || len(strings.Split(strings.TrimSpace(out), "\n")) != 1 {
		t.Errorf("an offset past the end is an empty page:\n%s", out)
	}
	for _, args := range [][]string{{"--limit", "-1"}, {"--offset", "-2"}, {"--tree", "--limit", "3"}} {
		if code, _, errOut := runTasks(t, snap(), append([]string{"tasks", "list"}, args...)...); code != core.ExitUsage || !strings.Contains(errOut, "--limit") {
			t.Errorf("%v: code %d %q", args, code, errOut)
		}
	}
}
