package localtasks

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestToggleMarkdownTaskPreservesFrontmatterCodeFencesAndFormatting(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "TASKS.md")

	initial := strings.Join([]string{
		"---",
		"title: Team Tasks",
		"owner: andrew",
		"# comment inside frontmatter",
		"- [ ] not a checklist item",
		"---",
		"",
		"# Active Sprint",
		"",
		"```markdown",
		"- [ ] Example checkbox inside code fence",
		"```",
		"",
		"- [ ] Ship GitHub REST client",
		"  * [X] Write atomic Markdown writer",
		"- [ ] Verify sandbox entitlements",
		"",
	}, "\n")

	if err := os.WriteFile(path, []byte(initial), 0o640); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	// Verify parser skips frontmatter and fenced code block.
	items := ParseMarkdownChecklist(path, []byte(initial))
	if len(items) != 3 {
		t.Fatalf("len(items) = %d, want 3; got %+v", len(items), items)
	}
	if items[0].ID != "TASKS-1" || items[0].Done || items[0].Bullet != '-' {
		t.Errorf("item 0 = %+v", items[0])
	}
	if items[1].ID != "TASKS-2" || !items[1].Done || items[1].Indent != "  " || items[1].Bullet != '*' {
		t.Errorf("item 1 = %+v", items[1])
	}

	// Toggle item 1 by ID (open -> done) and item 2 by ordinal (done -> open).
	t1, err := ToggleMarkdownTask(path, "TASKS-1")
	if err != nil {
		t.Fatalf("ToggleMarkdownTask(TASKS-1): %v", err)
	}
	if !t1.Done || t1.Title != "Ship GitHub REST client" {
		t.Errorf("toggled item 1 = %+v", t1)
	}

	t2, err := ToggleMarkdownTask(path, "2")
	if err != nil {
		t.Fatalf("ToggleMarkdownTask(2): %v", err)
	}
	if t2.Done || t2.Indent != "  " || t2.Bullet != '*' {
		t.Errorf("toggled item 2 = %+v", t2)
	}

	gotBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	got := string(gotBytes)
	want := strings.Join([]string{
		"---",
		"title: Team Tasks",
		"owner: andrew",
		"# comment inside frontmatter",
		"- [ ] not a checklist item",
		"---",
		"",
		"# Active Sprint",
		"",
		"```markdown",
		"- [ ] Example checkbox inside code fence",
		"```",
		"",
		"- [x] Ship GitHub REST client",
		"  * [ ] Write atomic Markdown writer",
		"- [ ] Verify sandbox entitlements",
		"",
	}, "\n")
	if got != want {
		t.Fatalf("file mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}

	// Permissions must be preserved and no temp files left behind.
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if fi.Mode().Perm() != 0o640 {
		t.Errorf("mode = %o, want 0640", fi.Mode().Perm())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 1 {
		t.Errorf("expected no leftover temp files, found %d entries", len(entries))
	}
}

func TestUpdateMarkdownTaskTitleDoneAndCRLF(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "TODO.md")

	initial := "# TODO\r\n\r\n- [ ] Old title\r\n- [x] Already done"
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	newTitle := "Refined title\nwith control\x1b[31m stripped"
	done := true
	updated, err := UpdateMarkdownTask(path, "Old title", UpdateTaskOptions{
		Title: &newTitle,
		Done:  &done,
	})
	if err != nil {
		t.Fatalf("UpdateMarkdownTask: %v", err)
	}
	if !updated.Done || strings.Contains(updated.Title, "\n") || strings.Contains(updated.Title, "\x1b") {
		t.Fatalf("updated task = %+v", updated)
	}

	gotBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	got := string(gotBytes)
	if !strings.Contains(got, "\r\n") {
		t.Errorf("expected CRLF preserved, got %q", got)
	}
	if strings.HasSuffix(got, "\r\n") || strings.HasSuffix(got, "\n") {
		t.Errorf("expected lack of trailing newline preserved, got %q", got)
	}
	if !strings.Contains(got, "- [x] Refined title") {
		t.Errorf("expected updated checklist line, got %q", got)
	}

	// Idempotent SetMarkdownTaskDone should succeed without error.
	same, err := SetMarkdownTaskDone(path, "TODO-2", true)
	if err != nil || !same.Done {
		t.Fatalf("SetMarkdownTaskDone idempotent = (%+v, %v)", same, err)
	}

	// Missing task returns ErrMarkdownTaskNotFound.
	if _, err := ToggleMarkdownTask(path, "TODO-99"); !errors.Is(err, ErrMarkdownTaskNotFound) {
		t.Errorf("missing target error = %v, want ErrMarkdownTaskNotFound", err)
	}
}

func TestAddAndDeleteMarkdownTaskSectionsAndNewFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// 1. Creating a brand new TODO.md atomically.
	fresh := filepath.Join(dir, "TODO.md")
	added, err := AddMarkdownTask(fresh, "First task", AddTaskOptions{})
	if err != nil {
		t.Fatalf("AddMarkdownTask(new file): %v", err)
	}
	if added.ID != "TODO-1" || added.Done || added.Title != "First task" {
		t.Errorf("added = %+v", added)
	}
	data, err := os.ReadFile(fresh)
	if err != nil {
		t.Fatalf("read fresh: %v", err)
	}
	if string(data) != "- [ ] First task\n" {
		t.Errorf("fresh content = %q", string(data))
	}

	// 2. Inserting into a specific section and creating a new section.
	tasksPath := filepath.Join(dir, "TASKS.md")
	base := strings.Join([]string{
		"---",
		"project: abacus",
		"---",
		"",
		"## Now",
		"* [ ] Existing item",
		"",
		"## Later",
		"* [ ] Future item",
		"",
	}, "\n")
	if err := os.WriteFile(tasksPath, []byte(base), 0o644); err != nil {
		t.Fatalf("write TASKS.md: %v", err)
	}

	// Inherits '*' bullet from file and inserts at end of "## Now" before "## Later".
	inNow, err := AddMarkdownTask(tasksPath, "Second now item", AddTaskOptions{Section: "Now"})
	if err != nil {
		t.Fatalf("AddMarkdownTask(Now): %v", err)
	}
	if inNow.Bullet != '*' || inNow.ID != "TASKS-2" {
		t.Errorf("inNow = %+v", inNow)
	}

	// Creates missing section when CreateSection=true.
	inDone, err := AddMarkdownTask(tasksPath, "Completed item", AddTaskOptions{
		Section:       "Done",
		CreateSection: true,
		Done:          true,
		Bullet:        '-',
	})
	if err != nil {
		t.Fatalf("AddMarkdownTask(Done): %v", err)
	}
	if !inDone.Done || inDone.Bullet != '-' {
		t.Errorf("inDone = %+v", inDone)
	}

	gotBytes, err := os.ReadFile(tasksPath)
	if err != nil {
		t.Fatalf("read TASKS.md: %v", err)
	}
	got := string(gotBytes)
	want := strings.Join([]string{
		"---",
		"project: abacus",
		"---",
		"",
		"## Now",
		"* [ ] Existing item",
		"* [ ] Second now item",
		"",
		"## Later",
		"* [ ] Future item",
		"",
		"## Done",
		"",
		"- [x] Completed item",
		"",
	}, "\n")
	if got != want {
		t.Fatalf("TASKS.md after section inserts:\ngot:\n%s\nwant:\n%s", got, want)
	}

	// 3. Delete middle item and verify remaining tasks parse cleanly with ParseMarkdown.
	removed, err := DeleteMarkdownTask(tasksPath, "TASKS-2")
	if err != nil {
		t.Fatalf("DeleteMarkdownTask: %v", err)
	}
	if removed.Title != "Second now item" {
		t.Errorf("removed = %+v", removed)
	}
	afterDelete, err := os.ReadFile(tasksPath)
	if err != nil {
		t.Fatalf("read after delete: %v", err)
	}
	remaining := ParseMarkdownChecklist(tasksPath, afterDelete)
	if len(remaining) != 3 {
		t.Fatalf("remaining count = %d, want 3", len(remaining))
	}
}

func TestUpdateTicketFrontmatterPreservesBodyAndComments(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ticketPath := filepath.Join(dir, "tk-42.md")

	initial := strings.Join([]string{
		"---",
		"# ticket header comment",
		"id: tk-42",
		"status: open",
		"priority: 2",
		"labels:",
		"  - vanilla",
		"  - mac",
		"custom_key: keep-me",
		"---",
		"",
		"# Support local Markdown writes",
		"",
		"Body paragraph with `- [ ]` inline text preserved verbatim.",
		"",
	}, "\n")

	if err := os.WriteFile(ticketPath, []byte(initial), 0o644); err != nil {
		t.Fatalf("write ticket: %v", err)
	}

	newStatus := "in-progress"
	newPrio := 1
	newAssignee := "andrew"
	ts := time.Date(2026, 12, 29, 13, 0, 0, 0, time.UTC)

	if err := UpdateTicketFrontmatter(ticketPath, TicketUpdateOptions{
		Status:    &newStatus,
		Priority:  &newPrio,
		Assignee:  &newAssignee,
		UpdatedAt: &ts,
	}); err != nil {
		t.Fatalf("UpdateTicketFrontmatter: %v", err)
	}

	raw, err := os.ReadFile(ticketPath)
	if err != nil {
		t.Fatalf("read ticket: %v", err)
	}
	text := string(raw)
	for _, needle := range []string{
		"# ticket header comment",
		"status: in_progress",
		"priority: 1",
		"custom_key: keep-me",
		"assignee: andrew",
		"updated_at: 2026-12-29T13:00:00Z",
		"Body paragraph with `- [ ]` inline text preserved verbatim.",
	} {
		if !strings.Contains(text, needle) {
			t.Errorf("expected %q in updated ticket:\n%s", needle, text)
		}
	}

	// Verify ParseMarkdown round-trips the updated ticket cleanly.
	issues, _, err := ParseMarkdown(ticketPath, raw, ts)
	if err != nil || len(issues) != 1 {
		t.Fatalf("ParseMarkdown round-trip = (%+v, %v)", issues, err)
	}
	if issues[0].ID != "tk-42" || issues[0].Status != "in_progress" || issues[0].Priority != 1 || issues[0].Assignee != "andrew" || len(issues[0].Labels) != 2 {
		t.Errorf("round-tripped issue = %+v", issues[0])
	}
}
