// Package trackerstore is abacus's one door to task trackers: every tracker
// (bd, br, tk, a protocol v1 executable, or the dependency-free files
// adapter) is reached through github.com/andrew-bierman/taskstore v0.4.0.
// abacus invents no task spec of its own; taskstore's Task model is the spec.
//
// Resolution (first wins): ABACUS_TRACKER_ADAPTER (files|bd-dolt|br-sqlite|tk|command),
// ABACUS_TRACKER_COMMAND (JSON array, implies command), a .beads directory
// (bd-dolt), a .tickets directory (tk), else the files adapter. The files
// adapter is the default only where nothing is configured or detected.
package trackerstore

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/andrew-bierman/taskstore"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Adapter names accepted by ABACUS_TRACKER_ADAPTER.
const (
	Files    = "files"
	BDDolt   = "bd-dolt"
	BRSQLite = "br-sqlite"
	TK       = "tk"
	Command  = "command"
)

// Resolve returns the taskstore.Config for dir. ReadOnly is always on for
// abacus reads; EnvAllow/EnvScrub keep tracker subprocesses from inheriting
// beads/gh secrets (taskstore issue 18 shape, applied here).
func Resolve(dir string) (taskstore.Config, error) {
	cfg := taskstore.Config{
		Path:           dir,
		ReadOnly:       true,
		Timeout:        30 * time.Second,
		MaxOutputBytes: 16 << 20,
		EnvAllow:       []string{"PATH", "HOME", "USER", "LANG", "LC_*", "TERM", "NO_COLOR", "TMPDIR"},
		EnvScrub:       []string{"BEADS_*", "BD_*"},
	}
	if v := strings.TrimSpace(os.Getenv("ABACUS_TRACKER_ADAPTER")); v != "" {
		switch v {
		case Files, BDDolt, BRSQLite, TK, Command:
			cfg.Adapter = taskstore.AdapterKind(v)
		default:
			return cfg, fmt.Errorf("ABACUS_TRACKER_ADAPTER %q: want files, bd-dolt, br-sqlite, tk or command", v)
		}
	} else if raw := strings.TrimSpace(os.Getenv("ABACUS_TRACKER_COMMAND")); raw != "" {
		var cmd []string
		if err := json.Unmarshal([]byte(raw), &cmd); err != nil || len(cmd) == 0 {
			return cfg, fmt.Errorf("ABACUS_TRACKER_COMMAND must be a non-empty JSON array of argv, e.g. [\"./gh-tracker\"]")
		}
		cfg.Adapter = taskstore.AdapterCommand
		cfg.Command = cmd
	} else {
		cfg.Adapter = detect(dir)
	}
	if cfg.Adapter == taskstore.AdapterFiles {
		// Default store lives beside the tracker dir, never in ~/.abacus.
		cfg.Files = &taskstore.FilesConfig{Dir: filepath.Join(dir, ".tasks")}
	}
	return cfg, nil
}

func detect(dir string) taskstore.AdapterKind {
	if dir != "" {
		if _, err := os.Stat(filepath.Join(dir, ".beads")); err == nil {
			return taskstore.AdapterBDDolt
		}
		if _, err := os.Stat(filepath.Join(dir, ".tickets")); err == nil {
			return taskstore.AdapterTK
		}
	}
	return taskstore.AdapterFiles
}

// IsDefault reports whether dir resolves to the files default (no explicit
// adapter/command and no .beads/.tickets detected).
func IsDefault(dir string) bool {
	if os.Getenv("ABACUS_TRACKER_ADAPTER") != "" || os.Getenv("ABACUS_TRACKER_COMMAND") != "" {
		return false
	}
	return detect(dir) == taskstore.AdapterFiles
}

// Open opens the resolved store for dir.
func Open(ctx context.Context, dir string) (taskstore.TaskStore, error) {
	cfg, err := Resolve(dir)
	if err != nil {
		return nil, err
	}
	return taskstore.Open(cfg)
}

// ListAll reads every task (closed included) through taskstore, read-only.
func ListAll(ctx context.Context, dir string) ([]taskstore.Task, error) {
	store, err := Open(ctx, dir)
	if err != nil {
		return nil, err
	}
	return store.List(ctx, taskstore.ListQuery{IncludeClosed: true, IncludeComments: true})
}

// Ready lists dispatchable (open) tasks.
func Ready(ctx context.Context, dir string) ([]taskstore.Task, error) {
	store, err := Open(ctx, dir)
	if err != nil {
		return nil, err
	}
	return store.Ready(ctx, taskstore.ListQuery{})
}

// Fingerprint returns a cheap change token when the adapter is a Revisioner
// (files, bd-dolt, tk, br-sqlite); "" otherwise.
func Fingerprint(ctx context.Context, dir string) (string, error) {
	store, err := Open(ctx, dir)
	if err != nil {
		return "", err
	}
	rev, ok := store.(taskstore.Revisioner)
	if !ok {
		return "", nil
	}
	return rev.Revision(ctx)
}

// ToSnapshot converts taskstore tasks to a core.TaskSnapshot. bd's export
// path is kept where it carries more data (design/notes/acceptance/comments
// in bulk); this conversion is for files/tk/command trackers.
func ToSnapshot(tasks []taskstore.Task, readAt time.Time, tracker string) core.TaskSnapshot {
	snap := core.TaskSnapshot{ReadAt: readAt, Tracker: core.Sanitize(tracker)}
	for _, t := range tasks {
		iss := core.TaskIssue{
			ID: core.Sanitize(t.ID), Title: core.Sanitize(t.Title), Description: core.Sanitize(t.Description),
			Design: core.Sanitize(t.Design), Notes: core.Sanitize(t.Notes), Acceptance: core.Sanitize(t.AcceptanceCriteria),
			Status: string(t.Status), Priority: t.Priority, Type: core.Sanitize(t.Type),
			Assignee: core.Sanitize(t.Assignee), CloseReason: core.Sanitize(t.CloseReason),
		}
		for _, l := range t.Labels {
			iss.Labels = append(iss.Labels, core.Sanitize(l))
		}
		for _, d := range t.BlockedBy {
			iss.Deps = append(iss.Deps, core.TaskDep{DependsOn: core.Sanitize(d.ID), Type: "blocks"})
		}
		for _, c := range t.Comments {
			cmt := core.TaskComment{Author: core.Sanitize(c.Author), Text: core.Sanitize(c.Body)}
			if c.CreatedAt != nil {
				cmt.CreatedAt = *c.CreatedAt
			}
			iss.Comments = append(iss.Comments, cmt)
		}
		if t.CreatedAt != nil {
			iss.CreatedAt = *t.CreatedAt
		}
		if t.UpdatedAt != nil {
			iss.UpdatedAt = *t.UpdatedAt
		}
		if t.ClosedAt != nil {
			iss.ClosedAt = *t.ClosedAt
		}
		if t.DeferUntil != nil {
			iss.DeferUntil = *t.DeferUntil
		}
		snap.Issues = append(snap.Issues, iss)
	}
	return snap
}

// HasLocalStore reports whether dir itself holds a non-bd store: an
// explicit adapter/command, a .tickets dir, or a .tasks dir. A bare
// subfolder of a bd project has none of these, so reads walk up to .beads.
func HasLocalStore(dir string) bool {
	if os.Getenv("ABACUS_TRACKER_ADAPTER") != "" || os.Getenv("ABACUS_TRACKER_COMMAND") != "" {
		return true
	}
	for _, name := range []string{".tickets", ".tasks"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

// AdapterOf returns the resolved adapter name for dir (env override wins).
func AdapterOf(dir string) string {
	if v := strings.TrimSpace(os.Getenv("ABACUS_TRACKER_ADAPTER")); v != "" {
		return v
	}
	if strings.TrimSpace(os.Getenv("ABACUS_TRACKER_COMMAND")) != "" {
		return Command
	}
	return string(detect(dir))
}
