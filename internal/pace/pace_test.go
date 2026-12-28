package pace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type testRepo struct {
	t    *testing.T
	dir  string
	home string
}

func newTestRepo(t *testing.T) *testRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	home := t.TempDir()
	r := &testRepo{t: t, dir: dir, home: home}
	r.run(time.Time{}, "init", "-b", "main")
	r.run(time.Time{}, "config", "user.name", "Pace Test")
	r.run(time.Time{}, "config", "user.email", "pace@example.test")
	r.run(time.Time{}, "config", "commit.gpgsign", "false")
	return r
}

func (r *testRepo) run(date time.Time, args ...string) string {
	r.t.Helper()
	full := []string{
		"-C", r.dir,
		"-c", "user.name=Pace Test",
		"-c", "user.email=pace@example.test",
		"-c", "commit.gpgsign=false",
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
	}
	full = append(full, args...)
	cmd := exec.Command("git", full...)
	env := sanitizedGitEnv(os.Environ())
	env = append(env,
		"HOME="+r.home,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_EDITOR=true",
		"GIT_AUTHOR_NAME=Pace Test",
		"GIT_AUTHOR_EMAIL=pace@example.test",
		"GIT_COMMITTER_NAME=Pace Test",
		"GIT_COMMITTER_EMAIL=pace@example.test",
	)
	if !date.IsZero() {
		d := date.UTC().Format(time.RFC3339)
		env = append(env, "GIT_AUTHOR_DATE="+d, "GIT_COMMITTER_DATE="+d)
	}
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *testRepo) commitEmptyAt(date time.Time, msg string) {
	r.t.Helper()
	r.run(date, "commit", "--allow-empty", "-m", msg)
}

func (r *testRepo) commitFileAt(date time.Time, msg, name, content string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.run(date, "add", "-A")
	r.run(date, "commit", "-m", msg)
}

// buildFlowRepo makes the reference history: a fix in the week before, a two-commit branch whose
// first commit is 24 hours before it lands as a merge two days ago, and a revert one day ago.
func buildFlowRepo(t *testing.T, now time.Time) *testRepo {
	t.Helper()
	r := newTestRepo(t)
	r.commitEmptyAt(now.Add(-30*24*time.Hour), "start")
	r.commitFileAt(now.Add(-9*24*time.Hour), "fix: a wrong sum", "fix.txt", "sum")
	r.run(time.Time{}, "checkout", "-b", "feat/x")
	r.commitFileAt(now.Add(-72*time.Hour), "feat: one", "feat.txt", "one")
	r.commitFileAt(now.Add(-60*time.Hour), "feat: two", "feat.txt", "two")
	r.run(time.Time{}, "checkout", "main")
	r.run(now.Add(-48*time.Hour), "merge", "--no-ff", "-m", "Merge feat/x", "feat/x")
	r.run(now.Add(-24*time.Hour), "revert", "--no-edit", "-m", "1", "HEAD")
	return r
}

func findLimit(t *testing.T, limits []LimitResult, id string) LimitResult {
	t.Helper()
	for _, l := range limits {
		if l.ID == id {
			return l
		}
	}
	t.Fatalf("limit %q not found in %+v", id, limits)
	return LimitResult{}
}

func TestFlowMetrics(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	r := buildFlowRepo(t, now)
	rep, err := Analyze(context.Background(), Options{Repo: r.dir, Now: now})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if !rep.Available || rep.Error != "" || rep.Partial {
		t.Fatalf("report not available or unexpectedly partial: %+v", rep)
	}
	if rep.Branch != "main" {
		t.Fatalf("branch = %q, want main", rep.Branch)
	}
	if rep.SchemaVersion != SchemaVersion || rep.Repo != r.dir {
		t.Fatalf("schema/repo = %d/%q", rep.SchemaVersion, rep.Repo)
	}
	if rep.GeneratedAt != now.Format(time.RFC3339) {
		t.Fatalf("generated_at = %q", rep.GeneratedAt)
	}
	if rep.Last != now.Add(-24*time.Hour).Format(time.RFC3339) {
		t.Fatalf("last = %q, want revert at %s", rep.Last, now.Add(-24*time.Hour).Format(time.RFC3339))
	}
	if rep.Now.Shipped != 2 || rep.Now.PRs != 0 || rep.Now.Timed != 1 || rep.Now.Repairs != 1 || rep.Now.Reverts != 1 {
		t.Fatalf("now = %+v, want shipped 2, timed 1, repairs 1, reverts 1", rep.Now)
	}
	if rep.Now.Hours == nil || *rep.Now.Hours != 24 {
		t.Fatalf("now hours = %v, want 24", rep.Now.Hours)
	}
	if rep.Now.RepairPct == nil || *rep.Now.RepairPct != 50 {
		t.Fatalf("now repair_pct = %v, want 50", rep.Now.RepairPct)
	}
	if rep.Before.Shipped != 1 || rep.Before.Timed != 0 || rep.Before.Hours != nil || rep.Before.Repairs != 1 || rep.Before.Reverts != 0 {
		t.Fatalf("before = %+v, want shipped 1, one repair, no timed/undone", rep.Before)
	}
	if rep.Before.RepairPct == nil || *rep.Before.RepairPct != 100 {
		t.Fatalf("before repair_pct = %v, want 100", rep.Before.RepairPct)
	}
	if len(rep.Days) != Days {
		t.Fatalf("days len = %d", len(rep.Days))
	}
	if rep.Days[4] != 1 || rep.Days[11] != 1 || rep.Days[12] != 1 {
		t.Fatalf("days = %v, want ticks at 4 (9 days ago), 11 (2 days ago), 12 (1 day ago)", rep.Days)
	}
	total := 0
	for _, d := range rep.Days {
		total += d
	}
	if total != 3 {
		t.Fatalf("days total = %d, want 3", total)
	}
	if utf8.RuneCountInString(rep.Sparkline) != Days {
		t.Fatalf("sparkline %q rune count = %d", rep.Sparkline, utf8.RuneCountInString(rep.Sparkline))
	}
	if rep.Status != StatusOK || len(rep.Alerts) != 0 || len(rep.Limits) != 0 {
		t.Fatalf("status/alerts/limits = %s/%v/%v", rep.Status, rep.Alerts, rep.Limits)
	}
	data, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"schema_version":1`, `"available":true`, `"days":[0,0,0,0,1,0,0,0,0,0,0,1,1,0]`, `"alerts":[]`, `"limits":[]`} {
		if !strings.Contains(string(data), key) {
			t.Fatalf("json missing %s: %s", key, data)
		}
	}
}

func TestFlowLimitsBreachDefaultFile(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	r := buildFlowRepo(t, now)
	limits := `{
  "watch": {
    "shipped-floor": {"title": "Changes shipped", "from": "shipped", "min": 3, "why": "too little gets done"},
    "repair-share": {"title": "Repair share", "from": "repairs", "max": 40, "unit": "%", "why": "too much rework"},
    "taken-back": {"title": "Changes taken back", "from": "taken-back", "max": 0, "why": "changes should stick"},
    "lead-time": {"title": "Time to land", "from": "to-land", "max": 10, "unit": "h", "why": "slow to land"}
  }
}`
	if err := os.WriteFile(filepath.Join(r.dir, DefaultLimitsFile), []byte(limits), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Analyze(context.Background(), Options{Repo: r.dir, Now: now})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if rep.Status != StatusAlert {
		t.Fatalf("status = %q, want alert", rep.Status)
	}
	if rep.LimitsSource != filepath.Join(r.dir, DefaultLimitsFile) {
		t.Fatalf("limits source = %q", rep.LimitsSource)
	}
	if len(rep.Limits) != 4 {
		t.Fatalf("limits = %+v", rep.Limits)
	}
	want := map[string]float64{"lead-time": 24, "repair-share": 50, "shipped-floor": 2, "taken-back": 1}
	for id, val := range want {
		l := findLimit(t, rep.Limits, id)
		if l.State != StateOver {
			t.Errorf("%s state = %q, want over (%+v)", id, l.State, l)
		}
		if l.Value == nil || *l.Value != val {
			t.Errorf("%s value = %v, want %v", id, l.Value, val)
		}
	}
	// Worst first, then id.
	gotOrder := []string{rep.Limits[0].ID, rep.Limits[1].ID, rep.Limits[2].ID, rep.Limits[3].ID}
	wantOrder := []string{"lead-time", "repair-share", "shipped-floor", "taken-back"}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("limit order = %v, want %v", gotOrder, wantOrder)
		}
	}
	text := Render(rep)
	for _, sub := range []string{
		"Changes shipped", "Pull requests", "First commit to landed, typical",
		"Share that were repairs", "Taken back (reverts)",
		"Limits (limits.json): 4 of 4 numbers need a look",
		"✗ Time to land: 24 h  (at most 10 h), past its limit",
		"Why it matters: slow to land",
	} {
		if !strings.Contains(text, sub) {
			t.Errorf("Render missing %q:\n%s", sub, text)
		}
	}
	if lines := RenderLines(rep); strings.Join(lines, "\n") != text {
		t.Fatal("RenderLines and Render disagree")
	}
}

func TestOpenFactoryWatchLimitsDefault(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	r := buildFlowRepo(t, now)
	openPath := filepath.Join(r.dir, ".openfactory.json")
	watch := `{"watch":{"taken-back":{"title":"Taken back","from":"taken-back","max":0,"why":"changes should stick"}}}`
	if err := os.WriteFile(openPath, []byte(watch), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Analyze(context.Background(), Options{Repo: r.dir, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if rep.LimitsSource != openPath || len(rep.Limits) != 1 || rep.Limits[0].State != StateOver {
		t.Fatalf("watch limits: source=%q limits=%+v", rep.LimitsSource, rep.Limits)
	}
	if err := os.WriteFile(openPath, []byte(`{"answers":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err = Analyze(context.Background(), Options{Repo: r.dir, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if rep.LimitsSource != "" || len(rep.Limits) != 0 || rep.LimitsError != "" {
		t.Fatalf("file without watch should not be limits: source=%q limits=%+v err=%q", rep.LimitsSource, rep.Limits, rep.LimitsError)
	}
}

func TestMalformedDefaultLimitsDoesNotHideMetrics(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	r := newTestRepo(t)
	r.commitEmptyAt(now.Add(-24*time.Hour), "feat: something")
	if err := os.WriteFile(filepath.Join(r.dir, DefaultLimitsFile), []byte(`{"watch":`), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Analyze(context.Background(), Options{Repo: r.dir, Now: now})
	if err != nil {
		t.Fatalf("default limits should not fail metrics: %v", err)
	}
	if !rep.Available || rep.Now.Shipped != 1 {
		t.Fatalf("metrics missing: %+v", rep)
	}
	if rep.LimitsError == "" || rep.Status != StatusAlert {
		t.Fatalf("limits error/status = %q/%q", rep.LimitsError, rep.Status)
	}
	if !strings.Contains(Render(rep), "limits could not be read") {
		t.Fatalf("Render missing limits error:\n%s", Render(rep))
	}
}

func TestExplicitLimitsError(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	r := newTestRepo(t)
	r.commitEmptyAt(now.Add(-24*time.Hour), "feat: something")
	missing := filepath.Join(t.TempDir(), "nope.json")
	rep, err := Analyze(context.Background(), Options{Repo: r.dir, Now: now, LimitsPath: missing})
	if err == nil {
		t.Fatal("explicit missing limits path should return an error")
	}
	if rep.LimitsError == "" || !rep.Available || rep.Now.Shipped != 1 {
		t.Fatalf("report should keep metrics and name the limits error: %+v", rep)
	}
	if rep.Status != StatusAlert {
		t.Fatalf("status = %q, want alert", rep.Status)
	}
}

func TestShippedDropAlert(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	r := newTestRepo(t)
	for i := 0; i < 10; i++ {
		r.commitEmptyAt(now.Add(-8*24*time.Hour).Add(time.Duration(i)*time.Minute), fmt.Sprintf("old %d", i))
	}
	for i := 0; i < 4; i++ {
		r.commitEmptyAt(now.Add(-24*time.Hour).Add(time.Duration(i)*time.Minute), fmt.Sprintf("new %d", i))
	}
	rep, err := Analyze(context.Background(), Options{Repo: r.dir, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Before.Shipped != 10 || rep.Now.Shipped != 4 {
		t.Fatalf("shipped = now %d before %d, want 4/10", rep.Now.Shipped, rep.Before.Shipped)
	}
	if len(rep.Alerts) != 1 || rep.Alerts[0].Kind != AlertShippedDrop {
		t.Fatalf("alerts = %+v, want one shipped_drop", rep.Alerts)
	}
	if rep.Status != StatusAlert {
		t.Fatalf("status = %q", rep.Status)
	}
	if !strings.Contains(Render(rep), "ships less: 4 changes in 7 days, 10 the week before") {
		t.Fatalf("Render missing alert:\n%s", Render(rep))
	}
}

func TestMissingGit(t *testing.T) {
	rep, err := Analyze(context.Background(), Options{
		Repo:     t.TempDir(),
		LookPath: func(string) (string, error) { return "", exec.ErrNotFound },
	})
	if err == nil || !strings.Contains(err.Error(), "git") {
		t.Fatalf("err = %v, want missing git", err)
	}
	if rep.Available || rep.Error == "" || rep.SchemaVersion != SchemaVersion {
		t.Fatalf("report = %+v", rep)
	}
	if len(rep.Days) != Days || rep.Days == nil {
		t.Fatalf("days = %v", rep.Days)
	}
	if rep.Alerts == nil || rep.Limits == nil {
		t.Fatalf("alerts/limits must be non-nil slices for JSON: %#v %#v", rep.Alerts, rep.Limits)
	}
	data, merr := json.Marshal(rep)
	if merr != nil {
		t.Fatal(merr)
	}
	for _, key := range []string{`"available":false`, `"status":"unavailable"`, `"error":"git is not installed`} {
		if !strings.Contains(string(data), key) {
			t.Fatalf("json missing %s: %s", key, data)
		}
	}
	if !strings.HasPrefix(Render(rep), "pace: git is not installed") {
		t.Fatalf("Render = %q", Render(rep))
	}
}

func TestEmptyRepoAndNotARepo(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	empty := newTestRepo(t)
	rep, err := Analyze(context.Background(), Options{Repo: empty.dir, Now: now})
	if err == nil || rep.Available {
		t.Fatalf("empty repo: err=%v available=%v", err, rep.Available)
	}
	notRepo := t.TempDir()
	rep, err = Analyze(context.Background(), Options{Repo: notRepo, Now: now})
	if err == nil || rep.Available || rep.Error == "" {
		t.Fatalf("non-repo: err=%v rep=%+v", err, rep)
	}
}

func TestRefusesGitInsideRepository(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	r := newTestRepo(t)
	fake := filepath.Join(r.dir, "git")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho ran\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	rep, err := Analyze(context.Background(), Options{
		Repo:     r.dir,
		Now:      now,
		LookPath: func(string) (string, error) { return fake, nil },
	})
	if err == nil || !strings.Contains(err.Error(), "inside the repository") {
		t.Fatalf("err = %v, want refusal", err)
	}
	if rep.Available {
		t.Fatalf("fake git should not make an available report: %+v", rep)
	}
}

func TestBranchArgCannotBeAnOption(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	r := newTestRepo(t)
	r.commitEmptyAt(now.Add(-24*time.Hour), "feat: one")
	out := filepath.Join(t.TempDir(), "pwned")
	rep, err := Analyze(context.Background(), Options{Repo: r.dir, Branch: "--output=" + out, Now: now})
	if err == nil {
		t.Fatal("branch starting with - must fail")
	}
	if rep.Available || rep.Error == "" {
		t.Fatalf("report = %+v", rep)
	}
	if _, statErr := os.Stat(out); !os.IsNotExist(statErr) {
		t.Fatalf("branch option created %s (stat err %v)", out, statErr)
	}
	if _, err := Analyze(context.Background(), Options{Repo: r.dir, Branch: "-p", Now: now}); err == nil {
		t.Fatal("branch -p must fail")
	}
	if _, err := Analyze(context.Background(), Options{Repo: r.dir, Branch: "does-not-exist", Now: now}); err == nil {
		t.Fatal("missing branch must fail")
	}
	rep, err = Analyze(context.Background(), Options{Repo: r.dir, Branch: "main", Now: now})
	if err != nil || !rep.Available || rep.Now.Shipped != 1 {
		t.Fatalf("explicit valid branch: err=%v rep=%+v", err, rep)
	}
}

func TestPRAndRepairDetection(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	r := newTestRepo(t)
	r.commitEmptyAt(now.Add(-4*24*time.Hour), `Revert "feat: add login"`)
	r.commitEmptyAt(now.Add(-3*24*time.Hour), "fix: handle nil")
	r.commitEmptyAt(now.Add(-2*24*time.Hour), "Merge pull request #13 from alice/fix/bug")
	r.commitEmptyAt(now.Add(-24*time.Hour), "feat: add login (#12)")
	rep, err := Analyze(context.Background(), Options{Repo: r.dir, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Now.Shipped != 4 || rep.Now.PRs != 2 || rep.Now.Repairs != 3 || rep.Now.Reverts != 1 {
		t.Fatalf("now = %+v, want shipped 4, prs 2, repairs 3, reverts 1", rep.Now)
	}
	if rep.Now.RepairPct == nil || *rep.Now.RepairPct != 75 {
		t.Fatalf("repair_pct = %v, want 75", rep.Now.RepairPct)
	}
	repairCases := map[string]bool{
		"fix: a wrong sum":                      true,
		"Fixes the thing":                       true,
		"fixed the thing":                       true,
		"hotfix: urgent":                        true,
		"bugfix: small":                         true,
		"Merge branch 'fix/thing'":              true,
		"Merge pull request #12 from bob/fix/x": true,
		`Revert "feat: thing"`:                  true,
		"feat: add a prefix":                    false,
		"prefix: not a fix":                     false,
		"feature: new":                          false,
	}
	for subject, want := range repairCases {
		if got := repairRE.MatchString(subject); got != want {
			t.Errorf("repairRE(%q) = %v, want %v", subject, got, want)
		}
	}
	prCases := map[string]bool{
		"Merge pull request #12 from bob/fix/x": true,
		"feat: add login (#12)":                 true,
		"Merge feat/x":                          false,
		"feat: add login":                       false,
	}
	for subject, want := range prCases {
		if got := prRE.MatchString(subject); got != want {
			t.Errorf("prRE(%q) = %v, want %v", subject, got, want)
		}
	}
}

func TestGitmojiRepairAndRevertDetection(t *testing.T) {
	cases := []struct {
		subject string
		repair  bool
		revert  bool
	}{
		// Repair/revert Gitmojis with or without explicit fix/revert verbs.
		{"🐛 fix(web): disable accidental barge-in (#672)", true, false},
		{"🐛 Harden chief CLI against accidental launches (#292)", true, false},
		{"🩹 fix(macmini): harden runner orphan reaper (#297)", true, false},
		{"🩹 tidy nil check", true, false},
		{"🚑 hotfix: stop crash on empty payload", true, false},
		{"🚑️ emergency patch for prod", true, false},
		{":bug: fix(api): guard empty response", true, false},
		{":adhesive_bandage: small patch", true, false},
		{":ambulance: stop outage", true, false},
		{"⏪ Revert \"✨ feat: noisy banner\"", true, true},
		{"⏪️ Roll back broken migration", true, true},
		{":rewind: undo cache write", true, true},

		// Non-repair Gitmojis followed by fix/revert verbs still classify by the stripped subject.
		{"🔧 fix(ci): select highest numeric Xcode iOS SDK (#673)", true, false},
		{"🔒 fix(auth): reject expired session token", true, false},
		{"🔥 hotfix: kill orphan workers", true, false},
		{"🔥 Revert \"feat: noisy\"", true, true},
		{"✨ fix: resolve startup race", true, false},
		{"🧑‍💻 fix(dev): repair local seed script", true, false},

		// Non-repair Gitmojis followed by non-repair subjects stay false.
		{"✨ feat(fleet): export ABACUS_REX_HOSTS=@rex (#299)", false, false},
		{"✨ feat: add a prefix", false, false},
		{"⚡ perf(lambe): parallelize peer polling (#389)", false, false},
		{"♻️ feat(retirement): migrate slot lock (#293)", false, false},
		{"🔐 feat(apple): manage MCP header secrets (#666)", false, false},
		{"🔥 chore: remove dead code", false, false},
		{"📝 docs: fix typo in README", false, false},
		{"🔧 ci(apple): complete asc-submit.json metadata (#21)", false, false},
		{":sparkles: feat: add dashboard", false, false},
		{":fire: chore: drop legacy flag", false, false},
		{"✨ prefix: not a fix", false, false},
		{"Über: non-ASCII letter prefix is not stripped", false, false},
	}
	for _, tc := range cases {
		if got := isRepairSubject(tc.subject); got != tc.repair {
			t.Errorf("isRepairSubject(%q) = %v, want %v", tc.subject, got, tc.repair)
		}
		if got := isRevertSubject(tc.subject); got != tc.revert {
			t.Errorf("isRevertSubject(%q) = %v, want %v", tc.subject, got, tc.revert)
		}
	}

	// End-to-end repository check verifying Analyze counts Gitmoji repairs and reverts accurately.
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	r := newTestRepo(t)
	r.commitEmptyAt(now.Add(-5*24*time.Hour), "✨ feat(fleet): add feature (#1)")
	r.commitEmptyAt(now.Add(-4*24*time.Hour), "🩹 fix(macmini): harden reaper (#2)")
	r.commitEmptyAt(now.Add(-3*24*time.Hour), "🐛 Harden chief CLI against silent failures (#3)")
	r.commitEmptyAt(now.Add(-2*24*time.Hour), "🔧 fix(ci): select highest numeric Xcode SDK (#4)")
	r.commitEmptyAt(now.Add(-24*time.Hour), "⏪ Roll back flaky flag (#5)")

	rep, err := Analyze(context.Background(), Options{Repo: r.dir, Now: now})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if rep.Now.Shipped != 5 || rep.Now.PRs != 5 || rep.Now.Repairs != 4 || rep.Now.Reverts != 1 {
		t.Fatalf("now = %+v, want shipped 5, prs 5, repairs 4, reverts 1", rep.Now)
	}
	if rep.Now.RepairPct == nil || *rep.Now.RepairPct != 80 {
		t.Fatalf("repair_pct = %v, want 80", rep.Now.RepairPct)
	}
}

func TestCollectAndRenderText(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	r := buildFlowRepo(t, now)
	rep, err := Collect(Options{Repo: r.dir, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := RenderText(&buf, rep); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(buf.String(), "\n") || !strings.Contains(buf.String(), "Changes shipped") {
		t.Fatalf("RenderText = %q", buf.String())
	}
}

func TestSparkline(t *testing.T) {
	cases := []struct {
		days []int
		want string
	}{
		{[]int{0, 0, 0}, "···"},
		{[]int{0, 1, 2, 4, 8}, "·▁▂▄█"},
		{[]int{8, 4, 2, 1, 0}, "█▄▂▁·"},
		{[]int{-1, 0, 1}, " ·█"},
		{nil, ""},
	}
	for _, c := range cases {
		if got := Sparkline(c.days); got != c.want {
			t.Errorf("Sparkline(%v) = %q, want %q", c.days, got, c.want)
		}
	}
	if got := Sparkline(make([]int, Days)); got != strings.Repeat("·", Days) {
		t.Errorf("empty 14 days = %q", got)
	}
}

func TestRenderSanitizesExternalText(t *testing.T) {
	zero := 0.0
	one := 1.0
	rep := Report{
		SchemaVersion: SchemaVersion,
		Repo:          "/tmp/evil\x1b[31mrepo",
		Branch:        "main\x1b]0;title\x07",
		Available:     true,
		Days:          make([]int, Days),
		Sparkline:     Sparkline(make([]int, Days)),
		Now:           Week{Shipped: 2, Repairs: 1, Reverts: 1},
		Before:        Week{Shipped: 1, Repairs: 1},
		GeneratedAt:   time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC).Format(time.RFC3339),
		LimitsSource:  "/tmp/evil\x1b[0mlimits.json",
		Limits: []LimitResult{{
			ID: "taken-back", From: FromTakenBack, Title: "Taken\x1b[31m back\nnow", Max: &zero, Unit: "",
			Why: "harm\x1b[2J", Value: &one, State: StateOver, At: "2026-01-08T12:00:00Z",
		}},
		Alerts: []Alert{{Kind: AlertShippedDrop, Metric: "shipped", Message: "bad\x1b[31m alert", Now: 1, Before: 5}},
	}
	text := Render(rep)
	if strings.ContainsAny(text, "\x1b\x07") {
		t.Fatalf("Render leaked control characters: %q", text)
	}
	for _, sub := range []string{"Taken[31m back now", "harm[2J", "bad[31m alert", "evil[31mrepo"} {
		if !strings.Contains(text, sub) {
			t.Errorf("Render missing sanitized %q:\n%s", sub, text)
		}
	}
}

func TestAnalyzeIgnoresInheritedGitEnv(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	target := newTestRepo(t)
	target.commitEmptyAt(now.Add(-24*time.Hour), "fix: target")
	other := newTestRepo(t)
	other.commitEmptyAt(now.Add(-24*time.Hour), "feat: other one")
	other.commitEmptyAt(now.Add(-25*time.Hour), "feat: other two")
	other.commitEmptyAt(now.Add(-26*time.Hour), "feat: other three")

	t.Setenv("GIT_DIR", filepath.Join(other.dir, ".git"))
	t.Setenv("GIT_WORK_TREE", other.dir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other.dir, ".git", "index"))
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
	t.Setenv("GIT_CONFIG_VALUE_0", t.TempDir())
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(other.dir, ".git", "objects"))

	rep, err := Analyze(context.Background(), Options{Repo: target.dir, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Branch != "main" || rep.Now.Shipped != 1 || rep.Now.Repairs != 1 {
		t.Fatalf("read wrong repo or wrong metrics under inherited GIT_*: %+v", rep)
	}
	if rep.Now.Shipped == 3 {
		t.Fatal("inherited GIT_DIR steered Analyze to the other repository")
	}
}

func TestSafeGitArgsAndEnv(t *testing.T) {
	prefix := safeGitPrefix("/some/repo")
	joined := strings.Join(prefix, " ")
	for _, want := range []string{
		"--no-pager", "--no-optional-locks",
		"-c core.fsmonitor=false", "-c core.hooksPath=/dev/null",
		"-c core.untrackedCache=false", "-c core.sshCommand=false",
		"-C /some/repo",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("safeGitPrefix missing %q: %v", want, prefix)
		}
	}
	input := []string{
		"PATH=/usr/bin", "HOME=/home/test",
		"GIT_DIR=/evil", "GIT_WORK_TREE=/evil", "GIT_COMMON_DIR=/evil",
		"GIT_INDEX_FILE=/evil/index", "GIT_OBJECT_DIRECTORY=/evil/objects",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES=/evil", "GIT_CONFIG_GLOBAL=/evil/config",
		"GIT_CONFIG_SYSTEM=/evil", "GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=core.fsmonitor", "GIT_CONFIG_VALUE_0=/evil/hook",
		"GIT_SSH_COMMAND=/evil/ssh", "GIT_EXTERNAL_DIFF=/evil/diff",
		"GIT_CEILING_DIRECTORIES=/evil", "GIT_ATTR_NOSYSTEM=0",
		"GIT_PAGER=/evil/pager", "GIT_OPTIONAL_LOCKS=1",
	}
	env := sanitizedGitEnv(input)
	got := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		got[k] = v
	}
	if got["PATH"] != "/usr/bin" || got["HOME"] != "/home/test" {
		t.Fatalf("non-GIT env lost: %v", got)
	}
	wantGit := map[string]string{
		"GIT_TERMINAL_PROMPT": "0",
		"GIT_NO_LAZY_FETCH":   "1",
		"GIT_ALLOW_PROTOCOL":  "none",
		"GIT_ATTR_NOSYSTEM":   "1",
		"GIT_OPTIONAL_LOCKS":  "0",
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_PAGER":           "cat",
	}
	if len(got) != len(wantGit)+2 {
		t.Fatalf("unexpected env entries after scrub: %v", got)
	}
	for k, v := range wantGit {
		if got[k] != v {
			t.Errorf("env %s = %q, want %q (all %v)", k, got[k], v, got)
		}
	}
	for _, bad := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_SSH_COMMAND"} {
		if _, ok := got[bad]; ok {
			t.Errorf("inherited %s survived sanitization", bad)
		}
	}
	repoEnv := strings.Join(safeGitEnvFor("/tmp/one/repo"), "\n")
	if !strings.Contains(repoEnv, "GIT_CEILING_DIRECTORIES=/tmp/one") {
		t.Errorf("safeGitEnvFor missing discovery ceiling: %s", repoEnv)
	}
}

func TestAnalyzeDoesNotRunHostileRepoConfig(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	r := newTestRepo(t)
	r.commitEmptyAt(now.Add(-24*time.Hour), "feat: one")

	scratch := t.TempDir()
	marker := filepath.Join(scratch, "pwned")
	script := filepath.Join(scratch, "hook.sh")
	body := fmt.Sprintf("#!/bin/sh\necho ran >> %q\nexit 0\n", marker)
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	hooks := filepath.Join(scratch, "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, hook := range []string{"post-checkout", "pre-commit", "reference-transaction", "fsmonitor-watchman"} {
		if err := os.WriteFile(filepath.Join(hooks, hook), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.run(time.Time{}, "config", "core.fsmonitor", script)
	r.run(time.Time{}, "config", "core.pager", script)
	r.run(time.Time{}, "config", "core.hooksPath", hooks)
	r.run(time.Time{}, "config", "core.sshCommand", script)
	r.run(time.Time{}, "config", "filter.evil.smudge", script)
	r.run(time.Time{}, "config", "core.attributesFile", filepath.Join(scratch, "attrs"))
	if err := os.WriteFile(filepath.Join(r.dir, ".gitattributes"), []byte("*.txt filter=evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := Analyze(context.Background(), Options{Repo: r.dir, Now: now})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if !rep.Available {
		t.Fatalf("not available: %+v", rep)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		data, _ := os.ReadFile(marker)
		t.Fatalf("hostile repo config ran (marker %q): %s", marker, data)
	}
	if status := r.run(time.Time{}, "status", "--porcelain"); status != "" {
		// .gitattributes is untracked; the read must not have changed anything else either.
		if strings.Contains(status, "index.lock") {
			t.Fatalf("status: %s", status)
		}
	}
	_ = filepath.WalkDir(filepath.Join(r.dir, ".git"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".lock") {
			t.Errorf("Analyze left a lock file: %s", path)
		}
		return nil
	})
}
