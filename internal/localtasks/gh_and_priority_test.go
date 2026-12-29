package localtasks

import (
	"testing"
	"time"
)

func TestParseJSONSupportsGitHubIssueListFormat(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	data := []byte(`[
		{
			"number": 405,
			"title": "App Store release",
			"state": "OPEN",
			"labels": [{"name": "mac"}, {"name": "release"}],
			"assignees": [{"login": "andrew-bierman"}],
			"createdAt": "2026-12-20T00:00:00Z"
		},
		{
			"number": 399,
			"title": "Probe plugin layer",
			"state": "CLOSED",
			"labels": ["probes"]
		}
	]`)

	issues, err := ParseJSON("tasks.json", data, now)
	if err != nil {
		t.Fatalf("ParseJSON: %v", err)
	}
	if len(issues) != 2 {
		t.Fatalf("len(issues) = %d, want 2", len(issues))
	}
	if issues[0].ID != "#405" || issues[0].Status != "open" || issues[0].Assignee != "andrew-bierman" {
		t.Fatalf("issue[0] = %+v", issues[0])
	}
	if len(issues[0].Labels) != 2 || issues[0].Labels[0] != "mac" || issues[0].Labels[1] != "release" {
		t.Fatalf("issue[0].Labels = %v", issues[0].Labels)
	}
	if issues[1].ID != "#399" || issues[1].Status != "closed" || len(issues[1].Labels) != 1 || issues[1].Labels[0] != "probes" {
		t.Fatalf("issue[1] = %+v", issues[1])
	}
}

func TestParseChecklistMarkdownExtractsInlinePriority(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	md := []byte("- [ ] [P0] Fix crash on launch\n- [x] [p1] Add unit tests\n- [ ] Normal item\n")
	issues, _, err := ParseMarkdown("TODO.md", md, now)
	if err != nil {
		t.Fatalf("ParseMarkdown: %v", err)
	}
	if len(issues) != 3 {
		t.Fatalf("len(issues) = %d, want 3", len(issues))
	}
	if issues[0].Priority != 0 || issues[0].Title != "Fix crash on launch" {
		t.Fatalf("issue[0] = %+v", issues[0])
	}
	if issues[1].Priority != 1 || issues[1].Status != "closed" || issues[1].Title != "Add unit tests" {
		t.Fatalf("issue[1] = %+v", issues[1])
	}
	if issues[2].Priority != 2 || issues[2].Title != "Normal item" {
		t.Fatalf("issue[2] = %+v", issues[2])
	}
}
