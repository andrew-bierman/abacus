package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/adapters/lambe/module"
	"github.com/andrew-bierman/abacus/internal/beadslease"
	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

func run(t *testing.T, mods []core.Module, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	code = cli.Run(args, cli.Deps{
		Out: &o, Err: &e, Version: "test",
		Build:  func(cli.Options) *core.Registry { return core.NewRegistry(mods...) },
		RunTUI: func([]core.Entry, string) error { return nil },
	})
	return code, o.String(), e.String()
}

func ready(id string, checks ...core.Check) *modtest.Fake {
	return &modtest.Fake{IDStr: id, Det: core.Detection{State: core.Ready, Version: "v1"}, Checks: checks,
		Stat: core.Status{Summary: "1 runs", Lines: []string{"T-1 running"}}}
}

type doc struct {
	Version string `json:"version"`
	Modules []struct {
		ID        string         `json:"id"`
		Detection core.Detection `json:"detection"`
		Checks    []core.Check   `json:"checks"`
		Status    *core.Status   `json:"status"`
	} `json:"modules"`
}

func parse(t *testing.T, s string) doc {
	t.Helper()
	var d doc
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		t.Fatalf("invalid JSON %q: %v", s, err)
	}
	return d
}

func TestDoctorOKExitsZeroWithJSON(t *testing.T) {
	code, out, _ := run(t, []core.Module{ready("a", core.Check{Name: "c", Status: core.StatusOK})}, "doctor", "--json")
	d := parse(t, out)
	if code != 0 || len(d.Modules) != 1 || d.Modules[0].Checks[0].Status != "ok" {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestDoctorDemoText(t *testing.T) {
	for _, mode := range []string{"flag", "env"} {
		t.Run(mode, func(t *testing.T) {
			args := []string{"doctor"}
			if mode == "flag" {
				t.Setenv("ABACUS_DEMO", "")
				args = append(args, "--demo")
			} else {
				t.Setenv("ABACUS_DEMO", "1")
			}
			var out, errOut bytes.Buffer
			code := cli.Run(args, cli.Deps{Out: &out, Err: &errOut, Build: func(cli.Options) *core.Registry {
				t.Error("demo Doctor built providers")
				return core.NewRegistry(ready("fixture"))
			}})
			want := "You're exploring sample data in demo mode.\nRun abacus doctor outside demo mode to check your providers.\n"
			if code != 0 || out.String() != want || errOut.Len() != 0 {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
			}
		})
	}
}

func TestFailExitsOneWarnAndSkipDoNot(t *testing.T) {
	mods := func(s core.CheckStatus) []core.Module {
		return []core.Module{ready("a", core.Check{Name: "c", Status: s})}
	}
	for s, want := range map[core.CheckStatus]int{core.StatusFail: 1, core.StatusWarn: 0, core.StatusSkip: 0} {
		if code, _, _ := run(t, mods(s), "doctor"); code != want {
			t.Errorf("%s: exit %d, want %d", s, code, want)
		}
	}
}

func TestNothingDetectedIsExitZeroAndEmptyModules(t *testing.T) {
	absent := &modtest.Fake{IDStr: "a", Det: core.Detection{State: core.Absent}}
	for _, cmd := range []string{"doctor", "status"} {
		code, out, _ := run(t, []core.Module{absent}, cmd)
		if code != 0 || !strings.Contains(out, "no Beads tools detected") {
			t.Fatalf("%s text: code=%d out=%q", cmd, code, out)
		}
		code, out, _ = run(t, []core.Module{absent}, cmd, "--json")
		if d := parse(t, out); code != 0 || d.Modules == nil || len(d.Modules) != 0 {
			t.Fatalf("%s json: code=%d out=%s", cmd, code, out)
		}
	}
}

func TestVersionJSONListsEveryModuleState(t *testing.T) {
	absent := &modtest.Fake{IDStr: "b", Det: core.Detection{State: core.Absent}}
	code, out, _ := run(t, []core.Module{ready("a"), absent}, "version", "--json")
	d := parse(t, out)
	if code != 0 || d.Version != "test" || len(d.Modules) != 2 || d.Modules[0].Detection.Version != "v1" || d.Modules[1].Detection.State != core.Absent {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestBadFlagAndUnknownCommandExitTwo(t *testing.T) {
	for _, args := range [][]string{{"doctor", "--nope"}, {"frobnicate"}} {
		if code, _, _ := run(t, nil, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}

// No arguments prints a short quick-start on stdout, nothing on stderr, exit 0.
func TestNoArgumentsPrintsUsageAndExitsZero(t *testing.T) {
	code, out, errOut := run(t, nil)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(out, "abacus tui --demo") || !strings.Contains(out, "abacus --help") {
		t.Fatalf("no-arg output missing demo or --help hint: %q", out)
	}
	if strings.Contains(out, "create your workspace") {
		t.Fatalf("no-arg output still mentions create your workspace: %q", out)
	}
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) > 15 {
		t.Fatalf("no-arg output too long (%d lines): %q", len(lines), out)
	}
}

func TestIncompatibleIsWarnAndExitZero(t *testing.T) {
	inc := &modtest.Fake{IDStr: "a", Det: core.Detection{State: core.Incompatible, Detail: "api_version 2 unsupported"}}
	code, out, _ := run(t, []core.Module{inc}, "doctor", "--json")
	d := parse(t, out)
	if code != 0 || len(d.Modules) != 1 || d.Modules[0].Checks[0].Status != "warn" {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestStatusUnavailableCarriesReasonAndExitsZero(t *testing.T) {
	m := ready("a")
	m.Stat = core.Status{Unavailable: "state API disabled"}
	code, out, _ := run(t, []core.Module{m}, "status", "--json")
	d := parse(t, out)
	if code != 0 || d.Modules[0].Status.Unavailable != "state API disabled" {
		t.Fatalf("code=%d out=%s", code, out)
	}
	if code, out, _ = run(t, []core.Module{m}, "status"); code != 0 || !strings.Contains(out, "state unavailable: state API disabled") {
		t.Fatalf("text: code=%d out=%q", code, out)
	}
}

type scripted struct{ resp map[string]string }

func (s scripted) Run(_ context.Context, _ string, args ...string) ([]byte, int, error) {
	k := strings.Join(args, " ")
	exit := 0
	if strings.HasPrefix(k, "doctor") {
		exit = 1
	}
	return []byte(s.resp[k]), exit, nil
}

// An unconfigured Lambe reports a failing config check; the umbrella passes it through.
func TestLambeConfigFailPassesThroughAndExitsOne(t *testing.T) {
	lm := lambe.New(lambe.Options{
		Runner:   scripted{resp: map[string]string{"version --json": `{"version":"v0.10.0","api_version":1}`, "doctor -json": `[{"name":"config","status":"fail","detail":"no config"}]`}},
		LookPath: func(string) (string, error) { return "/fake/lambe", nil },
	})
	code, out, _ := run(t, []core.Module{lm}, "doctor")
	if code != 1 || !strings.Contains(out, "no config") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func tuiEntries(t *testing.T, mods ...core.Module) []core.Entry {
	t.Helper()
	var got []core.Entry
	var o, e bytes.Buffer
	cli.Run([]string{"tui"}, cli.Deps{Out: &o, Err: &e, Version: "t",
		Build:  func(cli.Options) *core.Registry { return core.NewRegistry(mods...) },
		RunTUI: func(en []core.Entry, _ string) error { got = en; return nil }})
	return got
}

func ids(en []core.Entry) string {
	var s []string
	for _, e := range en {
		s = append(s, e.Module.ID()+":"+string(e.Detection.State))
	}
	return strings.Join(s, ",")
}

// Broken and incompatible tools are handed to the TUI so it can show them as dimmed tabs, as
// long as at least one tool is ready; absent ones are the TUI's to skip.
func TestTUICommandPassesAllDetectedEntriesWhenSomethingIsReady(t *testing.T) {
	broken := &modtest.Fake{IDStr: "b", Det: core.Detection{State: core.Broken}}
	incompat := &modtest.Fake{IDStr: "c", Det: core.Detection{State: core.Incompatible}}
	absent := &modtest.Fake{IDStr: "d", Det: core.Detection{State: core.Absent}}
	got := ids(tuiEntries(t, ready("a"), broken, incompat, absent))
	if got != "a:ready,b:broken,c:incompatible,d:absent" {
		t.Fatalf("entries = %s", got)
	}
}

// Domains never disappear, so the TUI always gets every entry: with nothing ready it shows
// each domain as not connected.
func TestTUICommandPassesEntriesEvenWhenNothingIsReady(t *testing.T) {
	broken := &modtest.Fake{IDStr: "b", Det: core.Detection{State: core.Broken}}
	if got := ids(tuiEntries(t, broken)); got != "b:broken" {
		t.Fatalf("entries = %s", got)
	}
}

func TestTUIFailureAndMissingRunnerExitOne(t *testing.T) {
	build := func(cli.Options) *core.Registry { return core.NewRegistry(ready("a")) }
	var o, e bytes.Buffer
	code := cli.Run([]string{"tui"}, cli.Deps{Out: &o, Err: &e, Version: "t", Build: build,
		RunTUI: func([]core.Entry, string) error { return errors.New("no terminal") }})
	if code != 1 || !strings.Contains(e.String(), "tui: no terminal") {
		t.Fatalf("runner error: code=%d stderr=%q", code, e.String())
	}
	if code := cli.Run([]string{"tui"}, cli.Deps{Out: &o, Err: &e, Version: "t", Build: build}); code != 1 {
		t.Fatalf("nil runner: code=%d, want 1", code)
	}
}

func TestJSONOutputCarriesSchemaVersionForNativeClients(t *testing.T) {
	for _, cmd := range []string{"version", "doctor", "status"} {
		_, out, _ := run(t, []core.Module{ready("a")}, cmd, "--json")
		var raw map[string]any
		if err := json.Unmarshal([]byte(out), &raw); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
		if raw["schema_version"] != float64(1) {
			t.Errorf("%s --json schema_version = %v, want 1", cmd, raw["schema_version"])
		}
	}
}

func TestStatusJSONListsBothModulesAndExitsZero(t *testing.T) {
	bl := beadslease.New(beadslease.Options{
		Runner: scripted{resp: map[string]string{
			"version":     "beads-lease 0.1.0 — the fleet's keeper of leases\n",
			"--json list": `{"schemaVersion":1,"ok":true,"leases":[{"resource":"resource:bench","holder":"a","state":"held"},{"resource":"resource:slot","state":"free"}]}`,
		}},
		LookPath: func(string) (string, error) { return "/fake/beads-lease", nil },
	})
	code, out, _ := run(t, []core.Module{ready("lambe"), bl}, "status", "--json")
	d := parse(t, out)
	if code != 0 || len(d.Modules) != 2 || d.Modules[1].ID != "beads-lease" ||
		d.Modules[1].Status == nil || d.Modules[1].Status.Summary != "1 held, 0 stale, 1 free" {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestVersionTextNeverPrintsControlCharactersFromATool(t *testing.T) {
	hostile := &modtest.Fake{IDStr: "h", Det: core.Detection{State: core.Ready, Version: "1.0\x1b[2J"}}
	_, out, _ := run(t, []core.Module{hostile}, "version")
	if strings.ContainsRune(out, 0x1b) {
		t.Fatalf("escape reached the terminal output: %q", out)
	}
}

func TestBrokenToolFailsDoctorThroughTheCLI(t *testing.T) {
	broken := &modtest.Fake{IDStr: "b", Det: core.Detection{State: core.Broken, Detail: "version exited 2"}}
	code, out, _ := run(t, []core.Module{broken}, "doctor")
	if code != 1 || !strings.Contains(out, "tool ") || !strings.Contains(out, "version exited 2") {
		t.Fatalf("code=%d out=%q", code, out)
	}
	code, out, _ = run(t, []core.Module{broken}, "status")
	if code != 0 || !strings.Contains(out, "broken") {
		t.Fatalf("status must list a broken tool and still exit 0: code=%d out=%q", code, out)
	}
}

func TestStatusLabelsATrackerSubsetSourceInTextAndJSON(t *testing.T) {
	m := ready("a")
	m.Stat = core.Status{Summary: "2 runs (tracker subset)", Source: "tracker subset", Lines: []string{"T-1  running  ?"}}
	_, out, _ := run(t, []core.Module{m}, "status")
	if !strings.Contains(out, "source: tracker subset") {
		t.Fatalf("text status must label the source:\n%s", out)
	}
	_, out, _ = run(t, []core.Module{m}, "status", "--json")
	if !strings.Contains(out, `"source": "tracker subset"`) && !strings.Contains(out, `"source":"tracker subset"`) {
		t.Fatalf("json status must carry the source:\n%s", out)
	}
	live := ready("b")
	live.Stat = core.Status{Summary: "1 runs"}
	_, out, _ = run(t, []core.Module{live}, "status")
	if strings.Contains(out, "source:") {
		t.Fatalf("a live status carries no source line:\n%s", out)
	}
}

func TestTUITabFlagPassesTheLowerCasedTabAndRefusesAnythingElse(t *testing.T) {
	build := func(cli.Options) *core.Registry { return core.NewRegistry(ready("a")) }
	for _, tab := range []string{"board", "Tasks", "LEASES", "queues", "agents", "doctor"} {
		var got string
		var o, e bytes.Buffer
		code := cli.Run([]string{"tui", "--tab", tab}, cli.Deps{Out: &o, Err: &e, Version: "t", Build: build, RunTUI: func(_ []core.Entry, tb string) error { got = tb; return nil }})
		if code != 0 || got != strings.ToLower(tab) {
			t.Errorf("%s: code=%d tab=%q %q", tab, code, got, e.String())
		}
	}
	for _, args := range [][]string{{"tui", "--tab", "nope"}, {"tui", "--tab", "../x"}, {"status", "--tab", "board"}, {"doctor", "--tab", "tasks"}} {
		var ran bool
		var o, e bytes.Buffer
		code := cli.Run(args, cli.Deps{Out: &o, Err: &e, Version: "t", Build: build, RunTUI: func([]core.Entry, string) error { ran = true; return nil }})
		if code != core.ExitUsage || ran || !strings.Contains(e.String(), "-tab") {
			t.Errorf("%v: code=%d ran=%v %q", args, code, ran, e.String())
		}
	}
	// Without the flag the tab is empty: the first tab.
	got := "x"
	var o, e bytes.Buffer
	cli.Run([]string{"tui"}, cli.Deps{Out: &o, Err: &e, Version: "t", Build: build, RunTUI: func(_ []core.Entry, tb string) error { got = tb; return nil }})
	if got != "" {
		t.Errorf("%q", got)
	}
}

func TestConfigSetAgentCommandIsAuditedAndShownBack(t *testing.T) {
	dir := t.TempDir()
	au := &auditRec{}
	var o, e bytes.Buffer
	d := cli.Deps{Out: &o, Err: &e, Version: "t", Config: core.ConfigStore{Path: dir + "/c.json"}, Audit: au}
	code := cli.Run([]string{"config", "set", "agent_command", `["claude","Work on {task_id}: {title}"]`}, d)
	if code != 0 || !strings.Contains(o.String(), `work on this will run: claude "Work on {task_id}: {title}"`) {
		t.Fatalf("%d %q %q", code, o.String(), e.String())
	}
	if len(au.lines) != 2 || au.lines[0].Phase != "attempt" || au.lines[1].Phase != "ok" || au.lines[0].Domain != "config" || au.lines[0].Argv[0] != "claude" {
		t.Fatalf("%+v", au.lines)
	}
	// A failed audit stops the change.
	au2 := &auditRec{err: errors.New("disk full")}
	o.Reset()
	d.Audit = au2
	if code := cli.Run([]string{"config", "set", "agent_command", `["other"]`}, d); code == 0 {
		t.Fatal("fail closed")
	}
	if v, _ := d.Config.Load(); len(v.AgentCommand) != 2 {
		t.Fatalf("not changed: %v", v.AgentCommand)
	}
	// Other keys are not audited.
	au3 := &auditRec{}
	d.Audit = au3
	cli.Run([]string{"config", "set", "actor", "me"}, d)
	if len(au3.lines) != 0 {
		t.Fatalf("%+v", au3.lines)
	}
}

type auditRec struct {
	lines []core.AuditEntry
	err   error
}

func (a *auditRec) Record(e core.AuditEntry) error {
	if a.err != nil {
		return a.err
	}
	a.lines = append(a.lines, e)
	return nil
}
