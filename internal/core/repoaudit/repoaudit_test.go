package repoaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func goodRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "AGENTS.md", "# Agent guide\n\nRun before handoff:\n\n- `npm test`\n- `make build`\n- `./scripts/check.sh`\n\n@docs/guide.md\n\nA second agent reviews every change before merge.\n")
	writeFile(t, dir, "REVIEW.md", "# Review\n\nEvery change is reviewed by another agent. Review is mandatory, not optional.\n")
	writeFile(t, dir, "WORKFLOW.md", "# Workflow\n\n1. Build.\n2. A second agent reviews the change.\n3. Merge after the gate.\n")
	writeFile(t, dir, "STANDARD.md", "# STANDARD\n\nKeep contracts as plain text.\n")
	writeFile(t, dir, "docs/guide.md", "Guide.\n")
	writeFile(t, dir, "scripts/check.sh", "#!/bin/sh\nexit 0\n")
	writeFile(t, dir, "Makefile", "build:\n\techo ok\n")
	writeFile(t, dir, "package.json", `{"scripts":{"test":"go test ./..."}}`)
	writeFile(t, dir, "limits.json", `{"watch":{
		"repairs":{"from":"repairs","title":"Repair share","why":"Too much repair","max":50,"unit":"%"},
		"taken-back":{"from":"taken-back","title":"Changes taken back","why":"Broken main","max":2,"unit":"","hours":168},
		"shipped-floor":{"title":"Shipped floor","why":"Keep shipping","min":3}
	}}`)
	writeFile(t, dir, ".openfactory.json", `{
		"answers":{
			"upkeep":{"yes":"Weekly upkeep runs in the team schedule","on":"2026-12-20"},
			"second-review":{"skip":"No change this week; review gate stays on","on":"2026-12-20"}
		},
		"expects":{
			"claimed-first":{"station":"build","title":"Claim work first","why":"Avoid duplicate work","file":"WORKFLOW.md","says":["A second   agent reviews","Merge after the gate"]}
		},
		"watch":{"to-land":{"title":"To land","why":"Keep lead time short","max":24,"unit":"h","hours":24}}
	}`)
	return dir
}

func auditAt(t *testing.T, dir string) Report {
	t.Helper()
	r, err := Audit(Options{Repo: dir, Now: testNow})
	if err != nil {
		t.Fatalf("Audit(%s): %v", dir, err)
	}
	if len(r.Rows) != 9 {
		t.Fatalf("rows = %d, want 9", len(r.Rows))
	}
	return r
}

func row(t *testing.T, r Report, id string) Row {
	t.Helper()
	for _, row := range r.Rows {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("row %q not found", id)
	return Row{}
}

func TestGoodRepoPassesAllNineRows(t *testing.T) {
	dir := goodRepo(t)
	r := auditAt(t, dir)
	if r.Broken || !r.OK || !r.Meets || r.ExitCode() != 0 {
		t.Fatalf("good repo not ok: broken=%v ok=%v meets=%v exit=%d findings=%+v", r.Broken, r.OK, r.Meets, r.ExitCode(), r.Findings)
	}
	if r.Met != 9 || r.Total != 9 {
		t.Fatalf("met=%d total=%d, want 9/9", r.Met, r.Total)
	}
	for _, row := range r.Rows {
		if row.Status != StatusOK || row.Broken {
			t.Errorf("row %s status=%s broken=%v detail=%s", row.ID, row.Status, row.Broken, row.Detail)
		}
	}
	if len(r.Findings) != 0 {
		t.Errorf("good repo findings=%+v", r.Findings)
	}
	if r.External != nil {
		t.Errorf("external should be nil when not requested: %+v", r.External)
	}
	text := Render(r)
	for _, want := range []string{"contract-files", "review-gate", "secrets", "openfactory", "9 of 9 rows met", "ok"} {
		if !strings.Contains(text, want) {
			t.Errorf("text render missing %q:\n%s", want, text)
		}
	}
	if strings.ContainsRune(text, '\x1b') {
		t.Errorf("text render contains ANSI escape")
	}
}

func TestMissingRequiredContracts(t *testing.T) {
	dir := goodRepo(t)
	if err := os.Remove(filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "REVIEW.md")); err != nil {
		t.Fatal(err)
	}
	r := auditAt(t, dir)
	if !r.Broken || r.OK || r.ExitCode() == 0 {
		t.Fatalf("missing contracts should break report: %+v", r)
	}
	rr := row(t, r, "contract-files")
	if rr.Status != StatusFail || !strings.Contains(rr.Detail, "2 problems") {
		t.Fatalf("contract-files = %+v", rr)
	}
	foundMissing := map[string]bool{}
	for _, f := range r.Findings {
		if f.Row == "contract-files" && f.ID == "missing-contract" {
			foundMissing[f.File] = true
		}
	}
	if !foundMissing["AGENTS.md"] || !foundMissing["REVIEW.md"] {
		t.Fatalf("missing findings: %+v", r.Findings)
	}
}

func TestDeadCommandsAndImports(t *testing.T) {
	cases := []struct {
		name string
		old  string
		new  string
	}{
		{"missing-script", "`npm test`", "`npm run missing-script`"},
		{"missing-make", "`make build`", "`make nonexistent-target`"},
		{"missing-path", "`./scripts/check.sh`", "`./scripts/missing.sh`"},
		{"missing-import", "@docs/guide.md", "@docs/missing.md"},
		{"fenced-shell", "A second agent reviews", "```bash\nmake missing-in-fence\n```\n\nA second agent reviews"},
		{"bun-missing-script", "`npm test`", "`bun run absent`"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := goodRepo(t)
			p := filepath.Join(dir, "AGENTS.md")
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			content := strings.Replace(string(b), tc.old, tc.new, 1)
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			r := auditAt(t, dir)
			if !r.Broken {
				t.Fatalf("expected broken report")
			}
			rr := row(t, r, "agents-commands")
			if rr.Status != StatusFail {
				t.Fatalf("agents-commands status=%s detail=%s", rr.Status, rr.Detail)
			}
		})
	}
}

func TestReviewGateDetectionAndNegation(t *testing.T) {
	dir := goodRepo(t)
	// Remove all positive gate statements.
	writeFile(t, dir, "AGENTS.md", "# Agent guide\n\nRun `npm test`.\n")
	writeFile(t, dir, "REVIEW.md", "# Review\n\nReview all changes.\n")
	writeFile(t, dir, "WORKFLOW.md", "# Workflow\n\n1. Build.\n2. Merge.\n")
	writeFile(t, dir, "STANDARD.md", "# STANDARD\n\nPlain text.\n")
	r := auditAt(t, dir)
	if rr := row(t, r, "review-gate"); rr.Status != StatusFail {
		t.Fatalf("review-gate status=%s, want fail", rr.Status)
	}
	writeFile(t, dir, "REVIEW.md", "# Review\n\nSecond-agent review is optional for tiny changes.\n")
	r = auditAt(t, dir)
	if rr := row(t, r, "review-gate"); rr.Status != StatusFail {
		t.Fatalf("optional review counted as gate: %+v", rr)
	}
	writeFile(t, dir, "REVIEW.md", "# Review\n\nNo second agent reviews are required.\n")
	r = auditAt(t, dir)
	if rr := row(t, r, "review-gate"); rr.Status != StatusFail {
		t.Fatalf("negated review counted as gate: %+v", rr)
	}
	writeFile(t, dir, "REVIEW.md", "# Review\n\nEvery change is reviewed by another agent before merge. This is mandatory, not optional.\n")
	r = auditAt(t, dir)
	if rr := row(t, r, "review-gate"); rr.Status != StatusOK {
		t.Fatalf("positive gate not detected: %+v", rr)
	}
}

func TestSecretPatternsAreDetectedAndRedacted(t *testing.T) {
	dir := goodRepo(t)
	secretKey := "sk-1234567890abcdefghijklmnop"
	ghToken := "ghp_1234567890abcdefghijklmnopqrstuvwxyz"
	bearer := "Bearer abcdef1234567890"
	writeFile(t, dir, ".mcp.json", fmt.Sprintf(`{"token":%q,"auth":%q,"url":"https://user:%s@example.invalid/x"}`, secretKey, bearer, "hunter2pass"))
	writeFile(t, dir, "AGENTS.md", fmt.Sprintf("# Agent\n\nA second agent reviews every change.\n\nUse %s and %s.\n", secretKey, ghToken))
	r := auditAt(t, dir)
	if rr := row(t, r, "secrets"); rr.Status != StatusFail {
		t.Fatalf("secrets status=%s detail=%s", rr.Status, rr.Detail)
	}
	for _, f := range r.Findings {
		if f.Row != "secrets" || f.ID == "" {
			continue
		}
		for _, needle := range []string{secretKey, ghToken, "abcdef1234567890", "hunter2pass"} {
			if strings.Contains(f.Message, needle) {
				t.Fatalf("finding leaked secret: %+v", f)
			}
		}
	}
	for _, out := range []string{Render(r), mustJSON(t, r)} {
		for _, needle := range []string{secretKey, ghToken, "abcdef1234567890", "hunter2pass"} {
			if strings.Contains(out, needle) {
				t.Fatalf("output leaked secret %q:\n%s", needle, out)
			}
		}
	}
}

func TestSecretPlaceholdersAreNotFlagged(t *testing.T) {
	dir := goodRepo(t)
	writeFile(t, dir, ".mcp.json", `{"token":"${TOKEN}","password":"<your-password>","header":"Authorization: Bearer ${TOKEN}"}`)
	r := auditAt(t, dir)
	if rr := row(t, r, "secrets"); rr.Status != StatusOK {
		t.Fatalf("placeholder secret flagged: %+v", rr)
	}
	if r.Broken {
		t.Fatalf("unexpected broken report: %+v", r.Findings)
	}
}

func TestLimitsValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
		want Status
	}{
		{"valid-watch", `{"watch":{"repairs":{"from":"repairs","title":"Repairs","why":"Why","max":50,"unit":""}}}`, StatusOK},
		{"valid-top-level", `{"shipped":{"title":"Shipped","why":"Why","min":1}}`, StatusOK},
		{"valid-limits-wrapper", `{"limits":{"taken-back":{"from":"taken-back","title":"Taken","why":"Why","max":2}}}`, StatusOK},
		{"empty-object", `{}`, StatusOK},
		{"malformed", `{"watch":`, StatusFail},
		{"not-object", `[]`, StatusFail},
		{"both-min-max", `{"repairs":{"title":"R","why":"W","min":1,"max":2}}`, StatusFail},
		{"no-bounds", `{"repairs":{"title":"R","why":"W"}}`, StatusFail},
		{"missing-title", `{"repairs":{"why":"W","max":2}}`, StatusFail},
		{"missing-why", `{"repairs":{"title":"R","max":2}}`, StatusFail},
		{"bad-from", `{"repairs":{"title":"R","why":"W","max":2,"from":"sideways"}}`, StatusFail},
		{"negative-max-matches-pace", `{"repairs":{"title":"R","why":"W","max":-2}}`, StatusOK},
		{"zero-hours", `{"repairs":{"title":"R","why":"W","max":2,"hours":0}}`, StatusFail},
		{"bad-hours-type", `{"repairs":{"title":"R","why":"W","max":2,"hours":"24"}}`, StatusFail},
		{"unknown-field-tolerated-like-pace", `{"repairs":{"title":"R","why":"W","max":2,"extra":1}}`, StatusOK},
		{"uninferable-id", `{"mystery":{"title":"R","why":"W","max":2}}`, StatusFail},
		{"non-object-entry", `{"watch":{"repairs":5}}`, StatusFail},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := goodRepo(t)
			writeFile(t, dir, "limits.json", tc.body)
			// Keep the watch block out of this test so only limits.json drives the row.
			writeFile(t, dir, ".openfactory.json", `{}`)
			r := auditAt(t, dir)
			rr := row(t, r, "limits")
			if rr.Status != tc.want {
				t.Fatalf("limits status=%s want=%s detail=%s findings=%+v", rr.Status, tc.want, rr.Detail, r.Findings)
			}
			if tc.want == StatusFail && !r.Broken {
				t.Fatalf("failed limits row did not break report")
			}
		})
	}
}

func TestLimitsWatchInOpenFactoryConfig(t *testing.T) {
	dir := goodRepo(t)
	writeFile(t, dir, ".openfactory.json", `{"watch":{"repairs":{"title":"R","why":"W","min":1,"max":2}}}`)
	r := auditAt(t, dir)
	if rr := row(t, r, "limits"); rr.Status != StatusFail {
		t.Fatalf("bad watch in config not caught: %+v", rr)
	}
}

func TestAnswersValidation(t *testing.T) {
	day := func(delta int) string {
		return time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC).AddDate(0, 0, delta).Format("2006-01-02")
	}
	cases := []struct {
		name string
		body string
		want Status
	}{
		{"valid-yes", fmt.Sprintf(`{"answers":{"upkeep":{"yes":"Weekly upkeep stays in the schedule","on":%q}}}`, day(0)), StatusOK},
		{"valid-boundary-180", fmt.Sprintf(`{"answers":{"upkeep":{"yes":"Weekly upkeep stays in the schedule","on":%q}}}`, day(-180)), StatusOK},
		{"valid-future-one-day", fmt.Sprintf(`{"answers":{"upkeep":{"yes":"Weekly upkeep stays in the schedule","on":%q}}}`, day(1)), StatusOK},
		{"expired-181", fmt.Sprintf(`{"answers":{"upkeep":{"yes":"Weekly upkeep stays in the schedule","on":%q}}}`, day(-181)), StatusFail},
		{"future-2-days", fmt.Sprintf(`{"answers":{"upkeep":{"yes":"Weekly upkeep stays in the schedule","on":%q}}}`, day(2)), StatusFail},
		{"both-yes-skip", fmt.Sprintf(`{"answers":{"upkeep":{"yes":"Weekly upkeep stays in the schedule","skip":"Weekly upkeep is skipped for now","on":%q}}}`, day(0)), StatusFail},
		{"neither", fmt.Sprintf(`{"answers":{"upkeep":{"on":%q}}}`, day(0)), StatusFail},
		{"short-answer", fmt.Sprintf(`{"answers":{"upkeep":{"yes":"short","on":%q}}}`, day(0)), StatusFail},
		{"unknown-row", fmt.Sprintf(`{"answers":{"bogus":{"yes":"Weekly upkeep stays in the schedule","on":%q}}}`, day(0)), StatusFail},
		{"missing-on", `{"answers":{"upkeep":{"yes":"Weekly upkeep stays in the schedule"}}}`, StatusFail},
		{"bad-date", `{"answers":{"upkeep":{"yes":"Weekly upkeep stays in the schedule","on":"2026-02-30"}}}`, StatusFail},
		{"bad-date-format", `{"answers":{"upkeep":{"yes":"Weekly upkeep stays in the schedule","on":"28/12/2026"}}}`, StatusFail},
		{"answer-not-object", `{"answers":{"upkeep":"yes"}}`, StatusFail},
		{"answers-not-object", `{"answers":[]}`, StatusFail},
		{"unknown-top-field", `{"extra":1}`, StatusFail},
		{"malformed-json", `{"answers":`, StatusFail},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := goodRepo(t)
			writeFile(t, dir, ".openfactory.json", tc.body)
			r := auditAt(t, dir)
			rr := row(t, r, "answers")
			if rr.Status != tc.want {
				t.Fatalf("answers status=%s want=%s detail=%s findings=%+v", rr.Status, tc.want, rr.Detail, r.Findings)
			}
		})
	}
}

func TestCustomExpects(t *testing.T) {
	dir := goodRepo(t)
	// Whitespace difference and list form both match after collapsing whitespace.
	r := auditAt(t, dir)
	if rr := row(t, r, "expects"); rr.Status != StatusOK {
		t.Fatalf("good expects failed: %+v", rr)
	}

	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("TOP SECRET OUTSIDE CONTENT"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		body  string
		setup func(t *testing.T, dir string)
		want  Status
		leak  string
	}{
		{
			"missing-file",
			`{"expects":{"claimed":{"station":"build","title":"T","why":"W","file":"NOPE.md"}}}`,
			nil, StatusFail, "",
		},
		{
			"path-traversal",
			`{"expects":{"claimed":{"station":"build","title":"T","why":"W","file":"../../etc/passwd","says":"root"}}}`,
			nil, StatusFail, "root:x:",
		},
		{
			"absolute-path",
			`{"expects":{"claimed":{"station":"check","title":"T","why":"W","file":"/etc/passwd","says":"root"}}}`,
			nil, StatusFail, "root:x:",
		},
		{
			"backslash-path",
			`{"expects":{"claimed":{"station":"check","title":"T","why":"W","file":"..\\..\\etc\\passwd"}}}`,
			nil, StatusFail, "",
		},
		{
			"symlink-outside",
			`{"expects":{"claimed":{"station":"ship","title":"T","why":"W","file":"link.txt","says":"TOP SECRET OUTSIDE CONTENT"}}}`,
			func(t *testing.T, dir string) {
				if err := os.Symlink(outside, filepath.Join(dir, "link.txt")); err != nil {
					t.Fatal(err)
				}
			}, StatusFail, "TOP SECRET OUTSIDE CONTENT",
		},
		{
			"missing-says-text",
			`{"expects":{"claimed":{"station":"build","title":"T","why":"W","file":"WORKFLOW.md","says":"this text is absent"}}}`,
			nil, StatusFail, "",
		},
		{
			"bad-station",
			`{"expects":{"claimed":{"station":"deploy","title":"T","why":"W","file":"WORKFLOW.md"}}}`,
			nil, StatusFail, "",
		},
		{
			"extra-field",
			`{"expects":{"claimed":{"station":"build","title":"T","why":"W","file":"WORKFLOW.md","extra":true}}}`,
			nil, StatusFail, "",
		},
		{
			"too-many-says",
			`{"expects":{"claimed":{"station":"build","title":"T","why":"W","file":"WORKFLOW.md","says":["a","b","c","d","e","f","g","h","i","j","k"]}}}`,
			nil, StatusFail, "",
		},
		{
			"standard-row-collision",
			`{"expects":{"upkeep":{"station":"build","title":"T","why":"W","file":"WORKFLOW.md"}}}`,
			nil, StatusFail, "",
		},
		{
			"bad-id",
			`{"expects":{"Bad_ID":{"station":"build","title":"T","why":"W","file":"WORKFLOW.md"}}}`,
			nil, StatusFail, "",
		},
		{
			"missing-title",
			`{"expects":{"claimed":{"station":"build","why":"W","file":"WORKFLOW.md"}}}`,
			nil, StatusFail, "",
		},
		{
			"says-wrong-type",
			`{"expects":{"claimed":{"station":"build","title":"T","why":"W","file":"WORKFLOW.md","says":5}}}`,
			nil, StatusFail, "",
		},
		{
			"expects-not-object",
			`{"expects":[]}`,
			nil, StatusFail, "",
		},
		{
			"malformed-json",
			`{"expects":`,
			nil, StatusFail, "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := goodRepo(t)
			writeFile(t, dir, ".openfactory.json", tc.body)
			if tc.setup != nil {
				tc.setup(t, dir)
			}
			r := auditAt(t, dir)
			rr := row(t, r, "expects")
			if rr.Status != tc.want {
				t.Fatalf("expects status=%s want=%s detail=%s", rr.Status, tc.want, rr.Detail)
			}
			if rr.Status != StatusOK && !r.Broken {
				t.Fatalf("failed expects row did not break report")
			}
			all := Render(r) + mustJSON(t, r)
			if tc.leak != "" && strings.Contains(all, tc.leak) {
				t.Fatalf("report leaked content %q:\n%s", tc.leak, all)
			}
		})
	}
}

func TestTooManyExpects(t *testing.T) {
	dir := goodRepo(t)
	var b strings.Builder
	b.WriteString(`{"expects":{`)
	for i := 0; i < 51; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `"custom-%d":{"station":"find","title":"T","why":"W","file":"WORKFLOW.md"}`, i)
	}
	b.WriteString(`}}`)
	writeFile(t, dir, ".openfactory.json", b.String())
	r := auditAt(t, dir)
	if rr := row(t, r, "expects"); rr.Status != StatusFail {
		t.Fatalf("51 expects should fail: %+v", rr)
	}
}

func TestHostileFilesAreSafeAndBounded(t *testing.T) {
	t.Run("symlink-contract-outside", func(t *testing.T) {
		outsideDir := t.TempDir()
		outside := filepath.Join(outsideDir, "secret.md")
		writeFile(t, outsideDir, "secret.md", "SECRET-CONTENT sk-1234567890abcdefghijklmnop\n")
		dir := goodRepo(t)
		if err := os.Remove(filepath.Join(dir, "AGENTS.md")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(dir, "AGENTS.md")); err != nil {
			t.Fatal(err)
		}
		r := auditAt(t, dir)
		if !r.Broken {
			t.Fatalf("symlink outside should break report")
		}
		if rr := row(t, r, "contract-files"); rr.Status != StatusFail {
			t.Fatalf("contract-files=%+v", rr)
		}
		all := Render(r) + mustJSON(t, r)
		if strings.Contains(all, "SECRET-CONTENT") || strings.Contains(all, "sk-1234567890") {
			t.Fatalf("outside content leaked into report:\n%s", all)
		}
	})
	t.Run("huge-file", func(t *testing.T) {
		dir := goodRepo(t)
		p := filepath.Join(dir, "AGENTS.md")
		if err := os.Truncate(p, maxFileBytes+100); err != nil {
			t.Fatal(err)
		}
		r := auditAt(t, dir)
		if !r.Broken {
			t.Fatalf("huge AGENTS should break report")
		}
		if rr := row(t, r, "contract-files"); rr.Status != StatusFail || !strings.Contains(rr.Detail, "large") && !strings.Contains(rr.Detail, "too large") {
			t.Fatalf("contract-files=%+v", rr)
		}
		// Other huge optional files must also fail their row without hanging.
		for _, name := range []string{"limits.json", ".openfactory.json", "STANDARD.md"} {
			if err := os.Truncate(filepath.Join(dir, name), maxFileBytes+100); err != nil {
				t.Fatal(err)
			}
		}
		r = auditAt(t, dir)
		for _, id := range []string{"limits", "answers", "expects", "standard"} {
			if rr := row(t, r, id); rr.Status != StatusFail {
				t.Errorf("row %s status=%s, want fail for huge file", id, rr.Status)
			}
		}
	})
	t.Run("binary-file", func(t *testing.T) {
		dir := goodRepo(t)
		writeFile(t, dir, "AGENTS.md", "# Agent\n\x00\xff\xfe binary\n")
		r := auditAt(t, dir)
		if rr := row(t, r, "contract-files"); rr.Status != StatusFail || !strings.Contains(rr.Detail, "binary") {
			t.Fatalf("contract-files=%+v", rr)
		}
		if !r.Broken || r.ExitCode() == 0 {
			t.Fatalf("binary contract should exit non-zero")
		}
	})
	t.Run("control-and-bidi-characters-are-sanitized", func(t *testing.T) {
		dir := goodRepo(t)
		writeFile(t, dir, "limits.json", "{\"bad\u202eid\":{\"title\":\"T\",\"why\":\"W\",\"max\":1,\"extra\":\"\u202e\x01\"}}")
		r := auditAt(t, dir)
		text := Render(r) + mustJSON(t, r)
		for _, bad := range []string{"\u202e", "\x01", "\x7f"} {
			if strings.Contains(text, bad) {
				t.Fatalf("report contains unsafe rune %q: %q", bad, text)
			}
		}
	})
	t.Run("read-only-and-no-writes", func(t *testing.T) {
		dir := goodRepo(t)
		before := snapshotDir(t, dir)
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0o755)
		r := auditAt(t, dir)
		if r.Broken {
			t.Fatalf("read-only good repo broke: %+v", r.Findings)
		}
		os.Chmod(dir, 0o755)
		after := snapshotDir(t, dir)
		if before != after {
			t.Fatalf("audit changed repository:\nbefore:\n%s\nafter:\n%s", before, after)
		}
	})
}

func snapshotDir(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s %s %d\n", rel, fi.Mode(), fi.ModTime().UnixNano())
		if fi.Mode().IsRegular() {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			fmt.Fprintf(&b, "%x\n", data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestExternalDelegation(t *testing.T) {
	dir := goodRepo(t)
	origRunner := externalRunner
	defer func() { externalRunner = origRunner }()

	t.Run("default-needs-no-binary", func(t *testing.T) {
		r, err := Audit(Options{
			Repo: dir, Now: testNow,
			LookPath: func(string) (string, error) {
				panic("LookPath must not be called unless external check is requested")
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if row(t, r, "openfactory").Status != StatusOK {
			t.Fatalf("openfactory row=%+v", row(t, r, "openfactory"))
		}
		if r.External != nil {
			t.Fatalf("external should be nil: %+v", r.External)
		}
	})
	t.Run("requested-but-not-found-warns", func(t *testing.T) {
		r, err := Audit(Options{
			Repo: dir, Now: testNow, OpenFactory: true,
			LookPath: func(string) (string, error) { return "", errors.New("not found") },
		})
		if err != nil {
			t.Fatal(err)
		}
		rr := row(t, r, "openfactory")
		if rr.Status != StatusWarn {
			t.Fatalf("row=%+v, want warn", rr)
		}
		if r.Broken || r.ExitCode() != 0 {
			t.Fatalf("missing optional binary should not break report")
		}
		if r.External == nil || r.External.Requested != true || r.External.Ran {
			t.Fatalf("external=%+v", r.External)
		}
	})
	t.Run("passing-external-report", func(t *testing.T) {
		externalRunner = func(ctx context.Context, bin string, args []string, wd string, env []string) ([]byte, int, string, error) {
			if len(args) != 3 || args[0] != "check" || args[1] != "--json" || args[2] != dir {
				t.Errorf("unexpected external args: %v", args)
			}
			return []byte(`{"meets":true,"met":9,"total":9,"rows":[{"id":"upkeep","state":"pass"}],"findings":[]}`), 0, "", nil
		}
		r, err := Audit(Options{Repo: dir, Now: testNow, OpenFactory: true, LookPath: func(string) (string, error) { return "/bin/true", nil }})
		if err != nil {
			t.Fatal(err)
		}
		if rr := row(t, r, "openfactory"); rr.Status != StatusOK || !strings.Contains(rr.Detail, "9 of 9") {
			t.Fatalf("row=%+v", rr)
		}
		if r.External == nil || !r.External.Ran || r.External.Meets == nil || !*r.External.Meets {
			t.Fatalf("external=%+v", r.External)
		}
		if r.Broken || r.ExitCode() != 0 {
			t.Fatalf("passing external should not break report")
		}
	})
	t.Run("failing-external-report-is-redacted", func(t *testing.T) {
		secret := "sk-externalsecret1234567890abcdef"
		externalRunner = func(ctx context.Context, bin string, args []string, wd string, env []string) ([]byte, int, string, error) {
			out := fmt.Sprintf(`{"meets":false,"met":1,"total":9,"rows":[{"id":"upkeep","state":"fail"}],"findings":[{"row":"upkeep","level":"problem","id":"scheduled","message":"leaked %s here","file":"AGENTS.md","line":2}]}`, secret)
			return []byte(out), 1, "", nil
		}
		r, err := Audit(Options{Repo: dir, Now: testNow, OpenFactory: true, LookPath: func(string) (string, error) { return "/bin/true", nil }})
		if err != nil {
			t.Fatal(err)
		}
		rr := row(t, r, "openfactory")
		if rr.Status != StatusFail || !strings.Contains(rr.Detail, "upkeep") {
			t.Fatalf("row=%+v", rr)
		}
		if !r.Broken || r.ExitCode() == 0 {
			t.Fatalf("failing external should break report")
		}
		all := Render(r) + mustJSON(t, r)
		if strings.Contains(all, secret) {
			t.Fatalf("external secret leaked:\n%s", all)
		}
		if !strings.Contains(all, "[hidden]") {
			t.Fatalf("external secret was not redacted:\n%s", all)
		}
	})
	t.Run("malformed-external-output-fails", func(t *testing.T) {
		externalRunner = func(ctx context.Context, bin string, args []string, wd string, env []string) ([]byte, int, string, error) {
			return []byte("not json"), 2, "boom", nil
		}
		r, err := Audit(Options{Repo: dir, Now: testNow, OpenFactory: true, LookPath: func(string) (string, error) { return "/bin/true", nil }})
		if err != nil {
			t.Fatal(err)
		}
		if rr := row(t, r, "openfactory"); rr.Status != StatusFail {
			t.Fatalf("row=%+v", rr)
		}
	})
}

func TestInvalidRepoRoot(t *testing.T) {
	r, err := Audit(Options{Repo: filepath.Join(t.TempDir(), "does-not-exist"), Now: testNow})
	if err == nil {
		t.Fatal("expected error for missing repo")
	}
	if len(r.Rows) != 9 {
		t.Fatalf("rows=%d, want 9", len(r.Rows))
	}
	if !r.Broken || r.ExitCode() == 0 {
		t.Fatalf("invalid root report should be broken: %+v", r)
	}
	if strings.Contains(err.Error(), "\x00") {
		t.Fatalf("error contains NUL")
	}
}

func TestAuditDoesNotFollowRepoInsideSymlinkTraversal(t *testing.T) {
	// A symlinked subdirectory inside the repo must not let an @import escape.
	dir := goodRepo(t)
	outside := t.TempDir()
	writeFile(t, outside, "secret.md", "outside")
	if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "AGENTS.md", "# Agent\n\nA second agent reviews every change.\n\n@linked/secret.md\n")
	r := auditAt(t, dir)
	if rr := row(t, r, "agents-commands"); rr.Status != StatusFail {
		t.Fatalf("import through symlink escape should fail: %+v", rr)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSecretPrefiltersCoverAllKeyBranches(t *testing.T) {
	t.Parallel()
	samples := []struct {
		name string
		line string
		kind string
	}{
		{"sk-dash", "key = sk-1234567890abcdef1234", "api-key"},
		{"sk-live", "key = sk_live_1234567890abcdef12", "api-key"},
		{"rk-test", "key = rk_test_1234567890abcdef12", "api-key"},
		{"ghp", "tok = ghp_1234567890abcdefghijklmnopqrstuvwxyz", "api-key"},
		{"github-pat", "tok = github_pat_1234567890abcdefghijklmnopqrstuvwxyz", "api-key"},
		{"xoxb", "tok = xoxb-1234567890abcdef1234", "api-key"},
		{"akia", "aws = AKIA1234567890ABCDEF", "api-key"},
		{"asia", "aws = ASIA1234567890ABCDEF", "api-key"},
		{"aiza", "gcp = AIza1234567890abcdefghijklmnopqrstuvwxyz", "api-key"},
		{"glpat", "gl  = glpat-1234567890abcdef1234", "api-key"},
		{"npm", "npm = npm_1234567890abcdefghijklmnopqrstuvwxyz", "api-key"},
		{"pypi", "py  = pypi-1234567890abcdefghijklmnopqrstuvwxyz", "api-key"},
		{"private-key", "-----BEGIN RSA PRIVATE KEY-----", "private-key"},
		{"url-pass", "https://alice:s3cr3tp4ss@example.invalid/db", "url-password"},
		{"bearer-mixed", "Authorization: BeArEr abcdef1234567890", "auth-token"},
		{"basic-mixed", "Authorization: BaSiC abcdef1234567890", "auth-token"},
		{"basic-unicode-fold", "Authorization: ba\u017fic abcdef1234567890", "auth-token"},
		{"named-secret", "api_key=AbCdEf1234567890", "named-secret"},
	}
	for _, tc := range samples {
		t.Run(tc.name, func(t *testing.T) {
			hits := scanSecretsData("sample.txt", []byte(tc.line))
			found := false
			for _, h := range hits {
				if h.Kind == tc.kind {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("scanSecretsData missed %s (%q): hits=%+v", tc.kind, tc.line, hits)
			}
			redacted := cleanText(tc.line)
			if !strings.Contains(redacted, "[hidden]") {
				t.Fatalf("cleanText did not redact %s: got %q", tc.name, redacted)
			}
		})
	}
}

func TestSplitCommandPartsParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want []string
	}{
		{"npm test", []string{"npm test"}},
		{"npm test & bg", []string{"npm test & bg"}},
		{"a && b || c | d ; e", []string{"a ", " b ", " c ", " d ", " e"}},
		{"cmd;", []string{"cmd", ""}},
		{"a&&b", []string{"a", "b"}},
		{"a\x00b", []string{"a", "b"}},
	}
	for _, tc := range cases {
		if got := splitCommandParts(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("splitCommandParts(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestVaultCachesRepeatedReadsAndExists(t *testing.T) {
	t.Parallel()
	dir := goodRepo(t)
	v, err := newVault(dir)
	if err != nil {
		t.Fatal(err)
	}
	data1, issue1 := v.read("AGENTS.md")
	if issue1 != nil || len(data1) == 0 {
		t.Fatalf("first read failed: %v", issue1)
	}
	if !v.exists("AGENTS.md") {
		t.Fatal("exists(AGENTS.md) = false after read")
	}
	// A cached read must not touch disk again: removing the file leaves the cached data intact.
	if err := os.Remove(filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	data2, issue2 := v.read("AGENTS.md")
	if issue2 != nil || string(data2) != string(data1) {
		t.Fatalf("cached read mismatch: issue=%v", issue2)
	}
	if !v.exists("AGENTS.md") {
		t.Fatal("exists(AGENTS.md) did not use the cache after removal")
	}

	// exists caches hits and misses independently of read.
	writeFile(t, dir, "only-exists.txt", "x")
	if !v.exists("only-exists.txt") {
		t.Fatal("exists(only-exists.txt) = false before removal")
	}
	if err := os.Remove(filepath.Join(dir, "only-exists.txt")); err != nil {
		t.Fatal(err)
	}
	if !v.exists("only-exists.txt") {
		t.Fatal("cached exists hit was lost after removal")
	}
	if v.exists("later.txt") {
		t.Fatal("exists(later.txt) = true before creation")
	}
	writeFile(t, dir, "later.txt", "x")
	if v.exists("later.txt") {
		t.Fatal("cached exists miss was not preserved after creation")
	}

	// Missing reads are cached too.
	if _, miss := v.read("does-not-exist.md"); miss == nil || miss.Code != "missing" {
		t.Fatalf("missing read = %v", miss)
	}
	writeFile(t, dir, "does-not-exist.md", "now present")
	if _, miss := v.read("does-not-exist.md"); miss == nil || miss.Code != "missing" {
		t.Fatalf("cached missing read = %v", miss)
	}
}
