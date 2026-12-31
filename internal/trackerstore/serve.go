// Serve implements the task-store protocol v1 (one JSON request on stdin,
// one JSON response on stdout) over taskstore's files adapter. It is the
// bridge a command tracker (or taskstore's command adapter) speaks: no
// new spec, no tracker-specific code. The store lives in <dir>/.tasks,
// one JSON file per task, exactly as taskstore's files adapter writes it.
//
// taskstore v0.4.0 has no multi-op transaction or conditional update:
// each TaskStore call locks .tasks/.lock separately, so a guard read
// followed by a write can race another process. Serve therefore takes
// one lock (see acquireServeLock) around the whole dispatch, making
// guarded operations and attempt writes atomic across processes.
package trackerstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/andrew-bierman/taskstore"
)

// OpenWritable opens the files store in dir for writing, as actor.
func OpenWritable(dir, actor string) (taskstore.TaskStore, error) {
	return taskstore.Open(taskstore.Config{
		Path:     dir,
		Adapter:  taskstore.AdapterFiles,
		Files:    &taskstore.FilesConfig{Dir: filepath.Join(dir, ".tasks")},
		ReadOnly: false,
		Actor:    actor,
		Timeout:  30 * time.Second,
	})
}

// OpenReadOnly opens the files store in dir read-only: it creates
// nothing, so read methods never leave a .tasks directory behind.
func OpenReadOnly(dir, actor string) (taskstore.TaskStore, error) {
	return taskstore.Open(taskstore.Config{
		Path:     dir,
		Adapter:  taskstore.AdapterFiles,
		Files:    &taskstore.FilesConfig{Dir: filepath.Join(dir, ".tasks")},
		ReadOnly: true,
		Actor:    actor,
		Timeout:  30 * time.Second,
	})
}

type serveRequest struct {
	Version int             `json:"version"`
	Method  string          `json:"method"`
	Actor   string          `json:"actor"`
	Params  json.RawMessage `json:"params"`
}

type serveError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type serveResponse struct {
	Version int         `json:"version"`
	Result  any         `json:"result,omitempty"`
	Error   *serveError `json:"error,omitempty"`
}

func okResp(result any) serveResponse { return serveResponse{Version: 1, Result: result} }
func errResp(code, msg string) serveResponse {
	return serveResponse{Version: 1, Error: &serveError{Code: code, Message: msg}}
}

// Serve handles one protocol v1 request from in and writes one response to
// out. Exit status stays zero for application errors (the protocol's
// convention); a non-nil return means the request itself could not be read.
func Serve(ctx context.Context, dir string, in io.Reader, out io.Writer) error {
	var req serveRequest
	if err := json.NewDecoder(in).Decode(&req); err != nil {
		return fmt.Errorf("tracker serve: read request: %w", err)
	}
	if req.Version != 1 {
		_, _ = fmt.Fprintln(out, `{"version":1,"error":{"code":"unsupported","message":"protocol version must be 1"}}`)
		return nil
	}
	unlock, err := acquireServeLock(ctx, dir)
	if err != nil {
		return fmt.Errorf("tracker serve: lock: %w", err)
	}
	defer unlock()
	resp := dispatch(ctx, dir, req)
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	return enc.Encode(resp)
}

func dispatch(ctx context.Context, dir string, req serveRequest) serveResponse {
	params := func(v any) error {
		if len(req.Params) == 0 {
			return nil
		}
		return json.Unmarshal(req.Params, v)
	}
	switch req.Method {
	case "capabilities":
		return okResp(map[string]any{
			"rename_task": true, "move_task": true, "delete_task": true,
			"atomic_claim": true, "cross_host_claim": false,
			"metadata": true, "mutable_labels": true, "revision": true,
		})
	case "dispatchable":
		// Callers nest the query: {"query": {Statuses, IDs, ...}}.
		var wrapped struct {
			Query *struct {
				Statuses      []string          `json:"Statuses"`
				IDs           []string          `json:"IDs"`
				Metadata      map[string]string `json:"Metadata"`
				Labels        []string          `json:"Labels"`
				Unlimited     bool              `json:"Unlimited"`
				IncludeClosed bool              `json:"IncludeClosed"`
			} `json:"query"`
		}
		if err := params(&wrapped); err != nil {
			return errResp("tracker_response", err.Error())
		}
		var q struct {
			Statuses      []string
			IDs           []string
			Metadata      map[string]string
			Labels        []string
			Unlimited     bool
			IncludeClosed bool
		}
		if wrapped.Query != nil {
			q.Statuses, q.IDs, q.Metadata, q.Labels = wrapped.Query.Statuses, wrapped.Query.IDs, wrapped.Query.Metadata, wrapped.Query.Labels
			q.Unlimited, q.IncludeClosed = wrapped.Query.Unlimited, wrapped.Query.IncludeClosed
		}
		tasks, err := listFor(ctx, dir, q.Statuses, q.IDs, q.Labels, q.Metadata, q.IncludeClosed)
		if err != nil {
			return errResp("tracker_response", err.Error())
		}
		// A deferred task is not dispatchable until its wake time passes;
		// ID lookups still see it (non-ready work must be visible).
		if len(q.IDs) == 0 {
			now := time.Now()
			tasks = slices.DeleteFunc(tasks, func(t taskstore.Task) bool {
				return t.DeferUntil != nil && t.DeferUntil.After(now)
			})
		}
		// Blocker status must be judged against every task, not just the
		// filtered result: a blocker filtered out by Statuses would
		// otherwise look closed and mark a blocked task dispatchable.
		all, err := listAllFor(ctx, dir)
		if err != nil {
			return errResp("tracker_response", err.Error())
		}
		out := make([]wireIssue, 0, len(tasks))
		for _, t := range tasks {
			out = append(out, toWire(t, all))
		}
		return okResp(out)
	case "claim":
		var p struct {
			ID string `json:"id"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		t, err := store.Claim(ctx, p.ID)
		if err != nil {
			return claimErr(err)
		}
		return okResp(wireFor(ctx, dir, t))
	case "release", "heartbeat":
		var p struct {
			ID string `json:"id"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		var callErr error
		if req.Method == "release" {
			callErr = store.Release(ctx, p.ID)
		} else {
			callErr = store.Heartbeat(ctx, p.ID)
		}
		if callErr != nil {
			return writeErr(callErr)
		}
		return okResp(map[string]any{})
	case "reclaim":
		var p struct {
			OlderThanMS int64    `json:"older_than_ms"`
			IDs         []string `json:"ids"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		tasks, err := store.List(ctx, taskstore.ListQuery{IncludeClosed: true})
		if err != nil {
			return errResp("tracker_response", err.Error())
		}
		cutoff := time.Now().Add(-time.Duration(p.OlderThanMS) * time.Millisecond)
		for _, t := range tasks {
			// Unknown age (nil UpdatedAt) is not stale: only reclaim a
			// task whose last touch is provably before the cutoff.
			if t.Status != taskstore.StatusInProgress || t.UpdatedAt == nil || !t.UpdatedAt.Before(cutoff) {
				continue
			}
			if len(p.IDs) > 0 && !contains(p.IDs, t.ID) {
				continue
			}
			// Files has no lease timestamp; UpdatedAt is the last touch.
			// Reopen it directly: the actor guard does not apply to reclaim.
			empty := ""
			if _, err := store.Update(ctx, t.ID, taskstore.UpdateInput{Status: ptr(taskstore.StatusOpen), Assignee: &empty}); err != nil {
				return errResp("tracker_response", err.Error())
			}
		}
		return okResp(map[string]any{})
	case "defer":
		var p struct {
			ID     string    `json:"id"`
			Until  time.Time `json:"until"`
			Reason string    `json:"reason"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		if _, err := store.Update(ctx, p.ID, taskstore.UpdateInput{DeferUntil: &p.Until}); err != nil {
			return writeErr(err)
		}
		return okResp(map[string]any{})
	case "events":
		return errResp("journal_disabled", "files adapter keeps no journal")
	case "ensure_issue":
		var p struct {
			Key  string `json:"key"`
			Spec struct {
				Title     string            `json:"Title"`
				Type      string            `json:"Type"`
				Priority  int               `json:"Priority"`
				Labels    []string          `json:"Labels"`
				Metadata  map[string]string `json:"Metadata"`
				Ephemeral bool              `json:"Ephemeral"`
			} `json:"spec"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		if p.Key != "" {
			if tasks, err := store.List(ctx, taskstore.ListQuery{IncludeClosed: true, Metadata: map[string]string{"key": p.Key}}); err == nil && len(tasks) > 0 {
				return okResp(wireFor(ctx, dir, tasks[0]))
			}
		}
		meta := map[string]string{}
		for k, v := range p.Spec.Metadata {
			meta[k] = v
		}
		if p.Key != "" {
			meta["key"] = p.Key
		}
		var prio *int
		if p.Spec.Priority != 0 {
			pri := p.Spec.Priority
			prio = &pri
		}
		t, err := store.Create(ctx, taskstore.CreateInput{Title: p.Spec.Title, Type: p.Spec.Type, Priority: prio, Labels: p.Spec.Labels, Metadata: meta})
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		return okResp(wireFor(ctx, dir, t))
	case "put_attempt":
		var p struct {
			Attempt attemptWire `json:"attempt"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		if err := putAttempt(dir, p.Attempt); err != nil {
			return errResp("tracker_request", err.Error())
		}
		return okResp(map[string]any{})
	case "attempts":
		var p struct {
			SessionID string `json:"session_id"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		attempts, err := readAttempts(dir)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		out := []attemptWire{}
		for _, a := range attempts {
			if a.SessionID == p.SessionID {
				out = append(out, a)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
		return okResp(out)
	case "list_attempts":
		attempts, err := readAttempts(dir)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		if attempts == nil {
			attempts = []attemptWire{}
		}
		sort.Slice(attempts, func(i, j int) bool {
			if attempts[i].SessionID != attempts[j].SessionID {
				return attempts[i].SessionID < attempts[j].SessionID
			}
			return attempts[i].Number < attempts[j].Number
		})
		return okResp(attempts)
	case "create_task":
		var p struct {
			Title  string   `json:"title"`
			Labels []string `json:"labels"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		t, err := store.Create(ctx, taskstore.CreateInput{Title: p.Title, Labels: p.Labels})
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		return okResp(wireFor(ctx, dir, t))
	case "rename_task":
		var p struct {
			ID         string `json:"id"`
			Title      string `json:"title"`
			IfStatus   string `json:"if_status"`
			IfAssignee string `json:"if_assignee"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		if err := guard(ctx, store, p.ID, p.IfStatus, p.IfAssignee); err != nil {
			return errResp("lost_race", err.Error())
		}
		if _, err := store.Update(ctx, p.ID, taskstore.UpdateInput{Title: ptr(p.Title)}); err != nil {
			return writeErr(err)
		}
		return okResp(map[string]any{})
	case "move_task":
		var p struct {
			ID           string   `json:"id"`
			Label        string   `json:"label"`
			RemoveLabels []string `json:"remove_labels"`
			IfStatus     string   `json:"if_status"`
			IfAssignee   string   `json:"if_assignee"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		if err := guard(ctx, store, p.ID, p.IfStatus, p.IfAssignee); err != nil {
			return errResp("lost_race", err.Error())
		}
		if p.Label != "" {
			if err := store.AddLabel(ctx, p.ID, p.Label); err != nil {
				return writeErr(err)
			}
		}
		for _, l := range p.RemoveLabels {
			if err := store.RemoveLabel(ctx, p.ID, l); err != nil {
				return writeErr(err)
			}
		}
		return okResp(map[string]any{})
	case "delete_task":
		var p struct {
			ID         string `json:"id"`
			IfStatus   string `json:"if_status"`
			IfAssignee string `json:"if_assignee"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		if !validTaskID(p.ID) {
			return errResp("tracker_request", fmt.Sprintf("invalid task id %q", p.ID))
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		if err := guard(ctx, store, p.ID, p.IfStatus, p.IfAssignee); err != nil {
			return errResp("lost_race", err.Error())
		}
		tasks, err := store.List(ctx, taskstore.ListQuery{IncludeClosed: true})
		if err != nil {
			return errResp("tracker_response", err.Error())
		}
		for _, t := range tasks {
			for _, b := range t.BlockedBy {
				if b.ID == p.ID {
					return errResp("lost_race", "task has dependents")
				}
			}
		}
		if err := os.Remove(taskFilePath(dir, p.ID)); err != nil {
			return errResp("tracker_request", err.Error())
		}
		return okResp(map[string]any{})
	case "add_workflow_label":
		var p struct {
			ID      string `json:"id"`
			Label   string `json:"label"`
			Receipt string `json:"receipt"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		if err := guard(ctx, store, p.ID, "open", ""); err != nil {
			return errResp("lost_race", err.Error())
		}
		if err := store.AddLabel(ctx, p.ID, p.Label); err != nil {
			return writeErr(err)
		}
		if p.Receipt != "" {
			if err := store.SetMetadata(ctx, p.ID, "receipt:"+p.Receipt, "1"); err != nil {
				return writeErr(err)
			}
		}
		return okResp(map[string]any{})
	case "has_enqueue_receipt":
		var p struct {
			ID      string `json:"id"`
			Receipt string `json:"receipt"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenReadOnly(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		v, err := store.GetMetadata(ctx, p.ID, "receipt:"+p.Receipt)
		if err != nil {
			return writeErr(err)
		}
		return okResp(v == "1")
	case "readiness":
		var p struct {
			Labels    []string `json:"labels"`
			AnyLabels []string `json:"any_labels"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenReadOnly(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		tasks, err := store.List(ctx, taskstore.ListQuery{IncludeClosed: true})
		if err != nil {
			return errResp("tracker_response", err.Error())
		}
		rows := []readinessRow{}
		for _, t := range tasks {
			if t.Status != taskstore.StatusOpen {
				continue
			}
			if len(p.Labels) > 0 && !hasAllLabels(t.Labels, p.Labels) {
				continue
			}
			if len(p.AnyLabels) > 0 && !hasAnyLabel(t.Labels, p.AnyLabels) {
				continue
			}
			blocked := false
			var blockers []wireBlocker
			for _, b := range t.BlockedBy {
				blockers = append(blockers, wireBlocker{ID: b.ID, Title: b.Title})
				blocked = true
			}
			rows = append(rows, readinessRow{ID: t.ID, Title: t.Title, Reason: "", Blocked: blocked, BlockedBy: blockers})
		}
		return okResp(rows)
	case "comment":
		var p struct {
			ID   string `json:"id"`
			Body string `json:"body"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		if err := store.AddComment(ctx, p.ID, p.Body); err != nil {
			return writeErr(err)
		}
		return okResp(map[string]any{})
	case "close":
		var p struct {
			ID         string `json:"id"`
			IfAssignee string `json:"if_assignee"`
			Reason     string `json:"reason"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		if err := store.Close(ctx, p.ID, taskstore.CloseInput{IfAssignee: p.IfAssignee, Reason: p.Reason}); err != nil {
			return writeErr(err)
		}
		return okResp(map[string]any{})
	case "needs_human":
		var p struct {
			ID             string `json:"id"`
			Reason         string `json:"reason"`
			LastGateOutput string `json:"last_gate_output"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		nh := taskstore.StatusNeedsHuman
		if _, err := store.Update(ctx, p.ID, taskstore.UpdateInput{Status: &nh}); err != nil {
			return writeErr(err)
		}
		if err := store.SetMetadata(ctx, p.ID, "needs_human_reason", p.Reason); err != nil {
			return writeErr(err)
		}
		if err := store.SetMetadata(ctx, p.ID, "last_gate_output", p.LastGateOutput); err != nil {
			return writeErr(err)
		}
		return okResp(map[string]any{})
	case "tombstone":
		var p struct {
			ID string `json:"id"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		if err := store.SetMetadata(ctx, p.ID, "tombstone", "1"); err != nil {
			return writeErr(err)
		}
		return okResp(map[string]any{})
	case "is_tombstoned":
		var p struct {
			ID string `json:"id"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenReadOnly(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		v, err := store.GetMetadata(ctx, p.ID, "tombstone")
		if err != nil {
			return writeErr(err)
		}
		return okResp(v == "1")
	case "issue_status":
		var p struct {
			ID string `json:"id"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenReadOnly(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		t, err := store.Get(ctx, p.ID)
		if err != nil {
			return writeErr(err)
		}
		return okResp(string(t.Status))
	case "get_metadata":
		var p struct {
			ID  string `json:"id"`
			Key string `json:"key"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenReadOnly(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		v, err := store.GetMetadata(ctx, p.ID, p.Key)
		if err != nil {
			return writeErr(err)
		}
		return okResp(v)
	case "put_metadata":
		var p struct {
			ID    string `json:"id"`
			Key   string `json:"key"`
			Value string `json:"value"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		store, err := OpenWritable(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		if err := store.SetMetadata(ctx, p.ID, p.Key, p.Value); err != nil {
			return writeErr(err)
		}
		return okResp(map[string]any{})
	case "materialize_formula":
		// Idempotent no-op: the files store has no formula registry.
		return okResp(map[string]any{})
	case "revision":
		store, err := OpenReadOnly(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		if rev, ok := store.(taskstore.Revisioner); ok {
			if tok, err := rev.Revision(ctx); err == nil {
				return okResp(map[string]any{"revision": tok})
			}
		}
		return errResp("unsupported", "no revision")
	case "fetch_issues_by_states":
		var p struct {
			StateNames []string `json:"state_names"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		if len(p.StateNames) == 0 {
			return okResp([]any{})
		}
		store, err := OpenReadOnly(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		tasks, err := store.List(ctx, taskstore.ListQuery{IncludeClosed: true})
		if err != nil {
			return errResp("tracker_response", err.Error())
		}
		out := []symphonyIssue{}
		for _, t := range tasks {
			name, ok := matchingStateName(t.Status, p.StateNames)
			if !ok {
				continue
			}
			row := toSymphony(t, tasks)
			// Echo the requested name: callers reject rows whose state
			// was not requested, and the files store has no native names
			// beyond taskstore statuses.
			row.State = name
			out = append(out, row)
		}
		return okResp(out)
	case "fetch_issues_by_ids":
		var p struct {
			IssueIDs []string `json:"issue_ids"`
		}
		if err := params(&p); err != nil {
			return errResp("tracker_response", err.Error())
		}
		if len(p.IssueIDs) == 0 {
			return okResp([]any{})
		}
		store, err := OpenReadOnly(dir, req.Actor)
		if err != nil {
			return errResp("tracker_request", err.Error())
		}
		all, err := listAllFor(ctx, dir)
		if err != nil {
			return errResp("tracker_response", err.Error())
		}
		out := []symphonyIssue{}
		for _, id := range p.IssueIDs {
			t, err := store.Get(ctx, id)
			if err != nil {
				continue // invisible IDs are omitted
			}
			out = append(out, toSymphony(t, all))
		}
		return okResp(out)
	default:
		return errResp("unsupported", "method "+req.Method+" is not implemented")
	}
}

func ptr[T any](v T) *T { return &v }

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func hasAllLabels(have, want []string) bool {
	for _, w := range want {
		if !contains(have, w) {
			return false
		}
	}
	return true
}

func hasAnyLabel(have, want []string) bool {
	for _, w := range want {
		if contains(have, w) {
			return true
		}
	}
	return false
}

// guard checks the if_status / if_assignee predicates without writing.
func guard(ctx context.Context, store taskstore.TaskStore, id, ifStatus, ifAssignee string) error {
	t, err := store.Get(ctx, id)
	if err != nil {
		return err
	}
	if ifStatus != "" && string(t.Status) != ifStatus {
		return fmt.Errorf("status is %s, want %s", t.Status, ifStatus)
	}
	if ifAssignee != "" && t.Assignee != ifAssignee {
		return fmt.Errorf("assignee is %q, want %q", t.Assignee, ifAssignee)
	}
	return nil
}

func claimErr(err error) serveResponse {
	switch {
	case errors.Is(err, taskstore.ErrNotFound):
		return errResp("not_found", err.Error())
	case errors.Is(err, taskstore.ErrLostRace):
		return errResp("lost_race", err.Error())
	default:
		return errResp("tracker_request", err.Error())
	}
}

func writeErr(err error) serveResponse {
	switch {
	case errors.Is(err, taskstore.ErrNotFound):
		return errResp("not_found", err.Error())
	case errors.Is(err, taskstore.ErrLostRace):
		return errResp("lost_race", err.Error())
	case errors.Is(err, taskstore.ErrNotOwner):
		return errResp("not_owner", err.Error())
	case errors.Is(err, taskstore.ErrUnsupported):
		return errResp("unsupported", err.Error())
	default:
		return errResp("tracker_request", err.Error())
	}
}

// listFor reads tasks matching a dispatchable query. Statuses are
// matched against the normalized status; "ready" selects open tasks.
func listFor(ctx context.Context, dir string, statuses, ids, labels []string, metadata map[string]string, includeClosed bool) ([]taskstore.Task, error) {
	store, err := OpenReadOnly(dir, "")
	if err != nil {
		return nil, err
	}
	q := taskstore.ListQuery{IncludeClosed: includeClosed, Metadata: metadata, Labels: labels, IDs: ids}
	if len(statuses) > 0 {
		for _, s := range statuses {
			if s == "ready" {
				q.Statuses = append(q.Statuses, taskstore.StatusOpen)
				continue
			}
			q.Statuses = append(q.Statuses, taskstore.Status(s))
		}
	}
	return store.List(ctx, q)
}

// listAllFor returns every task, closed included, for blocker lookups.
// It is read-only and creates nothing.
func listAllFor(ctx context.Context, dir string) ([]taskstore.Task, error) {
	store, err := OpenReadOnly(dir, "")
	if err != nil {
		return nil, err
	}
	return store.List(ctx, taskstore.ListQuery{IncludeClosed: true})
}

// wireFor renders t with blocker status judged against the full store.
func wireFor(ctx context.Context, dir string, t taskstore.Task) wireIssue {
	if all, err := listAllFor(ctx, dir); err == nil {
		return toWire(t, all)
	}
	return toWire(t, nil)
}

// validTaskID mirrors taskstore's files adapter ID rules, so a delete
// can never escape .tasks/ via "../" or a separator.
func validTaskID(id string) bool {
	if id == "" || id == "." || id == ".." || strings.HasSuffix(id, ".") || strings.HasSuffix(id, " ") {
		return false
	}
	for _, r := range id {
		if r < ' ' || r == 0x7f {
			return false
		}
	}
	return !strings.ContainsAny(id, "/\\:<>|?*")
}

func taskFilePath(dir, id string) string {
	return filepath.Join(dir, ".tasks", id+".json")
}

// isDispatchable: open and no blocker still non-closed. A non-nil all
// (even empty) is the full store; nil falls back to "no blockers".
func isDispatchable(t taskstore.Task, all []taskstore.Task) bool {
	if all == nil {
		return t.Status == taskstore.StatusOpen && len(t.BlockedBy) == 0
	}
	if t.Status != taskstore.StatusOpen {
		return false
	}
	for _, b := range t.BlockedBy {
		for _, o := range all {
			if o.ID == b.ID && o.Status != taskstore.StatusClosed {
				return false
			}
		}
	}
	return true
}

type wireBlocker struct {
	ID    string `json:"ID"`
	Title string `json:"Title"`
}

type wireIssue struct {
	ID           string            `json:"ID"`
	Title        string            `json:"Title"`
	Status       string            `json:"Status"`
	State        string            `json:"State,omitempty"`
	Assignee     string            `json:"Assignee"`
	Revision     string            `json:"Revision,omitempty"`
	Metadata     map[string]string `json:"Metadata,omitempty"`
	Identifier   string            `json:"Identifier,omitempty"`
	Description  string            `json:"Description,omitempty"`
	Priority     int               `json:"Priority"`
	Labels       []string          `json:"Labels"`
	BlockedBy    []wireBlocker     `json:"BlockedBy"`
	URL          string            `json:"URL,omitempty"`
	Dispatchable bool              `json:"Dispatchable"`
	CreatedAt    *time.Time        `json:"CreatedAt,omitempty"`
	UpdatedAt    *time.Time        `json:"UpdatedAt,omitempty"`
}

func toWire(t taskstore.Task, all []taskstore.Task) wireIssue {
	labels := t.Labels
	if labels == nil {
		labels = []string{}
	}
	blocked := []wireBlocker{}
	for _, b := range t.BlockedBy {
		blocked = append(blocked, wireBlocker{ID: b.ID, Title: b.Title})
	}
	dispatchable := isDispatchable(t, all)
	return wireIssue{
		ID: t.ID, Title: t.Title, Status: string(t.Status), State: string(t.Status),
		Assignee: t.Assignee, Revision: t.Revision, Metadata: t.Metadata,
		Identifier: t.ID, Description: t.Description, Priority: t.Priority,
		Labels: labels, BlockedBy: blocked, Dispatchable: dispatchable,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
}

type readinessRow struct {
	ID        string        `json:"ID"`
	Title     string        `json:"Title"`
	Reason    string        `json:"Reason"`
	Blocked   bool          `json:"blocked"`
	BlockedBy []wireBlocker `json:"blocked_by"`
}

type attemptWire struct {
	SessionID       string    `json:"SessionID"`
	Number          int       `json:"Number"`
	PGID            int       `json:"PGID"`
	ProcessIdentity string    `json:"ProcessIdentity"`
	WakeAt          time.Time `json:"WakeAt"`
}

func attemptsPath(dir string) string {
	return filepath.Join(dir, ".tracker", "attempts.json")
}

func readAttempts(dir string) ([]attemptWire, error) {
	b, err := os.ReadFile(attemptsPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []attemptWire
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func putAttempt(dir string, a attemptWire) error {
	all, err := readAttempts(dir)
	if err != nil {
		return err
	}
	for i := range all {
		if all[i].SessionID == a.SessionID && all[i].Number == a.Number {
			if a.PGID != 0 {
				all[i].PGID = a.PGID
			}
			if a.ProcessIdentity != "" {
				all[i].ProcessIdentity = a.ProcessIdentity
			}
			if !a.WakeAt.IsZero() {
				all[i].WakeAt = a.WakeAt
			}
			return writeAttempts(dir, all)
		}
	}
	all = append(all, a)
	return writeAttempts(dir, all)
}

func writeAttempts(dir string, all []attemptWire) error {
	p := attemptsPath(dir)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	// Atomic rename: readers never see a torn file. Callers hold the
	// serve lock, so the read-modify-write in putAttempt is atomic too.
	tmp, err := os.CreateTemp(filepath.Dir(p), ".attempts-")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

type symphonyIssue struct {
	ID           string            `json:"id"`
	NativeRef    map[string]string `json:"native_ref"`
	Identifier   string            `json:"identifier"`
	Title        string            `json:"title"`
	Description  *string           `json:"description"`
	Priority     int               `json:"priority"`
	State        string            `json:"state"`
	BranchName   *string           `json:"branch_name"`
	URL          *string           `json:"url"`
	AssigneeID   *string           `json:"assignee_id"`
	Labels       []string          `json:"labels"`
	BlockedBy    []wireBlocker     `json:"blocked_by"`
	Dispatchable bool              `json:"dispatchable"`
	CreatedAt    *time.Time        `json:"created_at"`
	UpdatedAt    *time.Time        `json:"updated_at"`
}

func toSymphony(t taskstore.Task, all []taskstore.Task) symphonyIssue {
	labels := t.Labels
	if labels == nil {
		labels = []string{}
	}
	blocked := []wireBlocker{}
	for _, b := range t.BlockedBy {
		blocked = append(blocked, wireBlocker{ID: b.ID, Title: b.Title})
	}
	dispatchable := isDispatchable(t, all)
	var desc *string
	if t.Description != "" {
		desc = &t.Description
	}
	return symphonyIssue{
		ID: t.ID, NativeRef: map[string]string{}, Identifier: t.ID, Title: t.Title,
		Description: desc, Priority: t.Priority, State: string(t.Status),
		BranchName: nil, URL: nil, AssigneeID: nil, Labels: labels,
		BlockedBy: blocked, Dispatchable: dispatchable,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
}

// matchingStateName returns the first requested name that selects status,
// so the caller can echo it back as the row's native state.
func matchingStateName(status taskstore.Status, names []string) (string, bool) {
	for _, n := range names {
		switch strings.ToLower(strings.TrimSpace(n)) {
		case "todo", "open", "ready":
			if status == taskstore.StatusOpen {
				return n, true
			}
		case "doing", "in_progress", "in-progress", "in progress":
			if status == taskstore.StatusInProgress {
				return n, true
			}
		case "done", "closed", "canceled", "cancelled":
			if status == taskstore.StatusClosed {
				return n, true
			}
		case "blocked":
			if status == taskstore.StatusBlocked {
				return n, true
			}
		case "deferred":
			if status == taskstore.StatusDeferred {
				return n, true
			}
		case "needs-human", "needs_human", "needs human":
			if status == taskstore.StatusNeedsHuman {
				return n, true
			}
		default:
			if string(status) == n {
				return n, true
			}
		}
	}
	return "", false
}
