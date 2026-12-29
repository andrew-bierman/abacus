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
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

const maxLocalTaskWorkers = 8

type cachedFileTasks struct {
	size      int64
	modTimeNS int64
	issues    []core.TaskIssue
	warnings  []string
}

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

	mu        sync.Mutex
	fileCache map[string]cachedFileTasks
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

	type fileResult struct {
		size     int64
		issues   []core.TaskIssue
		warnings []string
		fatalErr error
	}
	results := make([]fileResult, len(disc.Files))
	if len(disc.Files) > 0 {
		workers := min(maxLocalTaskWorkers, len(disc.Files))
		jobs := make(chan int, len(disc.Files))
		for i := range disc.Files {
			jobs <- i
		}
		close(jobs)

		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					if ctx.Err() != nil {
						return
					}
					file := disc.Files[idx]
					fi, serr := os.Stat(file)
					if serr != nil {
						results[idx].warnings = []string{fmt.Sprintf("%s: %v", filepath.Base(file), serr)}
						continue
					}
					sz, mns := fi.Size(), fi.ModTime().UnixNano()
					results[idx].size = sz
					if cached, ok := p.lookupFileCache(file, sz, mns); ok {
						results[idx].issues = cached.issues
						results[idx].warnings = cached.warnings
						continue
					}
					data, rerr := readBoundedFile(file, maxTotalSize)
					if rerr != nil {
						results[idx].warnings = []string{fmt.Sprintf("%s: %v", filepath.Base(file), rerr)}
						continue
					}
					kind, _ := fileKind(file)
					var parsed []core.TaskIssue
					var warns []string
					switch kind {
					case KindJSONFile, KindJSONLFile:
						issues, perr := ParseJSON(file, data, fi.ModTime())
						if perr != nil {
							results[idx].fatalErr = perr
							continue
						}
						parsed = issues
					case KindMarkdown:
						issues, mwarns, perr := ParseMarkdown(file, data, fi.ModTime())
						if perr != nil {
							results[idx].warnings = []string{fmt.Sprintf("%s: %v", filepath.Base(file), perr)}
							continue
						}
						warns = mwarns
						parsed = issues
					}
					p.storeFileCache(file, cachedFileTasks{
						size:      sz,
						modTimeNS: mns,
						issues:    parsed,
						warnings:  warns,
					})
					results[idx].issues = parsed
					results[idx].warnings = warns
				}
			}()
		}
		wg.Wait()
	}
	if err := ctx.Err(); err != nil {
		return core.TaskSnapshot{}, err
	}

	p.pruneFileCache(disc.Files)

	var totalBytes int64
	seenIDs := make(map[string]struct{})
	for _, r := range results {
		totalBytes += r.size
		if totalBytes > maxTotalSize {
			return core.TaskSnapshot{}, fmt.Errorf("local tasks exceed %d MiB limit", maxTotalSize>>20)
		}
		if r.fatalErr != nil {
			return core.TaskSnapshot{}, r.fatalErr
		}
		snap.Warnings = append(snap.Warnings, r.warnings...)
		for _, issue := range r.issues {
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

func (p *Provider) lookupFileCache(path string, size, modTimeNS int64) (cachedFileTasks, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fileCache == nil {
		return cachedFileTasks{}, false
	}
	c, ok := p.fileCache[path]
	if !ok || c.size != size || c.modTimeNS != modTimeNS {
		return cachedFileTasks{}, false
	}
	return c, true
}

func (p *Provider) storeFileCache(path string, entry cachedFileTasks) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fileCache == nil {
		p.fileCache = make(map[string]cachedFileTasks)
	}
	p.fileCache[path] = entry
}

func (p *Provider) pruneFileCache(active []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.fileCache) <= len(active) {
		return
	}
	keep := make(map[string]struct{}, len(active))
	for _, f := range active {
		keep[f] = struct{}{}
	}
	for k := range p.fileCache {
		if _, ok := keep[k]; !ok {
			delete(p.fileCache, k)
		}
	}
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
