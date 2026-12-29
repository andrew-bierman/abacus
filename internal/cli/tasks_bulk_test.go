package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
	"github.com/andrew-bierman/abacus/internal/query"
)

type batchAudit struct{ lines []core.AuditEntry }

func (a *batchAudit) Record(e core.AuditEntry) error { a.lines = append(a.lines, e); return nil }

func runBulk(t *testing.T, stdin string, m *editMod, args ...string) (int, string, string, *batchAudit) {
	t.Helper()
	var o, e bytes.Buffer
	au := &batchAudit{}
	code := cli.Run(append([]string{"tasks", "bulk"}, args...), cli.Deps{Out: &o, Err: &e, In: strings.NewReader(stdin), Audit: au, Version: "t",
		Build: func(cli.Options) *core.Registry { return core.NewRegistry(m) }})
	return code, o.String(), e.String(), au
}

func TestBulkDryRunListsEveryTaskAndCommandAndRunsNothing(t *testing.T) {
	m := newEditMod()
	code, out, errOut, au := runBulk(t, "", m, "--ids", "t-1,t-2,t-3", "--op", "priority", "--value", "0", "--dry-run")
	if code != 0 || len(m.ran) != 0 || len(au.lines) != 0 {
		t.Fatalf("code=%d ran=%v audit=%d err=%s", code, m.ran, len(au.lines), errOut)
	}
	for _, want := range []string{"set the priority to 0 on 3 tasks", "t-1  one", "priority 2 -> 0", "command: bd priority t-1 P0", "command: bd priority t-3 P0"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
}

func TestBulkDryRunJSONIsTyped(t *testing.T) {
	_, out, _, _ := runBulk(t, "", newEditMod(), "--ids", "t-1,t-2", "--op", "close", "--dry-run", "--json")
	var d struct {
		SchemaVersion int  `json:"schema_version"`
		DryRun        bool `json:"dry_run"`
		Items         []struct {
			ID   string   `json:"id"`
			Argv []string `json:"argv"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil || d.SchemaVersion != 1 || !d.DryRun || len(d.Items) != 2 || d.Items[1].ID != "t-2" || len(d.Items[1].Argv) == 0 {
		t.Fatalf("%v %s", err, out)
	}
}

func TestBulkYesAppliesEveryTaskAuditedUnderOneBatch(t *testing.T) {
	m := newEditMod()
	code, out, errOut, au := runBulk(t, "", m, "--ids", "t-1, t-2,t-3", "--op", "label-add", "--value", "bug", "--yes")
	if code != 0 || len(m.ran) != 3 || len(au.lines) != 6 || !strings.Contains(out, "3 of 3 applied") {
		t.Fatalf("code=%d ran=%d audit=%d out=%s err=%s", code, len(m.ran), len(au.lines), out, errOut)
	}
	b := au.lines[0].Batch
	for _, l := range au.lines {
		if b == "" || l.Batch != b {
			t.Errorf("every line carries the batch id: %+v", l)
		}
	}
	if !strings.Contains(out, b) {
		t.Errorf("the batch id is printed: %s", out)
	}
}

func TestBulkASkippedTaskIsReportedAndExitsNonZero(t *testing.T) {
	m := newEditMod()
	m.changeAfter = 4 // three reads to plan, then t-1 is read again; from the next read on a task has moved
	m.again = core.Task{Title: "one", Status: "in_progress", Priority: 2}
	code, out, _, _ := runBulk(t, "", m, "--ids", "t-1,t-2,t-3", "--op", "close", "--yes")
	if code != 1 || len(m.ran) != 1 || !strings.Contains(out, "skipped") || !strings.Contains(out, "1 of 3 applied, 2 skipped") {
		t.Fatalf("code=%d ran=%d\n%s", code, len(m.ran), out)
	}
}

func TestBulkAsksFirstAndOnlyYesProceeds(t *testing.T) {
	for stdin, want := range map[string]int{"y\n": 3, "n\n": 0, "": 0} {
		m := newEditMod()
		code, _, errOut, _ := runBulk(t, stdin, m, "--ids", "t-1,t-2,t-3", "--op", "close")
		if len(m.ran) != want || (want == 0 && code == 0) || !strings.Contains(errOut, "[y/N]") {
			t.Errorf("stdin %q: ran=%d code=%d err=%q", stdin, len(m.ran), code, errOut)
		}
	}
}

func TestBulkUsageErrorsExitTwoAndRunNothing(t *testing.T) {
	var many []string
	for i := 0; i < core.MaxBulk+1; i++ {
		many = append(many, "t-"+string(rune('a'+i)))
	}
	bad := map[string][]string{
		"no ids":         {"--op", "close"},
		"no op":          {"--ids", "t-1"},
		"bad op":         {"--ids", "t-1", "--op", "delete"},
		"too many":       {"--ids", strings.Join(many, ","), "--op", "close", "--yes"},
		"bad id":         {"--ids", "t-1,--force", "--op", "close", "--yes"},
		"priority text":  {"--ids", "t-1", "--op", "priority", "--value", "high"},
		"priority 9":     {"--ids", "t-1", "--op", "priority", "--value", "9"},
		"status closed":  {"--ids", "t-1", "--op", "status", "--value", "closed"},
		"label space":    {"--ids", "t-1", "--op", "label-add", "--value", "a b"},
		"assign nothing": {"--ids", "t-1", "--op", "assign"},
		"assign both":    {"--ids", "t-1", "--op", "assign", "--value", "ada", "--clear"},
		"close value":    {"--ids", "t-1", "--op", "close", "--value", "x"},
		"json alone":     {"--ids", "t-1", "--op", "close", "--json"},
		"stray arg":      {"--ids", "t-1", "--op", "close", "extra"},
		"ids and query":  {"--ids", "t-1", "--query", "status:open", "--op", "close", "--yes"},
		"ids and q":      {"--ids", "t-1", "-q", "status:open", "--op", "close", "--yes"},
		"empty ids, q":   {"--ids", "", "--query", "status:open", "--op", "close", "--yes"},
		"bad query":      {"--query", "nofield:x", "--op", "close", "--yes"},
		"empty query":    {"--query", "", "--op", "close", "--yes"},
		"blank query":    {"--query", "  ", "--op", "close", "--yes"},
		"bad preset":     {"--query", "status:open", "--preset", "mine", "--op", "close", "--yes"},
		"limit 0":        {"--query", "status:open", "--limit", "0", "--op", "close", "--yes"},
		"limit over cap": {"--query", "status:open", "--limit", "26", "--op", "close", "--yes"},
		"offset below 0": {"--query", "status:open", "--offset", "-1", "--op", "close", "--yes"},
		"ids limit":      {"--ids", "t-1", "--limit", "5", "--op", "close", "--yes"},
		"ids offset":     {"--ids", "t-1", "--offset", "0", "--op", "close", "--yes"},
		"ids preset":     {"--ids", "t-1", "--preset", "all", "--op", "close", "--yes"},
	}
	for name, args := range bad {
		m := newEditMod()
		code, _, _, au := runBulk(t, "", m, args...)
		if code != 2 || len(m.ran) != 0 || len(au.lines) != 0 || m.reads != 0 || m.snaps != 0 {
			t.Errorf("%s: code=%d ran=%d reads=%d snapshots=%d", name, code, len(m.ran), m.reads, m.snaps)
		}
	}
}

func TestBulkRefusesWhenATaskCannotBeReadFirst(t *testing.T) {
	m := newEditMod()
	m.readErr = errors.New("gone")
	code, _, errOut, _ := runBulk(t, "", m, "--ids", "t-1", "--op", "close", "--yes")
	if code != 1 || len(m.ran) != 0 || !strings.Contains(errOut, "could not read") {
		t.Fatalf("code=%d err=%s", code, errOut)
	}
}

func TestBulkYesJSONPrintsTheTypedReport(t *testing.T) {
	m := newEditMod()
	m.changeAfter = 4 // t-1 is applied, the other two moved after the plan
	m.again = core.Task{Title: "one", Status: "in_progress", Priority: 2}
	code, out, _, _ := runBulk(t, "", m, "--ids", "t-1,t-2,t-3", "--op", "close", "--yes", "--json")
	var r struct {
		SchemaVersion int    `json:"schema_version"`
		BatchID       string `json:"batch_id"`
		Op            string `json:"op"`
		Applied       int    `json:"applied"`
		Skipped       int    `json:"skipped"`
		Items         []struct {
			ID      string `json:"id"`
			Outcome string `json:"outcome"`
			Detail  string `json:"detail"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if code != 1 || r.SchemaVersion != 1 || !strings.HasPrefix(r.BatchID, "batch-") || r.Op != "close" || r.Applied != 1 || r.Skipped != 2 || len(r.Items) != 3 ||
		r.Items[0].Outcome != "applied" || r.Items[1].Outcome != "skipped" || r.Items[1].Detail == "" {
		t.Errorf("code=%d %+v", code, r)
	}
}

// probeMod can answer a re-read with another id or another priority.
type probeMod struct {
	*editMod
	alias  map[string]string // requested id -> the id the tracker resolves it to
	lowPri map[string]bool
}

func (m *probeMod) ReadTask(ctx context.Context, id string) (core.Task, error) {
	t, err := m.editMod.ReadTask(ctx, id)
	if a, ok := m.alias[id]; ok {
		t.ID = a
	}
	if m.lowPri[id] {
		t.Priority = 0
	}
	return t, err
}

func runProbe(t *testing.T, stdin string, m *probeMod, args ...string) (int, string, string, *batchAudit) {
	t.Helper()
	var o, e bytes.Buffer
	au := &batchAudit{}
	code := cli.Run(append([]string{"tasks", "bulk"}, args...), cli.Deps{Out: &o, Err: &e, In: strings.NewReader(stdin), Audit: au, Version: "t",
		Build: func(cli.Options) *core.Registry { return core.NewRegistry(m) }})
	return code, o.String(), e.String(), au
}

func TestBulkRefusesAPrefixOrAliasThatResolvesToAnotherId(t *testing.T) {
	m := &probeMod{editMod: newEditMod(), alias: map[string]string{"t-": "t-1"}}
	code, _, errOut, au := runProbe(t, "", m, "--ids", "t-,t-1", "--op", "close", "--yes")
	if code != 2 || len(m.ran) != 0 || len(au.lines) != 0 || !strings.Contains(errOut, "not a whole task id") {
		t.Errorf("code=%d ran=%d err=%s", code, len(m.ran), errOut)
	}
}

func TestBulkPlanTimeSkipsAreInTheReportAndTheExitCode(t *testing.T) {
	m := &probeMod{editMod: newEditMod(), lowPri: map[string]bool{"t-2": true}}
	code, out, _, _ := runProbe(t, "", m, "--ids", "t-1,t-2,t-3", "--op", "priority", "--value", "0", "--yes", "--json")
	var r struct {
		Applied int `json:"applied"`
		Skipped int `json:"skipped"`
		Items   []struct {
			ID, Outcome string
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || code != 1 || r.Applied != 2 || r.Skipped != 1 || len(r.Items) != 3 || r.Items[2].ID != "t-2" || r.Items[2].Outcome != "skipped" {
		t.Errorf("code=%d %v %+v\n%s", code, err, r, out)
	}
}

// queryMod is a tracker of any size: a query reads its issues, and every planned command is counted.
type queryMod struct {
	*editMod
	issues []core.TaskIssue
	built  int
}

func (m *queryMod) Snapshot(context.Context) (core.TaskSnapshot, error) {
	m.snaps++
	return core.TaskSnapshot{Issues: m.issues}, nil
}

func (m *queryMod) BuildTaskArgv(ch core.TaskChange) ([]string, error) {
	m.built++
	return m.editMod.BuildTaskArgv(ch)
}

// newQueryMod has n open tasks labeled sprint, q-01 to q-NN, and one closed one.
func newQueryMod(n int) *queryMod {
	m := &queryMod{editMod: newEditMod()}
	for i := 1; i <= n; i++ {
		m.issues = append(m.issues, core.TaskIssue{ID: fmt.Sprintf("q-%02d", i), Title: "task", Status: "open", Priority: 2, Labels: []string{"sprint"}})
	}
	m.issues = append(m.issues, core.TaskIssue{ID: "q-done", Title: "task", Status: "closed", Priority: 2, Labels: []string{"sprint"}})
	return m
}

func bulkQuery(t *testing.T, m core.Module, args ...string) (int, string, string, *memAudit) {
	t.Helper()
	return runIn(t, "", []core.Module{m}, append([]string{"tasks", "bulk"}, args...)...)
}

func bulkIDs(t *testing.T, out string) []string {
	t.Helper()
	var d core.BulkDryRun
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil || d.SchemaVersion != 1 || !d.DryRun || d.PlanDigest == "" {
		t.Fatalf("not a bulk dry run: %v\n%s", err, out)
	}
	var ids []string
	for _, it := range d.Items {
		ids = append(ids, it.ID)
	}
	return ids
}

func TestBulkQueryPlansTheSameAsTheSameIds(t *testing.T) {
	op := []string{"--op", "priority", "--value", "0", "--dry-run"}
	byIDs := append([]string{"--ids", "t-1,t-2,t-3"}, op...)
	byQuery := append([]string{"--query", "status:open"}, op...)

	_, want, _, _ := runBulk(t, "", newEditMod(), append(slices.Clone(byIDs), "--json")...)
	for _, args := range [][]string{byQuery, append([]string{"-q", "status:open"}, op...)} {
		code, got, errOut, _ := runBulk(t, "", newEditMod(), append(slices.Clone(args), "--json")...)
		if code != 0 || got != want {
			t.Errorf("%v: code=%d err=%s\n got %s\nwant %s", args, code, errOut, got, want)
		}
	}

	_, want, _, _ = runBulk(t, "", newEditMod(), byIDs...)
	code, got, errOut, _ := runBulk(t, "", newEditMod(), byQuery...)
	line, plan, _ := strings.Cut(got, "\n")
	if code != 0 || plan != want {
		t.Errorf("code=%d err=%s\n got %s\nwant %s", code, errOut, plan, want)
	}
	for _, w := range []string{"status:open", "3 tasks matched", "taking 1-3"} {
		if !strings.Contains(line, w) {
			t.Errorf("the first line lacks %q: %s", w, line)
		}
	}
}

func TestBulkQueryTakesTheRowsTasksListPrints(t *testing.T) {
	for _, preset := range [][]string{nil, {"--preset", "closed"}, {"--preset", "all"}} {
		m := newQueryMod(4)
		m.issues[2].Priority = 0 // the most urgent is listed first
		_, out, _, _ := runIn(t, "", []core.Module{m}, append([]string{"tasks", "list", "--query", "label:sprint", "--json"}, preset...)...)
		var l struct {
			Rows []struct {
				ID string `json:"id"`
			} `json:"rows"`
		}
		if err := json.Unmarshal([]byte(out), &l); err != nil || len(l.Rows) == 0 {
			t.Fatalf("%v: %v %s", preset, err, out)
		}
		var want []string
		for _, r := range l.Rows {
			want = append(want, r.ID)
		}
		code, out, errOut, _ := bulkQuery(t, m, append([]string{"--query", "label:sprint", "--op", "label-add", "--value", "bug", "--dry-run", "--json"}, preset...)...)
		if code != 0 {
			t.Fatalf("%v: code=%d %s", preset, code, errOut)
		}
		if got := bulkIDs(t, out); !slices.Equal(got, want) {
			t.Errorf("%v: bulk takes %v, the list shows %v", preset, got, want)
		}
	}
}

func TestBulkQueryOverTheCapIsRefusedWithTheCountBeforeAnyRead(t *testing.T) {
	for _, extra := range [][]string{{"--yes"}, {"--dry-run"}, {"--yes", "--offset", "25"}} {
		m := newQueryMod(40)
		code, out, errOut, au := bulkQuery(t, m, append([]string{"--query", "label:sprint", "--op", "close", "--json"}, extra...)...)
		if code != 1 || errorCode(out) != "refused" || !strings.Contains(errOut, "40 tasks") || !strings.Contains(errOut, "--limit 25 [--offset N]") {
			t.Errorf("%v: code=%d out=%s err=%s", extra, code, out, errOut)
		}
		if m.reads != 0 || m.built != 0 || len(m.ran) != 0 || au.n != 0 {
			t.Errorf("%v: reads=%d built=%d ran=%d audit=%d", extra, m.reads, m.built, len(m.ran), au.n)
		}
	}
	// exactly the cap needs no flag
	m := newQueryMod(core.MaxBulk)
	code, out, errOut, _ := bulkQuery(t, m, "--query", "label:sprint", "--op", "close", "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("code=%d err=%s", code, errOut)
	}
	if n := len(bulkIDs(t, out)); n != core.MaxBulk {
		t.Errorf("%d tasks planned", n)
	}
}

func TestBulkQueryLimitAndOffsetTakeOneWindow(t *testing.T) {
	m := newQueryMod(40)
	args := []string{"--query", "label:sprint", "--limit", "25", "--offset", "25", "--op", "label-add", "--value", "bug"}
	_, out, _, _ := bulkQuery(t, m, append(slices.Clone(args), "--dry-run", "--json")...)
	ids := bulkIDs(t, out)
	if len(ids) != 15 || ids[0] != "q-26" || ids[14] != "q-40" {
		t.Errorf("the second window is %v", ids)
	}
	code, out, errOut, au := bulkQuery(t, m, append(slices.Clone(args), "--yes")...)
	if code != 0 || len(m.ran) != 15 || au.n != 30 || !strings.Contains(out, "40 tasks matched, taking 26-40") || !strings.Contains(out, "15 of 15 applied") {
		t.Errorf("code=%d ran=%d audit=%d err=%s\n%s", code, len(m.ran), au.n, errOut, out)
	}

	m = newQueryMod(40)
	code, out, errOut, _ = bulkQuery(t, m, "--query", "label:sprint", "--limit", "25", "--offset", "40", "--op", "close", "--yes", "--json")
	if code != 1 || errorCode(out) != "refused" || !strings.Contains(errOut, "40 tasks") || m.reads != 0 || len(m.ran) != 0 {
		t.Errorf("past the end: code=%d reads=%d ran=%d err=%s", code, m.reads, len(m.ran), errOut)
	}
}

func TestBulkQueryThatMatchesNothingIsRefused(t *testing.T) {
	m := newQueryMod(3)
	code, out, errOut, au := bulkQuery(t, m, "--query", "label:nothere", "--op", "close", "--yes", "--json")
	if code != 1 || errorCode(out) != "refused" || !strings.Contains(errOut, "no task matches the query label:nothere") || m.reads != 0 || len(m.ran) != 0 || au.n != 0 {
		t.Errorf("code=%d reads=%d ran=%d out=%s err=%s", code, m.reads, len(m.ran), out, errOut)
	}
}

func TestBulkBadQueryPrintsTheParsersMessage(t *testing.T) {
	_, perr := query.Parse("nofield:x")
	if perr == nil {
		t.Fatal("the query parses")
	}
	code, _, errOut, _ := runBulk(t, "", newEditMod(), "--query", "nofield:x", "--op", "close", "--dry-run")
	if code != 2 || !strings.Contains(errOut, "bad query: "+perr.Error()) {
		t.Errorf("code=%d err=%s", code, errOut)
	}
}

func TestBulkQueryDigestFollowsTheMatches(t *testing.T) {
	args := []string{"--query", "label:sprint", "--op", "close"}
	_, out, _, _ := bulkQuery(t, newQueryMod(3), append(slices.Clone(args), "--dry-run", "--json")...)
	d := digestOf(t, out)
	for name, n := range map[string]int{"one joined": 4, "one left": 2, "none left": 0, "over the cap": 40} {
		m := newQueryMod(n)
		code, out, _, au := bulkQuery(t, m, append(slices.Clone(args), "--yes", "--json", "--expect-digest", d)...)
		if code != 1 || errorCode(out) != "changed" || len(m.ran) != 0 || au.n != 0 {
			t.Errorf("%s: code=%d ran=%d out=%s", name, code, len(m.ran), out)
		}
	}
	m := newQueryMod(3)
	code, out, errOut, _ := bulkQuery(t, m, append(slices.Clone(args), "--yes", "--json", "--expect-digest", d)...)
	if code != 0 || len(m.ran) != 3 || digestOf(t, out) != d {
		t.Errorf("code=%d ran=%d out=%s err=%s", code, len(m.ran), out, errOut)
	}
}

// With no tracker in reach the task list is every project's (ids are qualified, rows carry their project). A batch
// changes one tracker, so the refusal names --project and never the cap, however many match.
func TestBulkQueryOverEveryProjectAsksWhichOne(t *testing.T) {
	for _, extra := range [][]string{nil, {"--limit", "25"}, {"--dry-run"}} {
		m := newQueryMod(0)
		m.issues = nil
		for i := 1; i <= 40; i++ {
			m.issues = append(m.issues, core.TaskIssue{ID: core.QualifiedID("web", fmt.Sprintf("q-%02d", i)), Workspace: "web", Title: "task", Status: "open", Priority: 2, Labels: []string{"sprint"}})
		}
		args := append([]string{"--query", "label:sprint", "--op", "close", "--json"}, extra...)
		if !slices.Contains(extra, "--dry-run") {
			args = append(args, "--yes")
		}
		code, out, errOut, au := bulkQuery(t, m, args...)
		if code != 1 || errorCode(out) != "refused" || !strings.Contains(errOut, "--project NAME") || strings.Contains(errOut, "--limit 25") {
			t.Errorf("%v: code=%d out=%s err=%s", extra, code, out, errOut)
		}
		if m.reads != 0 || m.built != 0 || len(m.ran) != 0 || au.n != 0 {
			t.Errorf("%v: reads=%d built=%d ran=%d audit=%d", extra, m.reads, m.built, len(m.ran), au.n)
		}
	}
}

// listOnlyMod shows tasks but cannot change them, as GitHub issues and a local file do.
type listOnlyMod struct{ *modtest.Fake }

func (listOnlyMod) Snapshot(context.Context) (core.TaskSnapshot, error) {
	return core.TaskSnapshot{Issues: []core.TaskIssue{{ID: "t-1", Title: "not the tracker's t-1", Status: "open"}}}, nil
}

func TestBulkQueryRefusesAListThatIsNotFromTheTracker(t *testing.T) {
	m := newEditMod()
	list := listOnlyMod{&modtest.Fake{IDStr: "list", Det: core.Detection{State: core.Ready, Version: "1"}}}
	code, out, errOut, au := runIn(t, "", []core.Module{list, m}, "tasks", "bulk", "--query", "status:open", "--op", "close", "--yes", "--json")
	if code != 1 || errorCode(out) != "unsupported" || !strings.Contains(errOut, "--ids") || m.reads != 0 || len(m.ran) != 0 || au.n != 0 {
		t.Errorf("code=%d reads=%d ran=%d out=%s err=%s", code, m.reads, len(m.ran), out, errOut)
	}
}
