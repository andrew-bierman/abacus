package github

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

var (
	// Matches lightweight blocking references in issue bodies, e.g.
	// "Blocked by #42", "Depends on owner/repo#7", "requires #12".
	depRefRE = regexp.MustCompile(`(?im)\b(?:blocked\s+by|depends\s+on|requires)\s+(?:([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+))?#([1-9][0-9]*)\b`)
)

func mapRestIssue(in restIssue, qualifyRepo string) core.TaskIssue {
	id := "#" + strconv.Itoa(in.Number)
	if qualifyRepo != "" {
		id = qualifyRepo + id
	}

	labels := normalizeLabels(in.Labels)
	assignee := ""
	if in.Assignee != nil && in.Assignee.Login != "" {
		assignee = core.Sanitize(in.Assignee.Login)
	} else if len(in.Assignees) > 0 && in.Assignees[0].Login != "" {
		assignee = core.Sanitize(in.Assignees[0].Login)
	}

	issueType := ""
	if in.Type != nil && in.Type.Name != "" {
		issueType = normalizeType(in.Type.Name)
	}
	if issueType == "" {
		issueType = mapTypeFromLabels(labels)
	}

	status := mapStatusFromRest(in.State, labels)
	closeReason := ""
	if status == "closed" && in.StateReason != "" {
		closeReason = core.Sanitize(in.StateReason)
	}

	deps := parseDepsFromBody(in.Body, qualifyRepo)
	return core.TaskIssue{
		ID:           id,
		Title:        core.Sanitize(in.Title),
		Description:  core.SanitizeText(in.Body),
		Status:       status,
		Priority:     mapPriorityFromLabels(labels),
		Type:         issueType,
		Assignee:     assignee,
		Labels:       labels,
		CreatedAt:    parseGitHubTime(in.CreatedAt),
		UpdatedAt:    parseGitHubTime(in.UpdatedAt),
		ClosedAt:     parseGitHubTime(in.ClosedAt),
		CloseReason:  closeReason,
		Deps:         deps,
		CommentCount: in.Comments,
	}
}

func normalizeLabels(raw []restLabel) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, l := range raw {
		name := core.Sanitize(strings.TrimSpace(l.Name))
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func mapStatusFromRest(state string, labels []string) string {
	if strings.EqualFold(strings.TrimSpace(state), "closed") {
		return "closed"
	}
	for _, label := range labels {
		switch normalizeToken(label) {
		case "blocked", "status:blocked", "needs-human", "needs_human", "needshuman", "waiting":
			return "blocked"
		}
	}
	for _, label := range labels {
		switch normalizeToken(label) {
		case "in-progress", "in_progress", "inprogress", "status:in-progress", "status:in_progress", "wip", "in-review", "in_review":
			return "in_progress"
		}
	}
	for _, label := range labels {
		switch normalizeToken(label) {
		case "deferred", "status:deferred", "backlog", "icebox", "someday", "on-hold", "on_hold":
			return "deferred"
		}
	}
	return "open"
}

func mapProjectStatus(fieldValue, issueState string, labels []string) string {
	if strings.EqualFold(strings.TrimSpace(issueState), "closed") {
		return "closed"
	}
	switch normalizeToken(fieldValue) {
	case "done", "closed", "completed", "shipped", "merged":
		return "closed"
	case "blocked", "needs-human", "needs_human", "needshuman", "stuck", "waiting":
		return "blocked"
	case "in-progress", "in_progress", "inprogress", "in-review", "in_review", "active", "doing", "wip":
		return "in_progress"
	case "deferred", "backlog", "icebox", "someday", "later", "on-hold", "on_hold":
		return "deferred"
	case "todo", "to-do", "to_do", "ready", "open", "triage":
		return "open"
	default:
		return mapStatusFromRest(issueState, labels)
	}
}

func mapPriorityFromLabels(labels []string) int {
	best := 2
	found := false
	for _, label := range labels {
		if p, ok := mapPriorityToken(label); ok && (!found || p < best) {
			best = p
			found = true
		}
	}
	return best
}

func mapPriorityFromProjectField(fieldValue string, labels []string) int {
	if p, ok := mapPriorityToken(fieldValue); ok {
		return p
	}
	return mapPriorityFromLabels(labels)
}

func mapPriorityToken(raw string) (int, bool) {
	switch normalizeToken(raw) {
	case "p0", "priority:0", "priority:p0", "priority/p0", "priority:critical", "critical", "urgent", "sev0":
		return 0, true
	case "p1", "priority:1", "priority:p1", "priority/p1", "priority:high", "high", "sev1":
		return 1, true
	case "p2", "priority:2", "priority:p2", "priority/p2", "priority:medium", "medium", "normal", "sev2":
		return 2, true
	case "p3", "priority:3", "priority:p3", "priority/p3", "priority:low", "low", "sev3":
		return 3, true
	case "p4", "priority:4", "priority:p4", "priority/p4", "trivial", "minor":
		return 4, true
	default:
		return 0, false
	}
}

func mapTypeFromLabels(labels []string) string {
	for _, label := range labels {
		if t := normalizeType(label); t != "" {
			return t
		}
	}
	return "task"
}

func normalizeType(raw string) string {
	switch normalizeToken(raw) {
	case "bug", "defect", "regression", "type:bug":
		return "bug"
	case "feature", "enhancement", "type:feature":
		return "feature"
	case "epic", "initiative", "type:epic":
		return "epic"
	case "chore", "maintenance", "tech-debt", "docs", "documentation", "ci", "type:chore":
		return "chore"
	case "task", "type:task":
		return "task"
	default:
		return ""
	}
}

func normalizeToken(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "-")
	return s
}

func parseGitHubTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}
	}
	return t
}

func parseDepsFromBody(body, defaultRepo string) []core.TaskDep {
	matches := depRefRE.FindAllStringSubmatch(body, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	deps := make([]core.TaskDep, 0, len(matches))
	for _, m := range matches {
		repoPrefix := strings.TrimSpace(m[1])
		num := m[2]
		ref := "#" + num
		if repoPrefix != "" {
			ref = repoPrefix + ref
		} else if defaultRepo != "" {
			ref = defaultRepo + ref
		}
		if _, dup := seen[ref]; dup {
			continue
		}
		seen[ref] = struct{}{}
		deps = append(deps, core.TaskDep{DependsOn: ref, Type: "blocks"})
	}
	return deps
}

func taskFromIssue(it core.TaskIssue) core.Task {
	t := core.Task{
		ID:       it.ID,
		Title:    it.Title,
		Status:   it.Status,
		Priority: it.Priority,
		Type:     it.Type,
		Assignee: it.Assignee,
		Labels:   slices.Clone(it.Labels),
	}
	if !it.UpdatedAt.IsZero() {
		t.UpdatedAt = it.UpdatedAt.UTC().Format(time.RFC3339)
	}
	for _, dep := range it.Deps {
		if dep.Type == "blocks" {
			t.DependsOn = append(t.DependsOn, dep.DependsOn)
		}
	}
	return t
}

func summarizeSnapshot(snap core.TaskSnapshot) core.TasksReport {
	statusByID := make(map[string]string, len(snap.Issues))
	for _, it := range snap.Issues {
		statusByID[it.ID] = it.Status
	}

	var counts core.TaskCounts
	counts.Total = len(snap.Issues)
	for _, it := range snap.Issues {
		switch it.Status {
		case "in_progress":
			counts.InProgress++
		case "blocked":
			counts.Blocked++
		case "deferred":
			counts.Deferred++
		case "closed":
			counts.Closed++
		default:
			counts.Open++
			if !hasOpenBlocker(it, statusByID) {
				counts.Ready++
			}
		}
	}

	sorted := slices.Clone(snap.Issues)
	sort.Slice(sorted, func(i, j int) bool {
		if !sorted[i].UpdatedAt.Equal(sorted[j].UpdatedAt) {
			return sorted[i].UpdatedAt.After(sorted[j].UpdatedAt)
		}
		return sorted[i].ID < sorted[j].ID
	})
	limit := min(len(sorted), recentTasksSummaryCap)
	recent := make([]core.Task, 0, limit)
	for _, it := range sorted[:limit] {
		t := taskFromIssue(it)
		// core.Task contract: Labels and DependsOn are filled by single-task ReadTask only.
		t.Labels = nil
		t.DependsOn = nil
		recent = append(recent, t)
	}

	hdr := core.Header{
		Domain: core.DomainTasks,
		Title:  core.DomainTasks.Title(),
		Source: core.SourceLive,
	}
	if len(snap.Warnings) > 0 {
		hdr.Reason = strings.Join(snap.Warnings, "; ")
	}
	return core.TasksReport{
		Header: hdr,
		Counts: counts,
		Recent: recent,
	}
}

func hasOpenBlocker(it core.TaskIssue, statusByID map[string]string) bool {
	for _, dep := range it.Deps {
		if dep.Type != "blocks" {
			continue
		}
		st, known := statusByID[dep.DependsOn]
		if known && st != "closed" {
			return true
		}
	}
	return false
}
