package localtasks

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

const defaultPriority = 2

type flexLabel string

func (l *flexLabel) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*l = flexLabel(s)
		return nil
	}
	var obj struct {
		Name  string `json:"name"`
		Title string `json:"title"`
		Login string `json:"login"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	*l = flexLabel(firstNonEmpty(obj.Name, obj.Login, obj.Title))
	return nil
}

func flexLabelsToStrings(in []flexLabel) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, v := range in {
		if s := strings.TrimSpace(string(v)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

type rawJSONIssue struct {
	ID          string          `json:"id"`
	Number      int             `json:"number"`
	Title       string          `json:"title"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Body        string          `json:"body"`
	Design      string          `json:"design"`
	Notes       string          `json:"notes"`
	Acceptance  string          `json:"acceptance_criteria"`
	Status      string          `json:"status"`
	State       string          `json:"state"`
	Priority    json.RawMessage `json:"priority"`
	Type        string          `json:"type"`
	IssueType   string          `json:"issue_type"`
	Assignee    string          `json:"assignee"`
	Assignees   []flexLabel     `json:"assignees"`
	Labels      []flexLabel     `json:"labels"`
	Tags        []flexLabel     `json:"tags"`
	CreatedAt   string          `json:"created_at"`
	Created     string          `json:"created"`
	UpdatedAt   string          `json:"updated_at"`
	Updated     string          `json:"updated"`
	ClosedAt    string          `json:"closed_at"`
	Closed      string          `json:"closed"`
	DeferUntil  string          `json:"defer_until"`
	CloseReason string          `json:"close_reason"`
	Deps        []string        `json:"deps"`
	DependsOn   []string        `json:"depends_on"`
	BlockedBy   []string        `json:"blocked_by"`
}

// ParseJSON parses a JSON array, {"tasks":[...]}, {"issues":[...]}, single object,
// or newline-delimited JSONL into sanitized core.TaskIssue slices.
func ParseJSON(path string, data []byte, fallbackTime time.Time) ([]core.TaskIssue, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, nil
	}

	var raws []rawJSONIssue
	switch trimmed[0] {
	case '[':
		if err := json.Unmarshal(trimmed, &raws); err != nil {
			return nil, fmt.Errorf("parse %s: %w", filepath.Base(path), err)
		}
	case '{':
		// Try envelope object first ({"tasks": ...} or {"issues": ...}), then JSONL, then single object.
		var env struct {
			Tasks  []rawJSONIssue `json:"tasks"`
			Issues []rawJSONIssue `json:"issues"`
		}
		if err := json.Unmarshal(trimmed, &env); err == nil && (env.Tasks != nil || env.Issues != nil) {
			if env.Tasks != nil {
				raws = env.Tasks
			} else {
				raws = env.Issues
			}
		} else if lines, ok := parseJSONLines(trimmed); ok {
			raws = lines
		} else {
			var single rawJSONIssue
			if err := json.Unmarshal(trimmed, &single); err != nil {
				return nil, fmt.Errorf("parse %s: %w", filepath.Base(path), err)
			}
			raws = []rawJSONIssue{single}
		}
	default:
		return nil, fmt.Errorf("parse %s: expected JSON object or array", filepath.Base(path))
	}

	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	issues := make([]core.TaskIssue, 0, len(raws))
	for i, r := range raws {
		id := core.Sanitize(strings.TrimSpace(r.ID))
		if id == "" && r.Number > 0 {
			id = fmt.Sprintf("#%d", r.Number)
		}
		if id == "" {
			id = fmt.Sprintf("%s-%d", stem, i+1)
		}
		title := core.Sanitize(strings.TrimSpace(firstNonEmpty(r.Title, r.Name)))
		if title == "" {
			title = id
		}
		status := normalizeStatus(firstNonEmpty(r.Status, r.State))
		prio := parseJSONPriority(r.Priority)
		labels := sanitizeSlice(mergeUnique(flexLabelsToStrings(r.Labels), flexLabelsToStrings(r.Tags)))
		assignee := strings.TrimSpace(r.Assignee)
		if assignee == "" {
			if list := flexLabelsToStrings(r.Assignees); len(list) > 0 {
				assignee = list[0]
			}
		}
		deps := toBlockingDeps(mergeUnique(r.Deps, r.DependsOn, r.BlockedBy))
		created := parseTimeFlexible(firstNonEmpty(r.CreatedAt, r.Created), fallbackTime)
		updated := parseTimeFlexible(firstNonEmpty(r.UpdatedAt, r.Updated), created)
		closed := parseTimeFlexible(firstNonEmpty(r.ClosedAt, r.Closed), time.Time{})
		deferred := parseTimeFlexible(r.DeferUntil, time.Time{})

		issues = append(issues, core.TaskIssue{
			ID:          id,
			Title:       title,
			Description: core.SanitizeText(strings.TrimSpace(firstNonEmpty(r.Description, r.Body))),
			Design:      core.SanitizeText(strings.TrimSpace(r.Design)),
			Notes:       core.SanitizeText(strings.TrimSpace(r.Notes)),
			Acceptance:  core.SanitizeText(strings.TrimSpace(r.Acceptance)),
			Status:      status,
			Priority:    prio,
			Type:        core.Sanitize(strings.TrimSpace(firstNonEmpty(r.Type, r.IssueType))),
			Assignee:    core.Sanitize(assignee),
			Labels:      labels,
			CreatedAt:   created,
			UpdatedAt:   updated,
			ClosedAt:    closed,
			DeferUntil:  deferred,
			CloseReason: core.SanitizeText(strings.TrimSpace(r.CloseReason)),
			Deps:        deps,
		})
	}
	return issues, nil
}

func parseJSONLines(data []byte) ([]rawJSONIssue, bool) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var out []rawJSONIssue
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var r rawJSONIssue
		if err := json.Unmarshal(line, &r); err != nil {
			return nil, false
		}
		out = append(out, r)
	}
	return out, sc.Err() == nil && len(out) > 1
}

// ParseMarkdown parses a tk-style Markdown ticket (YAML frontmatter + optional # Title + body)
// or falls back to Markdown checklist items (- [ ] / - [x]) when no frontmatter is present.
func ParseMarkdown(path string, data []byte, fallbackTime time.Time) ([]core.TaskIssue, []string, error) {
	text := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))

	if fm, body, ok := splitFrontmatter(text); ok {
		issue, warnings := parseFrontmatterTicket(stem, fm, body, fallbackTime)
		return []core.TaskIssue{issue}, warnings, nil
	}

	issues := parseChecklistMarkdown(stem, text, fallbackTime)
	if len(issues) == 0 {
		return nil, nil, errors.New("no frontmatter or checklist tasks found")
	}
	return issues, nil, nil
}

func splitFrontmatter(text string) (frontmatter string, body string, ok bool) {
	if !strings.HasPrefix(text, "---\n") {
		return "", "", false
	}
	rest := text[4:]
	idx := strings.Index(rest, "\n---\n")
	if idx >= 0 {
		return rest[:idx], rest[idx+5:], true
	}
	if strings.HasSuffix(rest, "\n---") {
		return rest[:len(rest)-4], "", true
	}
	return "", "", false
}

func parseFrontmatterTicket(stem, fm, body string, fallbackTime time.Time) (core.TaskIssue, []string) {
	fields, lists := parseSimpleYAML(fm)
	var warnings []string

	id := core.Sanitize(strings.TrimSpace(fields["id"]))
	if id == "" {
		id = core.Sanitize(stem)
	}

	title := core.Sanitize(strings.TrimSpace(fields["title"]))
	descBody := strings.TrimSpace(body)
	if title == "" {
		var remaining []string
		foundHeading := false
		for _, line := range strings.Split(descBody, "\n") {
			if !foundHeading && strings.HasPrefix(line, "# ") {
				title = core.Sanitize(strings.TrimSpace(strings.TrimPrefix(line, "# ")))
				foundHeading = true
				continue
			}
			remaining = append(remaining, line)
		}
		descBody = strings.TrimSpace(strings.Join(remaining, "\n"))
	}
	if title == "" {
		title = id
	}

	prio := defaultPriority
	if rawPrio, ok := fields["priority"]; ok && rawPrio != "" {
		prio = parsePriorityString(rawPrio)
	}

	labels := sanitizeSlice(mergeUnique(lists["labels"], lists["tags"], splitInlineList(fields["labels"]), splitInlineList(fields["tags"])))
	depsRaw := mergeUnique(lists["deps"], lists["depends_on"], lists["blocked_by"], splitInlineList(fields["deps"]), splitInlineList(fields["depends_on"]), splitInlineList(fields["blocked_by"]))

	created := parseTimeFlexible(firstNonEmpty(fields["created_at"], fields["created"]), fallbackTime)
	updated := parseTimeFlexible(firstNonEmpty(fields["updated_at"], fields["updated"]), created)
	closed := parseTimeFlexible(firstNonEmpty(fields["closed_at"], fields["closed"]), time.Time{})
	deferred := parseTimeFlexible(fields["defer_until"], time.Time{})

	return core.TaskIssue{
		ID:          id,
		Title:       title,
		Description: core.SanitizeText(descBody),
		Notes:       core.SanitizeText(strings.TrimSpace(fields["notes"])),
		Status:      normalizeStatus(firstNonEmpty(fields["status"], fields["state"])),
		Priority:    prio,
		Type:        core.Sanitize(strings.TrimSpace(firstNonEmpty(fields["type"], fields["issue_type"]))),
		Assignee:    core.Sanitize(strings.TrimSpace(fields["assignee"])),
		Labels:      labels,
		CreatedAt:   created,
		UpdatedAt:   updated,
		ClosedAt:    closed,
		DeferUntil:  deferred,
		CloseReason: core.SanitizeText(strings.TrimSpace(fields["close_reason"])),
		Deps:        toBlockingDeps(depsRaw),
	}, warnings
}

func parseSimpleYAML(fm string) (map[string]string, map[string][]string) {
	fields := make(map[string]string)
	lists := make(map[string][]string)
	var currentListKey string

	for _, rawLine := range strings.Split(fm, "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "- ") && currentListKey != "" {
			item := unquoteYAML(strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
			if item != "" {
				lists[currentListKey] = append(lists[currentListKey], item)
			}
			continue
		}
		colon := strings.IndexByte(rawLine, ':')
		if colon <= 0 {
			currentListKey = ""
			continue
		}
		key := strings.ToLower(strings.TrimSpace(rawLine[:colon]))
		val := strings.TrimSpace(rawLine[colon+1:])
		if val == "" {
			currentListKey = key
			continue
		}
		currentListKey = ""
		if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
			lists[key] = append(lists[key], splitInlineList(val)...)
			continue
		}
		fields[key] = unquoteYAML(val)
	}
	return fields, lists
}

func splitInlineList(v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	v = strings.TrimPrefix(v, "[")
	v = strings.TrimSuffix(v, "]")
	var out []string
	for _, part := range strings.Split(v, ",") {
		item := unquoteYAML(strings.TrimSpace(part))
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func unquoteYAML(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func parseChecklistMarkdown(stem, text string, fallbackTime time.Time) []core.TaskIssue {
	var issues []core.TaskIssue
	idx := 0
	for _, rawLine := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(rawLine)
		var status, title string
		switch {
		case strings.HasPrefix(trimmed, "- [ ] "):
			status = "open"
			title = strings.TrimSpace(strings.TrimPrefix(trimmed, "- [ ] "))
		case strings.HasPrefix(trimmed, "- [x] "), strings.HasPrefix(trimmed, "- [X] "):
			status = "closed"
			title = strings.TrimSpace(trimmed[6:])
		case strings.HasPrefix(trimmed, "* [ ] "):
			status = "open"
			title = strings.TrimSpace(strings.TrimPrefix(trimmed, "* [ ] "))
		case strings.HasPrefix(trimmed, "* [x] "), strings.HasPrefix(trimmed, "* [X] "):
			status = "closed"
			title = strings.TrimSpace(trimmed[6:])
		default:
			continue
		}
		if title == "" {
			continue
		}
		prio, cleanTitle := extractChecklistPriority(title)
		if cleanTitle == "" {
			continue
		}
		idx++
		issues = append(issues, core.TaskIssue{
			ID:        fmt.Sprintf("%s-%d", core.Sanitize(stem), idx),
			Title:     core.Sanitize(cleanTitle),
			Status:    status,
			Priority:  prio,
			Type:      "task",
			CreatedAt: fallbackTime,
			UpdatedAt: fallbackTime,
		})
	}
	return issues
}

func extractChecklistPriority(title string) (int, string) {
	trimmed := strings.TrimSpace(title)
	if len(trimmed) >= 4 && trimmed[0] == '[' && (trimmed[1] == 'P' || trimmed[1] == 'p') && trimmed[2] >= '0' && trimmed[2] <= '4' && trimmed[3] == ']' {
		return int(trimmed[2] - '0'), strings.TrimSpace(trimmed[4:])
	}
	return defaultPriority, trimmed
}

func normalizeStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "in_progress", "in-progress", "doing", "active", "started":
		return "in_progress"
	case "blocked", "waiting":
		return "blocked"
	case "deferred", "snoozed":
		return "deferred"
	case "closed", "done", "completed", "resolved", "wontfix":
		return "closed"
	default:
		return "open"
	}
}

func parseJSONPriority(raw json.RawMessage) int {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return defaultPriority
	}
	var n int
	if err := json.Unmarshal(raw, &n); err == nil {
		return clampPriority(n)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return parsePriorityString(s)
	}
	return defaultPriority
}

func parsePriorityString(s string) int {
	s = strings.ToLower(strings.TrimSpace(s))
	if n, err := strconv.Atoi(s); err == nil {
		return clampPriority(n)
	}
	switch s {
	case "p0", "urgent", "critical":
		return 0
	case "p1", "high":
		return 1
	case "p2", "medium", "normal":
		return 2
	case "p3", "low":
		return 3
	case "p4", "backlog", "none":
		return 4
	default:
		return defaultPriority
	}
}

func clampPriority(n int) int {
	if n < 0 {
		return 0
	}
	if n > 4 {
		return 4
	}
	return n
}

func parseTimeFlexible(s string, fallback time.Time) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return fallback
}

func toBlockingDeps(ids []string) []core.TaskDep {
	if len(ids) == 0 {
		return nil
	}
	deps := make([]core.TaskDep, 0, len(ids))
	for _, id := range ids {
		clean := core.Sanitize(strings.TrimSpace(id))
		if clean != "" {
			deps = append(deps, core.TaskDep{DependsOn: clean, Type: "blocks"})
		}
	}
	return deps
}

func sanitizeSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		clean := core.Sanitize(strings.TrimSpace(s))
		if clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func mergeUnique(groups ...[]string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, g := range groups {
		for _, item := range g {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			if _, ok := seen[item]; ok {
				continue
			}
			seen[item] = struct{}{}
			out = append(out, item)
		}
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
