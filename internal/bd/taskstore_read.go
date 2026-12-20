package bd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/andrew-bierman/taskstore"
)

// ReaderEnv opts a tracker READ into taskstore: "br" (beads_rust), "bd" is not an alias (unset keeps
// `bd --readonly export`), "tk" or "bd-dolt". Spike: reads only; writes, Guide and Fingerprint stay on bd.
const ReaderEnv = "ABACUS_TRACKER_READER"

// readerAdapter maps the opt-in value to a taskstore adapter; "" means the default bd path.
func readerAdapter(v string) taskstore.AdapterKind {
	switch v {
	case "br":
		return taskstore.AdapterBRSQLite
	case "bd-dolt", "tk":
		return taskstore.AdapterKind(v)
	}
	return ""
}

// storeExport lists every task through taskstore and re-encodes it as the JSONL that taskview.Parse reads,
// so everything downstream of the export is unchanged.
// shortcut: comments, design/notes and acceptance criteria are not in taskstore.Task (comments cost one
// call per task); upgrade when taskstore lists them in bulk.
func storeExport(ctx context.Context, kind taskstore.AdapterKind, dir string, timeout time.Duration) ([]byte, error) {
	st, err := taskstore.Open(taskstore.Config{Adapter: kind, Path: dir, Timeout: timeout})
	if err != nil {
		return nil, fmt.Errorf("taskstore open: %w", err)
	}
	tasks, err := st.List(ctx, taskstore.ListQuery{IncludeClosed: true})
	if err != nil {
		return nil, fmt.Errorf("taskstore list: %w", err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, t := range tasks {
		type dep struct {
			DependsOn string `json:"depends_on_id"`
			Type      string `json:"type"`
		}
		r := struct {
			ID          string   `json:"id"`
			Title       string   `json:"title"`
			Description string   `json:"description,omitempty"`
			Status      string   `json:"status"`
			Priority    int      `json:"priority"`
			IssueType   string   `json:"issue_type,omitempty"`
			Assignee    string   `json:"assignee,omitempty"`
			CreatedAt   string   `json:"created_at,omitempty"`
			UpdatedAt   string   `json:"updated_at,omitempty"`
			ClosedAt    string   `json:"closed_at,omitempty"`
			CloseReason string   `json:"close_reason,omitempty"`
			DeferUntil  string   `json:"defer_until,omitempty"`
			Labels      []string `json:"labels,omitempty"`
			Deps        []dep    `json:"dependencies,omitempty"`
		}{t.ID, t.Title, t.Description, string(t.Status), t.Priority, t.Type, t.Assignee,
			ts(t.CreatedAt), ts(t.UpdatedAt), ts(t.ClosedAt), t.CloseReason, ts(t.DeferUntil), t.Labels, nil}
		for _, d := range t.BlockedBy {
			ty := d.Type
			if ty == "" {
				ty = "blocks"
			}
			r.Deps = append(r.Deps, dep{d.ID, ty})
		}
		if err := enc.Encode(r); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

func ts(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func readerFromEnv() taskstore.AdapterKind { return readerAdapter(os.Getenv(ReaderEnv)) }
