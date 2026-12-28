package localtasks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

var (
	_ core.TaskSource        = (*Provider)(nil)
	_ core.TaskProvider      = (*Provider)(nil)
	_ core.TaskReader        = (*Provider)(nil)
	_ core.TaskFingerprinter = (*Provider)(nil)
)

// Provider reads local tk/JSON/Markdown task folders without external binaries.
type Provider struct {
	Path string
	Now  func() time.Time
}

// NewProvider returns a Provider reading local tasks from path.
func NewProvider(path string) *Provider {
	return &Provider{Path: path, Now: time.Now}
}

func (p *Provider) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Snapshot reads all discovered local task files into a sanitized core.TaskSnapshot.
func (p *Provider) Snapshot(ctx context.Context) (core.TaskSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return core.TaskSnapshot{}, err
	}
	disc, err := Discover(p.Path)
	if err != nil {
		if errors.Is(err, ErrNoLocalTasks) || os.IsNotExist(err) {
			return core.TaskSnapshot{}, &core.NotConnectedError{
				Reason:       "No local task files found.",
				HowToConnect: "Point Abacus at a folder with .tickets/, tasks.json, or Markdown task files.",
			}
		}
		return core.TaskSnapshot{}, err
	}

	snap := core.TaskSnapshot{
		ReadAt:  p.now(),
		Tracker: core.Sanitize(disc.Name),
		Root:    disc.Root,
	}

	var totalBytes int64
	seenIDs := make(map[string]struct{})
	for _, file := range disc.Files {
		if err := ctx.Err(); err != nil {
			return core.TaskSnapshot{}, err
		}
		fi, err := os.Stat(file)
		if err != nil {
			snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s: %v", filepath.Base(file), err))
			continue
		}
		totalBytes += fi.Size()
		if totalBytes > maxTotalSize {
			return core.TaskSnapshot{}, fmt.Errorf("local tasks exceed %d MiB limit", maxTotalSize>>20)
		}
		data, err := readBoundedFile(file, maxTotalSize)
		if err != nil {
			snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s: %v", filepath.Base(file), err))
			continue
		}
		kind, _ := fileKind(file)
		var parsed []core.TaskIssue
		switch kind {
		case KindJSONFile, KindJSONLFile:
			issues, perr := ParseJSON(file, data, fi.ModTime())
			if perr != nil {
				return core.TaskSnapshot{}, perr
			}
			parsed = issues
		case KindMarkdown:
			issues, warns, perr := ParseMarkdown(file, data, fi.ModTime())
			if perr != nil {
				snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s: %v", filepath.Base(file), perr))
				continue
			}
			snap.Warnings = append(snap.Warnings, warns...)
			parsed = issues
		}
		for _, issue := range parsed {
			if _, dup := seenIDs[issue.ID]; dup {
				snap.Warnings = append(snap.Warnings, fmt.Sprintf("duplicate task id %q skipped", issue.ID))
				continue
			}
			seenIDs[issue.ID] = struct{}{}
			snap.Issues = append(snap.Issues, issue)
		}
	}

	sort.Slice(snap.Issues, func(i, j int) bool {
		if snap.Issues[i].Priority != snap.Issues[j].Priority {
			return snap.Issues[i].Priority < snap.Issues[j].Priority
		}
		return snap.Issues[i].ID < snap.Issues[j].ID
	})
	return snap, nil
}

// Tasks returns a compact core.TasksReport computed from Snapshot.
func (p *Provider) Tasks(ctx context.Context) (core.TasksReport, error) {
	snap, err := p.Snapshot(ctx)
	if err != nil {
		return core.TasksReport{}, err
	}

	var counts core.TaskCounts
	closedIDs := make(map[string]bool)
	for _, it := range snap.Issues {
		if it.Status == "closed" {
			closedIDs[it.ID] = true
		}
	}

	recent := make([]core.Task, 0, len(snap.Issues))
	for _, it := range snap.Issues {
		counts.Total++
		switch it.Status {
		case "open":
			counts.Open++
			if !hasUnclosedBlocker(it, closedIDs) {
				counts.Ready++
			} else {
				counts.Blocked++
			}
		case "in_progress":
			counts.InProgress++
		case "blocked":
			counts.Blocked++
		case "deferred":
			counts.Deferred++
		case "closed":
			counts.Closed++
		}
		updated := ""
		if !it.UpdatedAt.IsZero() {
			updated = it.UpdatedAt.UTC().Format(time.RFC3339)
		}
		recent = append(recent, core.Task{
			ID:        it.ID,
			Title:     it.Title,
			Status:    it.Status,
			Priority:  it.Priority,
			Type:      it.Type,
			Assignee:  it.Assignee,
			UpdatedAt: updated,
		})
	}

	return core.TasksReport{
		Header: core.Header{
			Domain:  core.DomainTasks,
			Title:   core.DomainTasks.Title(),
			State:   core.Connected,
			Source:  core.SourceTracker,
			Summary: fmt.Sprintf("%d tasks (%d ready, %d closed)", counts.Total, counts.Ready, counts.Closed),
		},
		Counts: counts,
		Recent: recent,
	}, nil
}

// ReadTask re-reads a single task by ID from the local task source.
func (p *Provider) ReadTask(ctx context.Context, id string) (core.Task, error) {
	snap, err := p.Snapshot(ctx)
	if err != nil {
		return core.Task{}, err
	}
	for _, it := range snap.Issues {
		if it.ID != id {
			continue
		}
		var deps []string
		for _, d := range it.Deps {
			if d.Type == "blocks" || d.Type == "" {
				deps = append(deps, d.DependsOn)
			}
		}
		updated := ""
		if !it.UpdatedAt.IsZero() {
			updated = it.UpdatedAt.UTC().Format(time.RFC3339)
		}
		return core.Task{
			ID:        it.ID,
			Title:     it.Title,
			Status:    it.Status,
			Priority:  it.Priority,
			Type:      it.Type,
			Assignee:  it.Assignee,
			UpdatedAt: updated,
			Labels:    append([]string(nil), it.Labels...),
			DependsOn: deps,
		}, nil
	}
	return core.Task{}, fmt.Errorf("task %q not found", id)
}

// Fingerprint computes a cheap SHA-256 fingerprint from the task files' paths, sizes, and mtimes.
func (p *Provider) Fingerprint(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	disc, err := Discover(p.Path)
	if err != nil {
		if errors.Is(err, ErrNoLocalTasks) || os.IsNotExist(err) {
			return "", core.ErrNoFingerprint
		}
		return "", fmt.Errorf("%w: %v", core.ErrFingerprintFailed, err)
	}
	h := sha256.New()
	for _, f := range disc.Files {
		fi, err := os.Stat(f)
		if err != nil {
			return "", fmt.Errorf("%w: %v", core.ErrFingerprintFailed, err)
		}
		rel, err := filepath.Rel(disc.Root, f)
		if err != nil {
			rel = f
		}
		fmt.Fprintf(h, "%s\x00%d\x00%d\n", filepath.ToSlash(rel), fi.Size(), fi.ModTime().UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hasUnclosedBlocker(it core.TaskIssue, closed map[string]bool) bool {
	for _, d := range it.Deps {
		if (d.Type == "" || d.Type == "blocks") && !closed[d.DependsOn] {
			return true
		}
	}
	return false
}

func readBoundedFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("file exceeds %d MiB limit", limit>>20)
	}
	return data, nil
}
