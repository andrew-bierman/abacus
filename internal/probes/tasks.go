package probes

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// SchemaTasksV1 identifies the v1 tasks host probe payload.
const SchemaTasksV1 = "abacus.tasks.v1"

// TasksPayload is the Go representation of docs/schema/v1/probe-tasks.schema.json.
type TasksPayload struct {
	Schema      string         `json:"schema"`
	Probe       string         `json:"probe,omitempty"`
	Source      string         `json:"source,omitempty"`
	Host        string         `json:"host,omitempty"`
	Tracker     string         `json:"tracker,omitempty"`
	Root        string         `json:"root,omitempty"`
	CollectedAt string         `json:"collected_at"`
	TTLSeconds  *int           `json:"ttl_seconds,omitempty"`
	Stale       bool           `json:"stale,omitempty"`
	Error       string         `json:"error,omitempty"`
	Entries     []TaskEntry    `json:"entries"`
	Meta        map[string]any `json:"meta,omitempty"`
}

// TaskEntry is one task item inside TasksPayload.
type TaskEntry struct {
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	Status      string         `json:"status,omitempty"`
	Priority    *int           `json:"priority,omitempty"`
	Type        string         `json:"type,omitempty"`
	Assignee    string         `json:"assignee,omitempty"`
	Description string         `json:"description,omitempty"`
	Notes       string         `json:"notes,omitempty"`
	Labels      []string       `json:"labels,omitempty"`
	DependsOn   []string       `json:"depends_on,omitempty"`
	CreatedAt   string         `json:"created_at,omitempty"`
	UpdatedAt   string         `json:"updated_at,omitempty"`
	ClosedAt    string         `json:"closed_at,omitempty"`
	Meta        map[string]any `json:"meta,omitempty"`
}

// DecodeTasks parses and validates an abacus.tasks.v1 JSON payload.
func DecodeTasks(data []byte) (TasksPayload, error) {
	if err := checkPayloadSize(data); err != nil {
		return TasksPayload{}, err
	}
	return decodeTasksUnchecked(data)
}

func decodeTasksUnchecked(data []byte) (TasksPayload, error) {
	var p TasksPayload
	if err := json.Unmarshal(data, &p); err != nil {
		return TasksPayload{}, fmt.Errorf("decode tasks probe: %w", err)
	}
	if err := p.Validate(); err != nil {
		return TasksPayload{}, err
	}
	return p, nil
}

// Validate checks required fields, timestamps, and priority bounds of TasksPayload.
func (p TasksPayload) Validate() error {
	if p.Schema != SchemaTasksV1 {
		return fmt.Errorf("tasks probe schema must be %q, got %q", SchemaTasksV1, p.Schema)
	}
	if !isValidRFC3339(p.CollectedAt) {
		if err := validateRFC3339("collected_at", p.CollectedAt, true); err != nil {
			return err
		}
	}
	if p.TTLSeconds != nil && *p.TTLSeconds < 0 {
		return fmt.Errorf("ttl_seconds must be >= 0, got %d", *p.TTLSeconds)
	}
	if p.Entries == nil {
		return errors.New("tasks probe missing required entries array")
	}
	for i := range p.Entries {
		e := &p.Entries[i]
		if isBlank(e.ID) {
			return fmt.Errorf("entries[%d]: missing required id", i)
		}
		if isBlank(e.Title) {
			return fmt.Errorf("entries[%d]: missing required title", i)
		}
		if e.Priority != nil && (*e.Priority < 0 || *e.Priority > 4) {
			return fmt.Errorf("entries[%d].priority must be 0..4, got %d", i, *e.Priority)
		}
		if e.CreatedAt != "" && !isValidRFC3339(e.CreatedAt) {
			if err := validateRFC3339(fmt.Sprintf("entries[%d].created_at", i), e.CreatedAt, false); err != nil {
				return err
			}
		}
		if e.UpdatedAt != "" && !isValidRFC3339(e.UpdatedAt) {
			if err := validateRFC3339(fmt.Sprintf("entries[%d].updated_at", i), e.UpdatedAt, false); err != nil {
				return err
			}
		}
		if e.ClosedAt != "" && !isValidRFC3339(e.ClosedAt) {
			if err := validateRFC3339(fmt.Sprintf("entries[%d].closed_at", i), e.ClosedAt, false); err != nil {
				return err
			}
		}
	}
	return nil
}

// TasksToSnapshot converts an abacus.tasks.v1 payload into a sanitized core.TaskSnapshot.
func TasksToSnapshot(p TasksPayload, fallbackHost string, now time.Time) core.TaskSnapshot {
	tracker := strings.TrimSpace(core.Sanitize(p.Tracker))
	if tracker == "" {
		tracker = strings.TrimSpace(core.Sanitize(p.Probe))
	}
	if tracker == "" {
		tracker = strings.TrimSpace(core.Sanitize(p.Host))
	}
	if tracker == "" {
		tracker = strings.TrimSpace(core.Sanitize(fallbackHost))
	}

	readAt := now
	if t, ok := parseOptionalRFC3339OK(p.CollectedAt); ok {
		readAt = t
	}

	issues := make([]core.TaskIssue, 0, len(p.Entries))
	for i := range p.Entries {
		e := &p.Entries[i]
		prio := 2
		if e.Priority != nil {
			prio = *e.Priority
		}
		status := strings.ToLower(strings.TrimSpace(core.Sanitize(e.Status)))
		if status == "" {
			status = "open"
		}
		var labels []string
		for _, l := range e.Labels {
			if clean := strings.TrimSpace(core.Sanitize(l)); clean != "" {
				if labels == nil {
					labels = make([]string, 0, len(e.Labels))
				}
				labels = append(labels, clean)
			}
		}
		var deps []core.TaskDep
		for _, d := range e.DependsOn {
			if clean := strings.TrimSpace(core.Sanitize(d)); clean != "" {
				if deps == nil {
					deps = make([]core.TaskDep, 0, len(e.DependsOn))
				}
				deps = append(deps, core.TaskDep{DependsOn: clean, Type: "blocks"})
			}
		}
		issues = append(issues, core.TaskIssue{
			ID:          strings.TrimSpace(core.Sanitize(e.ID)),
			Title:       strings.TrimSpace(core.Sanitize(e.Title)),
			Description: core.SanitizeText(e.Description),
			Notes:       core.SanitizeText(e.Notes),
			Status:      status,
			Priority:    prio,
			Type:        strings.TrimSpace(core.Sanitize(e.Type)),
			Assignee:    strings.TrimSpace(core.Sanitize(e.Assignee)),
			Labels:      labels,
			Deps:        deps,
			CreatedAt:   parseOptionalRFC3339(e.CreatedAt),
			UpdatedAt:   parseOptionalRFC3339(e.UpdatedAt),
			ClosedAt:    parseOptionalRFC3339(e.ClosedAt),
		})
	}

	return core.TaskSnapshot{
		Issues:  issues,
		ReadAt:  readAt,
		Tracker: tracker,
		Root:    core.Sanitize(p.Root),
	}
}

func parseOptionalRFC3339(raw string) time.Time {
	t, _ := parseOptionalRFC3339OK(raw)
	return t
}

func parseOptionalRFC3339OK(raw string) (time.Time, bool) {
	if raw == "" {
		return time.Time{}, false
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if t, ok := parseRFC3339Fast(raw); ok {
		return t, true
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}
