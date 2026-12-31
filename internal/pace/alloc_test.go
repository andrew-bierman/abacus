package pace

import (
	"reflect"
	"strings"
	"testing"
)

func TestSparklineLargeInput(t *testing.T) {
	t.Parallel()
	days := make([]int, 1000)
	for i := range days {
		days[i] = i % 9
	}
	got := Sparkline(days)
	if len([]rune(got)) != len(days) {
		t.Fatalf("Sparkline runes = %d, want %d", len([]rune(got)), len(days))
	}
	if prefix := string([]rune(got)[:9]); prefix != "·▁▂▃▄▅▆▇█" {
		t.Fatalf("Sparkline prefix = %q, want %q", prefix, "·▁▂▃▄▅▆▇█")
	}
	if got := Sparkline([]int{-5, -1, 0}); got != "  ·" {
		t.Fatalf("Sparkline negatives = %q, want %q", got, "  ·")
	}
}

func TestRenderLinesRichReportExact(t *testing.T) {
	t.Parallel()
	hours := func(v float64) *float64 { return &v }
	min := 20.0
	val := 10.0
	rep := Report{
		Available: true, Repo: "/x/myrepo", Branch: "main",
		Days:        make([]int, Days),
		Sparkline:   Sparkline(make([]int, Days)),
		Now:         Week{Shipped: 10, PRs: 2, Hours: hours(2), Repairs: 1, Reverts: 1},
		Before:      Week{Shipped: 8, PRs: 1, Hours: hours(1), Repairs: 0, Reverts: 0},
		Partial:     true,
		LimitsError: "boom",
		Limits: []LimitResult{{
			ID: "shipped", Title: "Shipped", Min: &min, Value: &val,
			State: StateOver, Why: "keep", Note: "note",
		}},
		Alerts: []Alert{{Kind: AlertShippedDrop, Metric: "shipped", Message: "alert msg"}},
	}
	lines := RenderLines(rep)
	if len(lines) != 20 {
		t.Fatalf("RenderLines len = %d, want 20:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	if lines[0] != "myrepo on main: the last 7 days and the 7 before" {
		t.Errorf("line 0 = %q", lines[0])
	}
	if lines[8] != "  "+strings.Repeat("·", Days)+"  shipped on each of 14 days, 0 to 0" {
		t.Errorf("sparkline line = %q", lines[8])
	}
	if lines[9] != "  Only a part of the history is here, so the numbers are too low." {
		t.Errorf("line 9 = %q", lines[9])
	}
	if lines[11] != "  limits could not be read: boom" {
		t.Errorf("line 11 = %q", lines[11])
	}
	if lines[13] != "  Limits (limits): 1 of 1 numbers need a look" {
		t.Errorf("line 13 = %q", lines[13])
	}
	if lines[14] != "  ✗ Shipped: 10  (at least 20), past its limit" {
		t.Errorf("line 14 = %q", lines[14])
	}
	if lines[15] != "      note" || lines[16] != "      Why it matters: keep" {
		t.Errorf("limit detail lines = %q, %q", lines[15], lines[16])
	}
	if lines[18] != "  Alerts:" || lines[19] != "  ! alert msg" {
		t.Errorf("alert lines = %q, %q", lines[18], lines[19])
	}
	if Render(rep) != strings.Join(lines, "\n") {
		t.Errorf("Render != join(RenderLines)")
	}
}

func TestRenderLinesUnavailableExact(t *testing.T) {
	t.Parallel()
	lines := RenderLines(Report{Error: "no git", Repo: "/x/repo", LimitsError: "bad limits"})
	want := []string{"pace: no git", "  repo: /x/repo", "  limits: bad limits"}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("RenderLines = %q, want %q", lines, want)
	}
}

func TestScrubGitEnvDropsOnlyGitPrefix(t *testing.T) {
	t.Parallel()
	in := []string{"PATH=/bin", "GIT_DIR=/x", "HOME=/h", "GIT_", "FOO=bar", "GIT", "GIT_CONFIG_COUNT=1"}
	want := []string{"PATH=/bin", "HOME=/h", "FOO=bar", "GIT"}
	if got := scrubGitEnv(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("scrubGitEnv = %v, want %v", got, want)
	}
	if got := scrubGitEnv(nil); len(got) != 0 {
		t.Fatalf("scrubGitEnv(nil) = %v, want empty", got)
	}
}

func TestSanitizedGitEnvAppendsSafeEnvOnce(t *testing.T) {
	t.Parallel()
	got := sanitizedGitEnv([]string{"PATH=/bin", "GIT_DIR=/x", "GIT_WORK_TREE=/y"})
	if len(got) != 1+len(safeGitEnv) {
		t.Fatalf("sanitizedGitEnv len = %d, want %d: %v", len(got), 1+len(safeGitEnv), got)
	}
	if got[0] != "PATH=/bin" {
		t.Errorf("first entry = %q, want PATH=/bin", got[0])
	}
	if !reflect.DeepEqual(got[1:], safeGitEnv) {
		t.Errorf("tail = %v, want safeGitEnv %v", got[1:], safeGitEnv)
	}
}

func TestSafeGitEnvForCeiling(t *testing.T) {
	t.Parallel()
	if got := safeGitEnvFor(""); !reflect.DeepEqual(got, safeGitEnv) {
		t.Fatalf("safeGitEnvFor(\"\") = %v, want %v", got, safeGitEnv)
	}
	got := safeGitEnvFor("/a/b/c")
	if len(got) != len(safeGitEnv)+1 || got[len(got)-1] != "GIT_CEILING_DIRECTORIES=/a/b" {
		t.Fatalf("safeGitEnvFor = %v", got)
	}
	got[0] = "mutated"
	if safeGitEnv[0] == "mutated" {
		t.Fatal("safeGitEnvFor shares backing array with safeGitEnv")
	}
}

func BenchmarkSparkline(b *testing.B) {
	days := make([]int, Days)
	for i := range days {
		days[i] = i % 9
	}
	b.ReportAllocs()
	for b.Loop() {
		_ = Sparkline(days)
	}
}

func BenchmarkRenderLines(b *testing.B) {
	rep := Report{
		Available: true, Repo: "/x/myrepo", Branch: "main",
		Days: make([]int, Days), Sparkline: Sparkline(make([]int, Days)),
		Now:    Week{Shipped: 10, PRs: 2, Repairs: 1, Reverts: 1},
		Before: Week{Shipped: 8, PRs: 1},
		Limits: []LimitResult{{ID: "x", Title: "X", State: StateOver}},
		Alerts: []Alert{{Message: "alert"}},
	}
	b.ReportAllocs()
	for b.Loop() {
		_ = RenderLines(rep)
	}
}

func BenchmarkScrubGitEnv(b *testing.B) {
	env := []string{"PATH=/bin", "HOME=/h", "GIT_DIR=/x", "GIT_WORK_TREE=/y", "FOO=bar"}
	b.ReportAllocs()
	for b.Loop() {
		_ = sanitizedGitEnv(env)
	}
}
