package bd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// roleWarning is what bd 1.3.4 prints first in a repository that never set beads.role: one warning on three lines.
const roleWarning = "warning: beads.role not configured (GH#2950).\n  Fix: git config beads.role maintainer\n  Or:  git config beads.role contributor\n"

// bd prints a write's answer once it is saved; what fails after that (here the automatic export's git add, against a
// locked index) must not read as "not applied", which would invite a second comment or a second task.
func TestAWriteThatWasAnsweredAndThenFailedIsUnknown(t *testing.T) {
	dir := trackerDir(t)
	const gitAdd = "beads: auto-export warning: no Dolt remote configured.\nError: auto-export: git add failed: git index is locked\n"
	for name, c := range map[string]struct {
		argv      []string
		out, want string
	}{
		"comment": {[]string{"comment", "tt-1", "--json", "--", "hi"}, `{"id":"c1","issue_id":"tt-1","text":"hi"}`, "task's comments"},
		"create":  {[]string{"create", "--json", "--title=t"}, `{"id":"tt-9","title":"t","status":"open"}`, "new task"},
		"close":   {[]string{"close", "tt-1", "--json"}, "[" + issueTT1 + "]", "check the task"},
		"dep":     {[]string{"dep", "add", "tt-1", "tt-2", "--json"}, `{"issue_id":"tt-1","depends_on_id":"tt-2","status":"added"}`, "check the task"},
	} {
		m := splitMod(splitRun{c.argv[0]: {out: c.out, errOut: gitAdd, exit: 1}}, dir)
		_, err := m.RunTask(context.Background(), append([]string{"bd", "-C", dir}, c.argv...))
		if !errors.Is(err, core.ErrOutcomeUnknown) || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "git index is locked") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// an answer about another task proves nothing about this one
	m := splitMod(splitRun{"close": {out: `[{"id":"tt-2","status":"closed"}]`, errOut: "Error: refused\n", exit: 1}}, dir)
	if _, err := m.RunTask(context.Background(), []string{"bd", "-C", dir, "close", "tt-1", "--json"}); err == nil || errors.Is(err, core.ErrOutcomeUnknown) {
		t.Errorf("another task's answer: %v", err)
	}
}

// The lines under a warning are the warning's, not the reason bd failed.
func TestAWarningOfSeveralLinesDoesNotHideWhyBdFailed(t *testing.T) {
	dir := trackerDir(t)
	m := splitMod(splitRun{"update": {errOut: roleWarning + "Error resolving tt-1: no issue found matching \"tt-1\"\n", exit: 1}}, dir)
	_, err := m.RunTask(context.Background(), []string{"bd", "-C", dir, "update", "tt-1", "--json", "--title=x"})
	if err == nil || !strings.Contains(err.Error(), "no issue found") || strings.Contains(err.Error(), "git config") {
		t.Errorf("%v", err)
	}
}

// bd reopens only closed work: for anything else it exits 0, writes nothing and says so.
func TestReopenOfATaskThatIsNotClosedWroteNothing(t *testing.T) {
	dir := trackerDir(t)
	m := splitMod(splitRun{"reopen": {errOut: "tt-1 is not closed (status: in_progress); nothing to do\n"}}, dir)
	_, err := m.RunTask(context.Background(), []string{"bd", "-C", dir, "reopen", "tt-1", "--json"})
	if err == nil || errors.Is(err, core.ErrOutcomeUnknown) || !strings.Contains(err.Error(), "not closed") {
		t.Errorf("%v", err)
	}
}

// "database not found" is a broken tracker; only a missing issue is a missing issue.
func TestAMissingDatabaseIsNotAMissingIssue(t *testing.T) {
	dir := trackerDir(t)
	for errOut, want := range map[string]string{
		"Error: failed to open database: embeddeddolt: open db: Error 1049: database not found: a\n": "failed to open database",
		roleWarning + "Issue tt-1 not found\n":                                                       "issue not found?",
	} {
		_, err := splitMod(splitRun{"show": {errOut: errOut, exit: 1}}, dir).ReadTask(context.Background(), "tt-1")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", errOut, err, want)
		}
	}
}

// --json=false would have bd write and answer in prose, which reads as an unknown outcome.
func TestJSONIsAFlagWithoutAValue(t *testing.T) {
	for _, v := range []string{"--json=false", "--json=", "--json=true"} {
		for _, a := range [][]string{{"create", v, "--title=t"}, {"update", "tt-1", v, "--title=t"}, {"close", "tt-1", v}, {"reopen", "tt-1", v}} {
			if writeAllowed(a, "") {
				t.Errorf("allowed: %q", a)
			}
		}
	}
}

// switchRun points the session at another tracker while bd answers for the first.
type switchRun struct {
	splitRun
	mu    sync.Mutex
	ref   *core.TrackerRef
	to    string
	calls []string
}

func (s *switchRun) Run(ctx context.Context, name string, args ...string) ([]byte, int, error) {
	out, _, exit, err := s.RunSplit(ctx, name, args...)
	return out, exit, err
}

func (s *switchRun) RunSplit(ctx context.Context, name string, args ...string) ([]byte, []byte, int, error) {
	s.mu.Lock()
	s.calls = append(s.calls, strings.Join(args, " "))
	s.mu.Unlock()
	s.ref.Set(s.to)
	return s.splitRun.RunSplit(ctx, name, args...)
}

// What bd answered belongs to the tracker it ran on, whatever the session points at by the time it answers.
func TestATrackerSwitchDuringACallDoesNotChangeWhatItIsCheckedAgainst(t *testing.T) {
	a, b := trackerDir(t), trackerDir(t)
	during := func(r splitRun) (*Module, *switchRun) {
		sw := &switchRun{splitRun: r, ref: core.NewTrackerRef(a), to: b}
		m := New(Options{Runner: sw, LookPath: found, Ref: sw.ref})
		m.SetFound(core.Found{Bin: "/fake/bd"})
		return m, sw
	}
	ctx := context.Background()

	m, _ := during(splitRun{"export": {out: `{"_type":"issue","id":"tt-1","title":"t","status":"open"}` + "\n"}})
	if s, err := m.Snapshot(ctx); err != nil || s.Root != a || s.Tracker != filepath.Base(a) {
		t.Errorf("a snapshot of %s is labelled %q (%q): %v", a, s.Root, s.Tracker, err)
	}
	m, _ = during(splitRun{"comment": {out: `{"id":"c1","issue_id":"tt-1"}`}})
	if r, err := m.RunTask(ctx, []string{"bd", "-C", a, "comment", "tt-1", "--json", "--", "hi"}); err != nil || r.Status != "commented" {
		t.Errorf("comment: %+v %v", r, err)
	}
	m, _ = during(splitRun{"update": {exit: 13}})
	if _, err := m.RunTask(ctx, []string{"bd", "-C", a, "update", "tt-1", "--json", "--status=blocked", "--if-status=open"}); !errors.Is(err, core.ErrChanged) {
		t.Errorf("a stale guard: %v", err)
	}
	m, _ = during(splitRun{"close": {out: `[{"id":"tt-2","status":"closed"}]`}})
	if _, err := m.RunTask(ctx, []string{"bd", "-C", a, "close", "tt-1", "--json"}); !errors.Is(err, core.ErrOutcomeUnknown) {
		t.Errorf("another task's answer: %v", err)
	}
	m, sw := during(splitRun{"close": {out: "[" + issueTT1 + "]"}, "show": {out: "[" + issueTT1 + "]"}})
	if _, err := m.RunTask(ctx, []string{"bd", "-C", a, "close", "tt-1", "--json"}); err != nil || len(sw.calls) != 2 ||
		slices.ContainsFunc(sw.calls, func(c string) bool { return !strings.HasPrefix(c, "-C "+a+" ") }) {
		t.Errorf("the re-read goes to the tracker that was written: %v %q", err, sw.calls)
	}
	m, sw = during(splitRun{"status": {out: statusJSON}, "list": {out: "[]"}})
	if _, err := m.Tasks(ctx); err != nil || len(sw.calls) != 2 || !strings.HasPrefix(sw.calls[1], "-C "+a+" ") {
		t.Errorf("counts and recent tasks come from one tracker: %v %q", err, sw.calls)
	}
}

// A read cut off by its caller keeps its type, before and after bd starts: a request whose deadline passed is a
// timeout to try again, not a failed (or refused) read.
func TestAReadCutOffByItsCallerIsTyped(t *testing.T) {
	dir := trackerDir(t)
	for name, cut := range map[string]error{
		"running":     fmt.Errorf("%w: %w", core.ErrCanceled, context.DeadlineExceeded),
		"not started": core.ErrNotStarted,
	} {
		m := New(Options{Runner: &errRunner{err: cut}, LookPath: found, Dir: dir})
		m.SetFound(core.Found{Bin: "/fake/bd"})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, snap := m.Snapshot(ctx)
		_, hist := m.History(ctx, "tt-1", 5)
		_, show := m.ReadTask(ctx, "tt-1")
		for what, err := range map[string]error{"snapshot": snap, "history": hist, "show": show} {
			if core.CodeFor(err) != core.CodeTimeout || strings.Contains(err.Error(), "not applied") {
				t.Errorf("%s, %s: %v (%s)", name, what, err, core.CodeFor(err))
			}
		}
	}
}

// bd follows .beads/redirect to another store, so the manifest left beside it says nothing about what bd reads.
func TestARedirectedTrackerHasNoFingerprint(t *testing.T) {
	if !core.UnixSafeguardsAvailable {
		t.Skip("no fingerprint on this platform")
	}
	root, _ := trackerWithManifest(t, "manifest-before.txt", embeddedMeta)
	m := New(Options{Dir: root})
	if fp, err := m.Fingerprint(context.Background()); err != nil || fp == "" {
		t.Fatalf("%q %v", fp, err)
	}
	if err := os.WriteFile(filepath.Join(root, ".beads", "redirect"), []byte("/elsewhere/.beads\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if fp, err := m.Fingerprint(context.Background()); !errors.Is(err, core.ErrNoFingerprint) {
		t.Errorf("%q %v", fp, err)
	}
}
