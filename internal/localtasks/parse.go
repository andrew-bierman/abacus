package localtasks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andrew-bierman/abacus/internal/core"
)

const (
	defaultPriority   = 2
	maxJSONLLineBytes = 4 << 20
)

var flexibleTimeLayouts = [...]string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02",
}

type rawJSONIssue struct {
	ID          string          `json:"id"`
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
	Labels      []string        `json:"labels"`
	Tags        []string        `json:"tags"`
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
		// Detect newline-delimited JSONL before attempting a full-file envelope decode.
		parsed := false
		triedJSONL := false
		if looksLikeJSONL(trimmed) {
			triedJSONL = true
			if lines, ok := parseJSONLines(trimmed); ok {
				raws = lines
				parsed = true
			}
		}
		if !parsed {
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
				parsed = true
			} else if !triedJSONL {
				if lines, ok := parseJSONLines(trimmed); ok {
					raws = lines
					parsed = true
				}
			}
		}
		if !parsed {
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
		if id == "" {
			id = stem + "-" + strconv.Itoa(i+1)
		}
		title := core.Sanitize(strings.TrimSpace(firstNonEmpty(r.Title, r.Name)))
		if title == "" {
			title = id
		}
		status := normalizeStatus(firstNonEmpty(r.Status, r.State))
		prio := parseJSONPriority(r.Priority)
		labels := sanitizeSlice(mergeUnique(r.Labels, r.Tags))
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
			Assignee:    core.Sanitize(strings.TrimSpace(r.Assignee)),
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

func looksLikeJSONL(trimmed []byte) bool {
	nl := bytes.IndexByte(trimmed, '\n')
	if nl <= 0 {
		return false
	}
	first := bytes.TrimSpace(trimmed[:nl])
	return len(first) >= 2 && first[len(first)-1] == '}'
}

func parseJSONLines(data []byte) ([]rawJSONIssue, bool) {
	var out []rawJSONIssue
	rest := data
	for len(rest) > 0 {
		var rawLine []byte
		if nl := bytes.IndexByte(rest, '\n'); nl >= 0 {
			rawLine = rest[:nl]
			rest = rest[nl+1:]
		} else {
			rawLine = rest
			rest = nil
		}
		if len(rawLine) > maxJSONLLineBytes {
			return nil, false
		}
		line := bytes.TrimSpace(rawLine)
		if len(line) == 0 {
			continue
		}
		var r rawJSONIssue
		if err := json.Unmarshal(line, &r); err != nil {
			return nil, false
		}
		out = append(out, r)
	}
	return out, len(out) > 1
}

// ParseMarkdown parses a tk-style Markdown ticket (YAML frontmatter + optional # Title + body)
// or falls back to Markdown checklist items (- [ ] / - [x]) when no frontmatter is present.
func ParseMarkdown(path string, data []byte, fallbackTime time.Time) ([]core.TaskIssue, []string, error) {
	text := string(data)
	if strings.IndexByte(text, '\r') >= 0 {
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	}
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	text = strings.TrimPrefix(text, "\ufeff")

	fm, body, ok := splitFrontmatter(text)
	// TASKS.md and TODO.md are checklists even with frontmatter, which would
	// otherwise turn the whole file into one ticket.
	if ok && (strings.EqualFold(stem, "tasks") || strings.EqualFold(stem, "todo")) {
		if issues := parseChecklistMarkdown(stem, body, fallbackTime); len(issues) > 0 {
			return issues, nil, nil
		}
	}
	if ok {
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
		title, descBody = extractBodyHeading(descBody)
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

func extractBodyHeading(descBody string) (title, rest string) {
	pos := 0
	for pos <= len(descBody) {
		rel := strings.IndexByte(descBody[pos:], '\n')
		lineEnd := len(descBody)
		if rel >= 0 {
			lineEnd = pos + rel
		}
		line := descBody[pos:lineEnd]
		if strings.HasPrefix(line, "# ") {
			title = core.Sanitize(strings.TrimSpace(line[2:]))
			switch {
			case pos == 0 && rel < 0:
				return title, ""
			case pos == 0:
				return title, strings.TrimSpace(descBody[lineEnd+1:])
			case rel < 0:
				return title, strings.TrimSpace(descBody[:pos-1])
			default:
				return title, strings.TrimSpace(descBody[:pos] + descBody[lineEnd+1:])
			}
		}
		if rel < 0 {
			break
		}
		pos = lineEnd + 1
	}
	return "", descBody
}

func parseSimpleYAML(fm string) (map[string]string, map[string][]string) {
	fields := make(map[string]string, 8)
	var lists map[string][]string
	var currentListKey string

	rest := fm
	for {
		rawLine, after, hasNL := strings.Cut(rest, "\n")
		trimmed := strings.TrimSpace(rawLine)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			if strings.HasPrefix(trimmed, "- ") && currentListKey != "" {
				item := unquoteYAML(strings.TrimSpace(trimmed[2:]))
				if item != "" {
					if lists == nil {
						lists = make(map[string][]string, 2)
					}
					lists[currentListKey] = append(lists[currentListKey], item)
				}
			} else if colon := strings.IndexByte(rawLine, ':'); colon <= 0 {
				currentListKey = ""
			} else {
				key := toLowerASCII(strings.TrimSpace(rawLine[:colon]))
				val := strings.TrimSpace(rawLine[colon+1:])
				if val == "" {
					currentListKey = key
				} else {
					currentListKey = ""
					if len(val) >= 2 && val[0] == '[' && val[len(val)-1] == ']' {
						if items := splitInlineList(val); len(items) > 0 {
							if lists == nil {
								lists = make(map[string][]string, 2)
							}
							lists[key] = append(lists[key], items...)
						}
					} else {
						fields[key] = unquoteYAML(val)
					}
				}
			}
		}
		if !hasNL {
			break
		}
		rest = after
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
	for {
		part, after, hasComma := strings.Cut(v, ",")
		item := unquoteYAML(strings.TrimSpace(part))
		if item != "" {
			out = append(out, item)
		}
		if !hasComma {
			break
		}
		v = after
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
	cleanStem := core.Sanitize(stem)
	var issues []core.TaskIssue
	rest := text
	for {
		line, after, hasNL := strings.Cut(rest, "\n")
		// The writer uses the same grammar, so its item IDs match these.
		if parsed, ok := parseChecklistLine(line); ok {
			status := "open"
			if parsed.item.Done {
				status = "closed"
			}
			issues = append(issues, core.TaskIssue{
				ID:        cleanStem + "-" + strconv.Itoa(len(issues)+1),
				Title:     parsed.item.Title,
				Status:    status,
				Priority:  defaultPriority,
				Type:      "task",
				CreatedAt: fallbackTime,
				UpdatedAt: fallbackTime,
			})
		}
		if !hasNL {
			break
		}
		rest = after
	}
	return issues
}

func toLowerASCII(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf || (c >= 'A' && c <= 'Z') {
			return strings.ToLower(s)
		}
	}
	return s
}

func normalizeStatus(raw string) string {
	switch toLowerASCII(strings.TrimSpace(raw)) {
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
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return defaultPriority
	}
	if b0 := trimmed[0]; (b0 >= '0' && b0 <= '9') || b0 == '-' {
		if n, ok := parseJSONInt(trimmed); ok {
			return clampPriority(n)
		}
		var n int
		if err := json.Unmarshal(trimmed, &n); err == nil {
			return clampPriority(n)
		}
		return defaultPriority
	}
	if len(trimmed) >= 2 && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		inner := trimmed[1 : len(trimmed)-1]
		if bytes.IndexByte(inner, '\\') < 0 {
			return parsePriorityString(string(inner))
		}
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return parsePriorityString(s)
		}
		return defaultPriority
	}
	return defaultPriority
}

func parseJSONInt(b []byte) (int, bool) {
	if len(b) == 0 {
		return 0, false
	}
	neg := false
	i := 0
	if b[0] == '-' {
		neg = true
		i = 1
		if i == len(b) {
			return 0, false
		}
	}
	if b[i] == '0' && i+1 < len(b) {
		return 0, false
	}
	n := 0
	for ; i < len(b); i++ {
		c := b[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		if n > 1_000_000_000 {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	if neg {
		n = -n
	}
	return n, true
}

func parsePriorityString(s string) int {
	s = toLowerASCII(strings.TrimSpace(s))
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
	switch len(s) {
	case 10:
		if s[4] == '-' && s[7] == '-' {
			if t, err := time.Parse("2006-01-02", s); err == nil {
				return t
			}
		}
	case 19:
		if s[4] == '-' && s[7] == '-' {
			if s[10] == 'T' {
				if t, err := time.Parse("2006-01-02T15:04:05", s); err == nil {
					return t
				}
			} else if s[10] == ' ' {
				if t, err := time.Parse("2006-01-02 15:04:05", s); err == nil {
					return t
				}
			}
		}
	default:
		if len(s) >= 20 && s[4] == '-' && s[7] == '-' && s[10] == 'T' {
			if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
				return t
			}
		}
	}
	for _, layout := range flexibleTimeLayouts {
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
	total := 0
	for _, g := range groups {
		total += len(g)
	}
	if total == 0 {
		return nil
	}
	if total <= 8 {
		var out []string
		for _, g := range groups {
			for _, item := range g {
				item = strings.TrimSpace(item)
				if item == "" || slices.Contains(out, item) {
					continue
				}
				if out == nil {
					out = make([]string, 0, total)
				}
				out = append(out, item)
			}
		}
		return out
	}
	seen := make(map[string]struct{}, total)
	out := make([]string, 0, total)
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
	if len(out) == 0 {
		return nil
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
