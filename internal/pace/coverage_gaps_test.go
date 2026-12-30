package pace

import (
	"strings"
	"sync"
	"testing"
)

func TestRenderHelperEdgeCases(t *testing.T) {
	t.Parallel()
	hours := func(v float64) *float64 { return &v }
	for _, tc := range []struct {
		in   *float64
		want string
	}{
		{nil, "–"},
		{hours(0), "1 min"},
		{hours(0.001), "1 min"},
		{hours(0.5), "30 min"},
		{hours(1), "1 h"},
		{hours(1.5), "1.5 h"},
		{hours(47), "47 h"},
		{hours(48), "2 days"},
		{hours(72), "3 days"},
	} {
		if got := formatTime(tc.in); got != tc.want {
			t.Errorf("formatTime(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}

	for _, tc := range []struct {
		now, before *float64
		want        string
	}{
		{nil, nil, ""},
		{hours(1), nil, ""},
		{nil, hours(1), ""},
		{hours(1), hours(0), ""},
		{hours(2), hours(1), "↑ 100%"},
		{hours(1), hours(2), "↓ 50%"},
		{hours(2), hours(2), "="},
		{hours(1.5), hours(1), "↑ 50%"},
	} {
		if got := movedHours(tc.now, tc.before); got != tc.want {
			t.Errorf("movedHours(%v, %v) = %q, want %q", tc.now, tc.before, got, tc.want)
		}
	}

	for n, want := range map[int]string{
		0: "from 0 changes in 7 days",
		1: "from 1 change in 7 days",
		2: "from 2 changes in 7 days",
	} {
		if got := countNote(n); got != want {
			t.Errorf("countNote(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestWithinPathAndInferFromIDEdges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		root, path string
		want       bool
	}{
		{"/repo", "/repo", true},
		{"/repo", "/repo/sub/file.go", true},
		{"/repo", "/repo2/file.go", false},
		{"/repo", "/elsewhere/file.go", false},
		{"/repo", "/repo/..", false},
		{"/repo", "/repo/../other", false},
		{"relative", "relative/sub", true},
		{"/repo", "relative", false},
	} {
		if got := withinPath(tc.root, tc.path); got != tc.want {
			t.Errorf("withinPath(%q, %q) = %v, want %v", tc.root, tc.path, got, tc.want)
		}
	}

	for id, want := range map[string]string{
		"":                 "",
		"  ":               "",
		"SHIPPED-FLOOR":    FromShipped,
		"weekly-commits":   FromShipped,
		"weekly-changes":   FromShipped,
		"repair-share":     FromRepairs,
		"undone-work":      FromTakenBack,
		"REVERTED-changes": FromTakenBack,
		"taken-back":       FromTakenBack,
		"lead-time":        FromToLand,
		"landed-lately":    FromToLand,
		"hours-to-land":    FromToLand,
		"tickets-reviewed": "",
	} {
		if got := inferFromID(id); got != want {
			t.Errorf("inferFromID(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestRenderAndEvaluateConcurrently(t *testing.T) {
	hours := 3.5
	rep := Report{
		Available: true, Repo: "/src/repo", Branch: "main", GeneratedAt: "2026-12-29T12:00:00Z",
		Days:      []int{0, 1, 2, 0, 3, 1, 0, 2, 1, 0, 0, 4, 1, 2},
		Now:       Week{Shipped: 6, PRs: 4, Timed: 2, Hours: &hours, Repairs: 1, Reverts: 0},
		Before:    Week{Shipped: 8, PRs: 5, Timed: 2, Hours: &hours, Repairs: 1},
		Limits:    Evaluate(Report{GeneratedAt: "2026-12-29T12:00:00Z", Now: Week{Shipped: 6, Hours: &hours}}, testLimits()),
		Alerts:    regressions(Report{Now: Week{Shipped: 2}, Before: Week{Shipped: 8}}),
		Sparkline: Sparkline([]int{0, 1, 2, 0, 3, 1, 0, 2, 1, 0, 0, 4, 1, 2}),
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(3)
		go func() {
			defer wg.Done()
			if out := Render(rep); !strings.Contains(out, "repo on main") {
				t.Errorf("Render = %q", out)
			}
		}()
		go func() {
			defer wg.Done()
			_ = RenderLines(rep)
			if got := Sparkline(rep.Days); got != rep.Sparkline {
				t.Errorf("Sparkline = %q, want %q", got, rep.Sparkline)
			}
		}()
		go func() {
			defer wg.Done()
			if res := Evaluate(rep, testLimits()); len(res) != 2 {
				t.Errorf("Evaluate returned %d limits", len(res))
			}
		}()
	}
	wg.Wait()
}

func testLimits() Limits {
	min := 3.0
	max := 50.0
	return Limits{
		"shipped-floor": {Title: "Changes shipped", From: FromShipped, Min: &min, Why: "Keep shipping"},
		"repair-share":  {Title: "Repairs", From: FromRepairs, Max: &max, Why: "Avoid rework"},
	}
}
