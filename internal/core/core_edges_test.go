package core_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
)

func TestBoardReportFilterMatchesThreadsRepliesAndTasks(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	report := core.BoardReport{
		Channels: []core.BoardChannel{{Path: "general"}, {Path: "ops"}},
		Threads: []core.BoardThread{
			{
				Root: core.BoardMessage{ID: "p1", Channel: "general", Author: "alice", Text: "deploy checklist ready", At: now.Format(time.RFC3339)},
				Last: &core.BoardMessage{
					ID: "p2", Channel: "general", Author: "bob", Text: "rollback script verified", At: now.Add(time.Minute).Format(time.RFC3339),
				},
			},
			{
				Root: core.BoardMessage{ID: "p3", Channel: "ops", Author: "carol", Text: "database vacuum complete", At: now.Format(time.RFC3339)},
			},
		},
		Tasks: []core.BoardTask{
			{ID: "k1", Text: "Rotate API credentials", State: "open"},
			{ID: "k2", Text: "Archive old logs", State: "closed"},
		},
	}

	mustQuery := func(raw string) query.Query {
		t.Helper()
		q, err := query.Parse(raw)
		if err != nil {
			t.Fatalf("query.Parse(%q): %v", raw, err)
		}
		return q
	}

	// Empty query keeps the full report intact.
	empty := report.Filter(mustQuery(""), now)
	if len(empty.Threads) != 2 || len(empty.Tasks) != 2 || len(empty.Channels) != 2 {
		t.Fatalf("empty query altered report: %+v", empty)
	}

	// A query matching a latest reply brings its parent thread into view.
	replyMatch := report.Filter(mustQuery("rollback"), now)
	if len(replyMatch.Threads) != 1 || replyMatch.Threads[0].Root.ID != "p1" || len(replyMatch.Tasks) != 0 {
		t.Fatalf("reply match unexpected: threads=%+v tasks=%+v", replyMatch.Threads, replyMatch.Tasks)
	}
	if len(replyMatch.Channels) != 2 {
		t.Fatalf("channel directory should be preserved: %+v", replyMatch.Channels)
	}

	// A query matching a task returns only that task.
	taskMatch := report.Filter(mustQuery("credentials"), now)
	if len(taskMatch.Threads) != 0 || len(taskMatch.Tasks) != 1 || taskMatch.Tasks[0].ID != "k1" {
		t.Fatalf("task match unexpected: threads=%+v tasks=%+v", taskMatch.Threads, taskMatch.Tasks)
	}

	// Unmatched query clears threads and tasks while preserving channels.
	none := report.Filter(mustQuery("nonexistent-token-xyz"), now)
	if len(none.Threads) != 0 || len(none.Tasks) != 0 || len(none.Channels) != 2 {
		t.Fatalf("unmatched query unexpected: %+v", none)
	}
}

func TestConfigToolPathKeyAndLookup(t *testing.T) {
	t.Parallel()
	cfg := core.Config{
		BdPath:         "/opt/bin/bd",
		BeadsLeasePath: "/opt/bin/beads-lease",
		LambePath:      "/opt/bin/lambe",
		BoardPath:      "/opt/bin/board",
		AbtopPath:      "/opt/bin/abtop",
		RexPath:        "/opt/bin/rex",
	}
	cases := []struct {
		tool    string
		wantKey string
		wantVal string
	}{
		{"bd", "bd_path", "/opt/bin/bd"},
		{"beads-lease", "beads_lease_path", "/opt/bin/beads-lease"},
		{"lambe", "lambe_path", "/opt/bin/lambe"},
		{"board", "board_path", "/opt/bin/board"},
		{"abtop", "abtop_path", "/opt/bin/abtop"},
		{"rex", "rex_path", "/opt/bin/rex"},
	}
	for _, tc := range cases {
		if got := core.ToolPathKey(tc.tool); got != tc.wantKey {
			t.Errorf("ToolPathKey(%q) = %q, want %q", tc.tool, got, tc.wantKey)
		}
		if got := cfg.ToolPath(tc.tool); got != tc.wantVal {
			t.Errorf("ToolPath(%q) = %q, want %q", tc.tool, got, tc.wantVal)
		}
		if got := (core.Config{}).ToolPath(tc.tool); got != "" {
			t.Errorf("zero Config.ToolPath(%q) = %q, want empty", tc.tool, got)
		}
	}
}

func TestConfigSchemaDefaultValueTypes(t *testing.T) {
	t.Parallel()
	var sawArray, sawBool, sawString bool
	for _, key := range core.ConfigSchema() {
		got := key.DefaultValue()
		switch {
		case key.Array:
			sawArray = true
			if !reflect.DeepEqual(got, []string{}) {
				t.Errorf("%s: array default = %#v, want []string{}", key.Key, got)
			}
		case key.Bool:
			sawBool = true
			if got != false {
				t.Errorf("%s: bool default = %#v, want false", key.Key, got)
			}
		default:
			sawString = true
			if got != key.Default {
				t.Errorf("%s: string default = %#v, want %q", key.Key, got, key.Default)
			}
		}
	}
	if !sawArray || !sawString {
		t.Fatalf("expected array and string schema keys (sawArray=%v sawBool=%v sawString=%v)", sawArray, sawBool, sawString)
	}
}

func TestBundledSummaryNeedsLookAndRefusedReason(t *testing.T) {
	t.Parallel()
	if got := core.RefusedReason("not on PATH (copy ignored: permission denied)"); got != "permission denied" {
		t.Fatalf("RefusedReason = %q, want %q", got, "permission denied")
	}
	if got := core.RefusedReason("not on PATH"); got != "" {
		t.Fatalf("RefusedReason without marker = %q, want empty", got)
	}
	if fix := core.AddonFix("bd", "permission denied"); !strings.Contains(fix, "abacus addon install bd") {
		t.Fatalf("AddonFix = %q", fix)
	}
	// board has no upstream release binary: its fix is the pinned npm command,
	// not a download that does not exist.
	if fix := core.AddonFix("board", ""); !strings.Contains(fix, "npm install -g @vercel/board@0.54.0") || strings.Contains(fix, "abacus addon install board") {
		t.Fatalf("AddonFix(board) = %q", fix)
	}
	if p := core.AddonProblem("board", ""); !strings.Contains(p, "npm install -g @vercel/board@0.54.0") {
		t.Fatalf("AddonProblem(board) = %q", p)
	}

	cases := []struct {
		name string
		sum  core.AddonSummary
		want bool
	}{
		{"all verified", core.AddonSummary{Total: 5, Verified: 5}, false},
		{"elsewhere override", core.AddonSummary{Total: 5, Verified: 4, Elsewhere: []string{"bd"}}, true},
		{"unusable tool", core.AddonSummary{Total: 5, Verified: 4, Unusable: []string{"lambe"}}, true},
		{"preparing tool", core.AddonSummary{Total: 5, Verified: 4, Preparing: []string{"board"}}, true},
	}
	for _, tc := range cases {
		if got := tc.sum.NeedsLook(); got != tc.want {
			t.Errorf("%s: NeedsLook() = %v, want %v", tc.name, got, tc.want)
		}
	}
}
