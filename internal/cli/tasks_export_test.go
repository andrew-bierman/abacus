package cli_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/app"
	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

var taskExportFormats = []string{"json", "csv", "markdown"}

type exportSource struct {
	*modtest.Fake
	snapshot core.TaskSnapshot
	err      error
	reads    int
	bounded  bool
}

func newExportSource(s core.TaskSnapshot) *exportSource {
	return &exportSource{
		Fake:     &modtest.Fake{IDStr: "bd", Det: core.Detection{State: core.Ready}},
		snapshot: s,
	}
}

func (s *exportSource) Snapshot(ctx context.Context) (core.TaskSnapshot, error) {
	s.reads++
	_, s.bounded = ctx.Deadline()
	return s.snapshot, s.err
}

type exportJSONDocument struct {
	Demo          bool
	SchemaVersion int `json:"schema_version"`
	Rows          []struct {
		ID, Status, Type, Assignee, Title string
		Priority                          int
	}
}

func decodeExportJSON(t *testing.T, out string) exportJSONDocument {
	t.Helper()
	var doc exportJSONDocument
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func parseExportCSV(t *testing.T, out string) [][]string {
	t.Helper()
	cells, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return cells
}

func TestTasksExportDemoGoldens(t *testing.T) {
	wantIDs := []string{"ac-12", "ac-01", "ac-15", "ac-20", "ac-04", "ac-09", "ac-16", "ac-21", "ac-25", "ac-03", "ac-27", "ac-30", "ac-33", "ac-36"}
	for _, format := range taskExportFormats {
		t.Run(format, func(t *testing.T) {
			var out, errOut bytes.Buffer
			d := cli.Deps{Out: &out, Err: &errOut, Build: func(o cli.Options) *core.Registry {
				if !o.Demo {
					t.Fatal("demo option was lost")
				}
				return app.Build(o, app.Env{})
			}}
			args := []string{"tasks", "export", "--format", format, "--demo"}
			if format == "markdown" {
				d.Getenv = func(key string) string {
					if key == "ABACUS_DEMO" {
						return "1"
					}
					return ""
				}
				args = args[:len(args)-1]
			}
			if code := cli.Run(args, d); code != core.ExitOK || errOut.Len() != 0 {
				t.Fatalf("exit %d, stderr %q", code, &errOut)
			}
			var ids []string
			ext := format
			switch format {
			case "json":
				doc := decodeExportJSON(t, out.String())
				if !doc.Demo || doc.SchemaVersion != 1 {
					t.Fatalf("bad demo envelope: %+v", doc)
				}
				for _, row := range doc.Rows {
					ids = append(ids, row.ID)
				}
			case "csv":
				for _, row := range parseExportCSV(t, out.String())[1:] {
					ids = append(ids, row[0])
				}
			case "markdown":
				ext = "md"
				for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n")[2:] {
					ids = append(ids, strings.TrimSpace(strings.Split(line, "|")[1]))
				}
			}
			if !reflect.DeepEqual(ids, wantIDs) || !strings.Contains(out.String(), "closed") {
				t.Fatalf("task order or closed status missing: %v\n%s", ids, &out)
			}
			want, err := os.ReadFile(filepath.Join("testdata", "tasks-export.golden."+ext))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out.Bytes(), want) {
				t.Fatalf("golden mismatch\nwant:\n%s\ngot:\n%s", want, &out)
			}
		})
	}
}

func TestTasksExportEscapingAndWarnings(t *testing.T) {
	titles := []string{"=literal, \"quoted\"\nsecond line", "+literal", "-literal", "@literal", "plain | \\ ` [link] * _ ~ <tag> &\r\nnext"}
	var issues []core.TaskIssue
	for i, title := range titles {
		issues = append(issues, core.TaskIssue{
			ID: string(rune('a' + i)), Title: title, Status: "in_progress", Priority: i, Type: "task",
		})
	}
	issues[0].Assignee = "@fixture"
	src := newExportSource(core.TaskSnapshot{Issues: issues, Warnings: []string{"fixture warning"}})
	for _, format := range taskExportFormats {
		t.Run(format, func(t *testing.T) {
			reads := src.reads
			code, out, errOut := runTasks(t, []core.Module{src}, "tasks", "export", "--format", format)
			if code != core.ExitOK || !strings.Contains(errOut, "warning: fixture warning") || strings.Contains(out, "fixture warning") {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
			}
			if src.reads != reads+1 || !src.bounded {
				t.Fatalf("wanted one bounded snapshot, got %d reads and bounded=%t", src.reads-reads, src.bounded)
			}
			switch format {
			case "json":
				doc := decodeExportJSON(t, out)
				if doc.Demo || doc.SchemaVersion != 1 || len(doc.Rows) != len(titles) || doc.Rows[0].Assignee != "@fixture" {
					t.Fatalf("unexpected JSON: %+v", doc)
				}
				for i, row := range doc.Rows {
					if row.Title != titles[i] || row.Priority != i || row.Status != "in_progress" {
						t.Fatalf("row %d changed: %+v", i, row)
					}
				}
			case "csv":
				records := parseExportCSV(t, out)
				wantHeader := []string{"id", "status", "priority", "type", "assignee", "title"}
				if len(records) != len(titles)+1 || !reflect.DeepEqual(records[0], wantHeader) || records[1][4] != "'@fixture" {
					t.Fatalf("unexpected CSV: %q", records)
				}
				for i, row := range records[1:] {
					want := strings.ReplaceAll(titles[i], "\r\n", "\n") // csv.Reader normalizes CRLF.
					if i < 4 {
						want = "'" + want
					}
					if row[3] != "task" || row[5] != want {
						t.Errorf("row %d: got %q, want title %q", i, row, want)
					}
				}
			case "markdown":
				want := "| e | in\\_progress | 4 | task |  | plain \\| \\\\ \\` \\[link\\] \\* \\_ \\~ &lt;tag&gt; &amp; next |"
				if strings.Count(out, "\n") != len(titles)+2 || !strings.Contains(out, want) || !strings.Contains(out, "\"quoted\" second line |") {
					t.Fatalf("Markdown cells changed shape:\n%s", out)
				}
			}
		})
	}
}

func TestTasksExportCSVNeutralizesSpreadsheetFormulaPrefixes(t *testing.T) {
	hostile := []string{"=1+1", "+1", "-1", "@SUM(A1)", "\t=1+1", "\r=1+1", "\n=1+1"}
	issues := make([]core.TaskIssue, len(hostile))
	for i, title := range hostile {
		issues[i] = core.TaskIssue{ID: string(rune('a' + i)), Title: title, Status: "open", Type: "task"}
	}
	code, out, errOut := runTasks(t, []core.Module{newExportSource(core.TaskSnapshot{Issues: issues})}, "tasks", "export", "--format", "csv")
	if code != core.ExitOK || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	records := parseExportCSV(t, out)
	if len(records) != len(hostile)+1 {
		t.Fatalf("got %d records, want %d: %q", len(records), len(hostile)+1, records)
	}
	for i, want := range hostile {
		if got := records[i+1][5]; got != "'"+want {
			t.Errorf("row %d: title %q was not neutralized", i, got)
		}
	}
}

type exportBrokenWriter struct{}

func (exportBrokenWriter) Write([]byte) (int, error) { return 0, errors.New("fixture stdout failure") }

func TestTasksExportEmptyAndFailures(t *testing.T) {
	empty := newExportSource(core.TaskSnapshot{})
	bad := newExportSource(core.TaskSnapshot{Issues: []core.TaskIssue{{ID: "partial"}}})
	bad.err = errors.New("fixture snapshot failure")
	for _, format := range taskExportFormats {
		t.Run(format, func(t *testing.T) {
			args := []string{"tasks", "export", "--format", format}
			code, out, errOut := runTasks(t, []core.Module{empty}, args...)
			if code != core.ExitOK || errOut != "" {
				t.Fatalf("empty: exit %d, stderr %q", code, errOut)
			}
			want := map[string]string{
				"json":     "{\n  \"rows\": [],\n  \"schema_version\": 1\n}\n",
				"csv":      "id,status,priority,type,assignee,title\n",
				"markdown": "| id | status | priority | type | assignee | title |\n| --- | --- | --- | --- | --- | --- |\n",
			}
			if out != want[format] {
				t.Fatalf("empty %s = %q", format, out)
			}
			for _, failure := range []struct {
				modules []core.Module
				message string
			}{
				{nil, "not connected"},
				{[]core.Module{bad}, "fixture snapshot failure"},
			} {
				code, out, errOut = runTasks(t, failure.modules, args...)
				if code != core.ExitFail || out != "" || !strings.Contains(errOut, failure.message) {
					t.Fatalf("read failure: exit %d, stdout %q, stderr %q", code, out, errOut)
				}
			}
			var stderr bytes.Buffer
			code = cli.Run(args, cli.Deps{Out: exportBrokenWriter{}, Err: &stderr, Build: func(cli.Options) *core.Registry {
				return core.NewRegistry(empty)
			}})
			if code != core.ExitFail || !strings.Contains(stderr.String(), "fixture stdout failure") {
				t.Fatalf("write failure: exit %d, stderr %q", code, &stderr)
			}
		})
	}
}

func TestTasksExportUsageAndHelp(t *testing.T) {
	var out, errOut bytes.Buffer
	d := cli.Deps{Out: &out, Err: &errOut, Build: func(cli.Options) *core.Registry {
		t.Fatal("invalid arguments or help resolved a provider")
		return nil
	}}
	for _, rest := range [][]string{
		nil, {"--format"}, {"--format="}, {"--format", "JSON"}, {"--format", "xml"},
		{"--format", "csv", "extra"}, {"--format", "csv", "--all"},
		{"--format", "csv", "--demo", "--tracker", "/fixture/tracker"},
	} {
		out.Reset()
		errOut.Reset()
		args := append([]string{"tasks", "export"}, rest...)
		if code := cli.Run(args, d); code != core.ExitUsage || out.Len() != 0 || errOut.Len() == 0 {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, &out, &errOut)
		}
	}
	for _, check := range []struct{ args, words []string }{
		{[]string{"tasks", "--help"}, []string{"export"}},
		{[]string{"tasks", "export", "--help"}, []string{"--format json|csv|markdown", "--demo", "--tracker DIR"}},
	} {
		out.Reset()
		errOut.Reset()
		if code := cli.Run(check.args, d); code != core.ExitOK || errOut.Len() != 0 {
			t.Fatalf("%q: exit %d, stderr %q", check.args, code, &errOut)
		}
		for _, word := range check.words {
			if !strings.Contains(out.String(), word) {
				t.Errorf("%q did not show %q: %s", check.args, word, &out)
			}
		}
	}
}

func TestTasksExportMarkdownUnicodeLineSeparatorsAndPlainCells(t *testing.T) {
	issues := []core.TaskIssue{
		{ID: "p-1", Title: "Clean ASCII title 123", Status: "open", Priority: 1, Type: "task", Assignee: "alice"},
		{ID: "p-2", Title: "Line\u2028Sep\u2029End", Status: "open", Priority: 7, Type: "bug"},
	}
	code, out, errOut := runTasks(t, []core.Module{newExportSource(core.TaskSnapshot{Issues: issues})}, "tasks", "export", "--format", "markdown")
	if code != core.ExitOK || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	want1 := "| p-1 | open | 1 | task | alice | Clean ASCII title 123 |"
	want2 := "| p-2 | open | 7 | bug |  | Line Sep End |"
	if !strings.Contains(out, want1) || !strings.Contains(out, want2) {
		t.Fatalf("markdown export mismatch:\n%s", out)
	}
}
