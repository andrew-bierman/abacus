package core

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func refVersioned(v any, demo bool) (map[string]json.RawMessage, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	m["schema_version"] = json.RawMessage(strconv.Itoa(SchemaVersion))
	if demo {
		m["demo"] = json.RawMessage("true")
	}
	return m, nil
}

func refReportJSON(v any, demo bool) ([]byte, error) {
	m, err := refVersioned(v, demo)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func refReportJSONCompact(v any, demo bool) ([]byte, error) {
	m, err := refVersioned(v, demo)
	if err != nil {
		return nil, err
	}
	return json.Marshal(m)
}

func TestReportJSONByteForByteParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		val  any
	}{
		{
			name: "task list report with html and nested arrays",
			val: TaskListReport{
				Header: Header{Domain: DomainTasks, Title: "Tasks", State: Connected, Summary: "2 <tasks> & \"quotes\""},
				Preset: "open",
				Sort:   "priority",
				Rows: []TaskRow{
					{ID: "t-1", Title: "Fix <a> & b \\ path", Status: "open", Priority: 1, Labels: []string{"ui", "perf"}},
					{ID: "t-2", Title: "Unicode \u2028\u2029 café", Status: "closed", Priority: 2},
				},
				Matched:  2,
				Total:    2,
				Ready:    1,
				Tracker:  "abacus",
				Warnings: []string{"warn 1"},
			},
		},
		{
			name: "empty struct",
			val:  struct{}{},
		},
		{
			name: "empty slices and nested empty objects",
			val: TaskListReport{
				Rows: []TaskRow{},
			},
		},
		{
			name: "pre-existing schema_version and demo overwritten",
			val: map[string]any{
				"schema_version": 999,
				"demo":           false,
				"z":              1,
				"a":              []int{1, 2, 3},
			},
		},
		{
			name: "escaped top-level key falls back cleanly",
			val: map[string]any{
				`a"b`: 1,
				`c\d`: 2,
				`x<y`: 3,
			},
		},
		{
			name: "task detail report with pointers",
			val: TaskDetailReport{
				Header:      Header{Domain: DomainTasks, State: Connected},
				Row:         TaskRow{ID: "t-9", Title: "Detail"},
				Description: "line1\nline2",
				Parent:      &TaskRef{ID: "t-0", Title: "Epic", Status: "open"},
				Comments:    []TaskCommentView{{Author: "alice", Text: "hello"}},
			},
		},
	}

	for _, tc := range cases {
		for _, demo := range []bool{false, true} {
			gotCompact, err := ReportJSONCompact(tc.val, demo)
			if err != nil {
				t.Fatalf("%s (demo=%v) ReportJSONCompact err: %v", tc.name, demo, err)
			}
			wantCompact, err := refReportJSONCompact(tc.val, demo)
			if err != nil {
				t.Fatalf("%s (demo=%v) refReportJSONCompact err: %v", tc.name, demo, err)
			}
			if !bytes.Equal(gotCompact, wantCompact) {
				t.Fatalf("%s (demo=%v) compact mismatch:\n got: %s\nwant: %s", tc.name, demo, gotCompact, wantCompact)
			}

			var gotPretty []byte
			if demo {
				gotPretty, err = DemoReportJSON(tc.val)
			} else {
				gotPretty, err = ReportJSON(tc.val)
			}
			if err != nil {
				t.Fatalf("%s (demo=%v) ReportJSON err: %v", tc.name, demo, err)
			}
			wantPretty, err := refReportJSON(tc.val, demo)
			if err != nil {
				t.Fatalf("%s (demo=%v) refReportJSON err: %v", tc.name, demo, err)
			}
			if !bytes.Equal(gotPretty, wantPretty) {
				t.Fatalf("%s (demo=%v) pretty mismatch:\n got:\n%s\nwant:\n%s", tc.name, demo, gotPretty, wantPretty)
			}
		}
	}

	// Non-object values still return an unmarshal error cleanly.
	for _, bad := range []any{[]int{1, 2}, "hello", 42, nil} {
		if _, err := ReportJSONCompact(bad, false); err == nil {
			t.Errorf("ReportJSONCompact(%T) succeeded, want error", bad)
		}
	}
}

func TestGateOfPrefilterParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw  string
		want string
	}{
		{"", ""},
		{"null", ""},
		{"{}", ""},
		{`{"gate":"all-children"}`, ""},
		{`{"gate":"any-children"}`, GateAnyChildren},
		{`"{\"gate\":\"any-children\"}"`, GateAnyChildren},
		{`{"gate":"\u0061ny-children"}`, GateAnyChildren},
		{`"{\"gate\":\"\\u0061ny-children\"}"`, GateAnyChildren},
	}
	for _, tc := range cases {
		if got := GateOf(json.RawMessage(tc.raw)); got != tc.want {
			t.Errorf("GateOf(%s) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestDeclarativeValidationAndTOMLStreamingParity(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"GITHUB_TOKEN", "_A1", "a", "1BAD", "BAD-NAME", "ghp_secret123", "GHP_SECRET123", "github_pat_abc", ""} {
		wantErr := raw != "" && (!envVarNameRE.MatchString(raw) || strings.HasPrefix(strings.ToLower(raw), "ghp_") || strings.HasPrefix(strings.ToLower(raw), "github_pat_"))
		err := validateEnvVarName("f", raw)
		if (err != nil) != wantErr {
			t.Errorf("validateEnvVarName(%q) err=%v, wantErr=%v", raw, err, wantErr)
		}
	}
	refGitHubRepoRE := regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	for _, slug := range []string{"octocat/hello-world", "a.b/c_d-1", "noslash", "/leading", "trailing/", "a/b/c", "bad space/repo"} {
		want := refGitHubRepoRE.MatchString(slug)
		if got := isValidGitHubRepoSlug(slug); got != want {
			t.Errorf("isValidGitHubRepoSlug(%q) = %v, want %v", slug, got, want)
		}
	}

	// Verify CRLF + escaped quotes in array + trailing comments parse cleanly.
	toml := "version = 1\r\n[[probes]]\r\nname = \"p1\" # comment\r\ncontract = \"abacus.quota.v1\"\r\ncmd = [\"sh\", \"-c\", \"echo \\\"a,b\\\" # not comment\"]\r\n"
	cfg, err := ParseDeclarativeTOML([]byte(toml))
	if err != nil {
		t.Fatalf("ParseDeclarativeTOML: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(cfg.Probes) != 1 || len(cfg.Probes[0].Cmd) != 3 || cfg.Probes[0].Cmd[2] != `echo "a,b" # not comment` {
		t.Fatalf("unexpected parsed cmd: %+v", cfg.Probes)
	}
}
