package pace

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestHelpersAndLimitsEdgeCases(t *testing.T) {
	t.Parallel()

	if got := countNote(1); got != "from 1 change in 7 days" {
		t.Errorf("countNote(1) = %q", got)
	}
	if got := countNote(3); got != "from 3 changes in 7 days" {
		t.Errorf("countNote(3) = %q", got)
	}

	if got := formatTime(nil); got != "—" {
		t.Errorf("formatTime(nil) = %q", got)
	}
	h1, h2 := 2.0, 5.0
	if got := movedHours(&h1, &h2); got == "" {
		t.Error("movedHours(2, 5) expected non-empty delta")
	}
	if got := movedHours(nil, &h2); got != "" {
		t.Errorf("movedHours(nil, 5) = %q", got)
	}

	root := filepath.Join("/", "work", "repo")
	if !withinPath(root, filepath.Join(root, "limits.json")) {
		t.Error("withinPath should allow child file")
	}
	if withinPath(root, filepath.Join("/", "work", "other", "limits.json")) {
		t.Error("withinPath should reject sibling dir")
	}

	for _, tc := range []struct {
		id, want string
	}{
		{"taken-back-max", FromTakenBack},
		{"repair-share", FromRepairs},
		{"lead-hours", FromToLand},
		{"shipped-floor", FromShipped},
		{"unrelated", ""},
	} {
		if got := inferFromID(tc.id); got != tc.want {
			t.Errorf("inferFromID(%q) = %q, want %q", tc.id, got, tc.want)
		}
	}

	if probs := ValidateLimitsFile(filepath.Join(t.TempDir(), "missing.json")); len(probs) == 0 {
		t.Error("ValidateLimitsFile on missing path should return error")
	}
}

func BenchmarkSparkline(b *testing.B) {
	days := []int{0, 2, 5, 1, 8, 4, 0, -1, 3, 7, 6, 2, 1, 9}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		s := Sparkline(days)
		if !strings.ContainsRune(s, '█') {
			b.Fatal("missing peak bar")
		}
	}
}
