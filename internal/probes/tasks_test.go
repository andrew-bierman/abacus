package probes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTasksSchema_DecodeAndConvertToSnapshot(t *testing.T) {
	t.Parallel()
	payload := []byte(`{
  "schema": "abacus.tasks.v1",
  "probe": "remote-tk",
  "host": "macmini",
  "tracker": "cirque",
  "collected_at": "2026-12-29T00:15:00Z",
  "ttl_seconds": 60,
  "entries": [
    {
      "id": "tk-1",
      "title": "Fix widget\u001b[31m",
      "status": "in_progress",
      "priority": 1,
      "type": "bug",
      "assignee": "alice",
      "labels": ["mac", "ui"],
      "depends_on": ["tk-0"]
    }
  ]
}`)

	decoded, err := DecodeEnvelope(payload)
	if err != nil {
		t.Fatalf("DecodeEnvelope: %v", err)
	}
	tp, ok := decoded.(TasksPayload)
	if !ok {
		t.Fatalf("expected TasksPayload, got %T", decoded)
	}

	snap := TasksToSnapshot(tp, "fallback", time.Now())
	if snap.Tracker != "cirque" || len(snap.Issues) != 1 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	if snap.Issues[0].Title != "Fix widget[31m" || snap.Issues[0].Priority != 1 {
		t.Fatalf("unexpected issue: %+v", snap.Issues[0])
	}
	if len(snap.Issues[0].Deps) != 1 || snap.Issues[0].Deps[0].DependsOn != "tk-0" {
		t.Fatalf("unexpected deps: %+v", snap.Issues[0].Deps)
	}
}

func TestHostServer_TasksEndpoint(t *testing.T) {
	t.Parallel()
	srv := NewHostServer(HostServerConfig{
		Host: "test-host",
		TasksProducer: func(context.Context) (TasksPayload, error) {
			return TasksPayload{
				Schema:      SchemaTasksV1,
				Host:        "test-host",
				CollectedAt: "2026-12-29T00:15:00Z",
				Entries:     []TaskEntry{{ID: "t-1", Title: "Ship it"}},
			}, nil
		},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/tasks")
	if err != nil {
		t.Fatalf("GET /tasks: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/tasks status = %d, want 200", resp.StatusCode)
	}
}

func TestTasksToSnapshotPreservesZeroCollectedAt(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snap := TasksToSnapshot(TasksPayload{
		Schema:      SchemaTasksV1,
		CollectedAt: "0001-01-01T00:00:00Z",
		Entries:     []TaskEntry{{ID: "t-1", Title: "Zero time"}},
	}, "fallback", now)
	if !snap.ReadAt.IsZero() {
		t.Fatalf("ReadAt = %v, want zero time from collected_at", snap.ReadAt)
	}
}
