package localtasks

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
		size      int64
		modTimeNS int64
		issues    []core.TaskIssue
		warnings  []string
		fatalErr  error
		cacheMiss bool
	}
	results := make([]fileResult, len(disc.Files))
	// Grab an immutable snapshot of fileCache once so workers never contend on p.mu.
	p.mu.Lock()
	cache := p.fileCache
	p.mu.Unlock()
	var anyMiss atomic.Bool

	processFile := func(idx int) {
		if ctx.Err() != nil {
			return
		}
		file := disc.Files[idx]
		fi, serr := os.Stat(file)
		if serr != nil {
			results[idx].warnings = []string{fmt.Sprintf("%s: %v", filepath.Base(file), serr)}
			return
		}
		sz, mns := fi.Size(), fi.ModTime().UnixNano()
		results[idx].size = sz
		results[idx].modTimeNS = mns
		if cache != nil {
			if cached, ok := cache[file]; ok && cached.size == sz && cached.modTimeNS == mns {
				results[idx].issues = cached.issues
				results[idx].warnings = cached.warnings
				return
			}
		}
		sizeHint := int64(0)
		if fi.Mode().IsRegular() {
			sizeHint = sz
		}
		data, rerr := readBoundedFileSize(file, sizeHint, maxTotalSize)
		if rerr != nil {
			results[idx].warnings = []string{fmt.Sprintf("%s: %v", filepath.Base(file), rerr)}
			return
		}
		kind, _ := fileKind(file)
		var parsed []core.TaskIssue
		var warns []string
		switch kind {
		case KindJSONFile, KindJSONLFile:
			issues, perr := ParseJSON(file, data, fi.ModTime())
			if perr != nil {
				results[idx].fatalErr = perr
				return
			}
			parsed = issues
		case KindMarkdown:
			issues, mwarns, perr := ParseMarkdown(file, data, fi.ModTime())
			if perr != nil {
				results[idx].warnings = []string{fmt.Sprintf("%s: %v", filepath.Base(file), perr)}
				return
			}
			warns = mwarns
			parsed = issues
		}
		results[idx].issues = parsed
		results[idx].warnings = warns
		results[idx].cacheMiss = true
		anyMiss.Store(true)
	}

	if len(disc.Files) == 1 {
		processFile(0)
	} else if len(disc.Files) > 1 {
		workers := min(maxLocalTaskWorkers, len(disc.Files))
		var nextIdx atomic.Int64
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					idx := int(nextIdx.Add(1) - 1)
					if idx >= len(disc.Files) || ctx.Err() != nil {
						return
					}
					processFile(idx)
				}
			}()
		}
		wg.Wait()
	}
	if err := ctx.Err(); err != nil {
		return core.TaskSnapshot{}, err
	}

	// Copy-on-write batch publish when any file missed or deleted files need pruning.
	if anyMiss.Load() || (cache != nil && len(cache) > len(disc.Files)) {
		p.mu.Lock()
		cur := p.fileCache
		next := make(map[string]cachedFileTasks, len(disc.Files))
		for i, f := range disc.Files {
			r := &results[i]
			if r.cacheMiss {
				next[f] = cachedFileTasks{
					size:      r.size,
					modTimeNS: r.modTimeNS,
					issues:    r.issues,
					warnings:  r.warnings,
				}
			} else if cur != nil {
				if c, ok := cur[f]; ok {
					next[f] = c
				}
			} else if cache != nil {
				if c, ok := cache[f]; ok {
					next[f] = c
				}
			}
		}
		p.fileCache = next
		p.mu.Unlock()
	}

	var totalBytes int64
	totalIssues := 0
	totalWarnings := 0
	for i := range results {
		r := &results[i]
		totalBytes += r.size
		if totalBytes > maxTotalSize {
			return core.TaskSnapshot{}, fmt.Errorf("local tasks exceed %d MiB limit", maxTotalSize>>20)
		}
		if r.fatalErr != nil {
			return core.TaskSnapshot{}, r.fatalErr
		}
		totalIssues += len(r.issues)
		totalWarnings += len(r.warnings)
	}

	if totalWarnings > 0 {
		snap.Warnings = make([]string, 0, totalWarnings)
	}
	seenIDs := make(map[string]struct{}, totalIssues)
	if totalIssues > 0 {
		snap.Issues = make([]core.TaskIssue, 0, totalIssues)
	}
	for i := range results {
		r := &results[i]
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

	slices.SortFunc(snap.Issues, func(a, b core.TaskIssue) int {
		if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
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
	var closedIDs map[string]struct{}
	for _, it := range snap.Issues {
		if it.Status == "closed" {
			if closedIDs == nil {
				closedIDs = make(map[string]struct{})
			}
			closedIDs[it.ID] = struct{}{}
		}
	}

	recent := make([]core.Task, 0, len(snap.Issues))
	for _, it := range snap.Issues {
		counts.Total++
		switch it.Status {
		case "open":
			counts.Open++
			if len(it.Deps) == 0 || !hasUnclosedBlocker(it, closedIDs) {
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
	type statEntry struct {
		size      int64
		modTimeNS int64
		err       error
	}
	stats := make([]statEntry, len(disc.Files))
	if len(disc.Files) == 1 {
		if fi, serr := os.Stat(disc.Files[0]); serr != nil {
			stats[0].err = serr
		} else {
			stats[0].size = fi.Size()
			stats[0].modTimeNS = fi.ModTime().UnixNano()
		}
	} else if len(disc.Files) > 1 {
		workers := min(maxLocalTaskWorkers, len(disc.Files))
		var nextIdx atomic.Int64
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					idx := int(nextIdx.Add(1) - 1)
					if idx >= len(disc.Files) || ctx.Err() != nil {
						return
					}
					if fi, serr := os.Stat(disc.Files[idx]); serr != nil {
						stats[idx].err = serr
					} else {
						stats[idx].size = fi.Size()
						stats[idx].modTimeNS = fi.ModTime().UnixNano()
					}
				}
			}()
		}
		wg.Wait()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	rootPrefix := disc.Root
	if rootPrefix != "" && !strings.HasSuffix(rootPrefix, string(filepath.Separator)) {
		rootPrefix += string(filepath.Separator)
	}
	h := sha256.New()
	buf := make([]byte, 0, 256)
	for i, f := range disc.Files {
		st := stats[i]
		if st.err != nil {
			return "", fmt.Errorf("%w: %v", core.ErrFingerprintFailed, st.err)
		}
		var rel string
		if rootPrefix != "" && strings.HasPrefix(f, rootPrefix) {
			rel = f[len(rootPrefix):]
		} else if r, rerr := filepath.Rel(disc.Root, f); rerr == nil {
			rel = r
		} else {
			rel = f
		}
		buf = append(buf[:0], filepath.ToSlash(rel)...)
		buf = append(buf, 0)
		buf = strconv.AppendInt(buf, st.size, 10)
		buf = append(buf, 0)
		buf = strconv.AppendInt(buf, st.modTimeNS, 10)
		buf = append(buf, '\n')
		_, _ = h.Write(buf)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hasUnclosedBlocker(it core.TaskIssue, closed map[string]struct{}) bool {
	for _, d := range it.Deps {
		if d.Type == "" || d.Type == "blocks" {
			if _, ok := closed[d.DependsOn]; !ok {
				return true
			}
		}
	}
	return false
}

func readBoundedFileSize(path string, sizeHint, limit int64) ([]byte, error) {
	if sizeHint > limit {
		return nil, fmt.Errorf("file exceeds %d MiB limit", limit>>20)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if sizeHint <= 0 {
		data, err := io.ReadAll(io.LimitReader(f, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > limit {
			return nil, fmt.Errorf("file exceeds %d MiB limit", limit>>20)
		}
		return data, nil
	}
	buf := make([]byte, 0, sizeHint+1)
	r := io.LimitReader(f, limit+1)
	for {
		if len(buf) == cap(buf) {
			nextCap := cap(buf) * 2
			if int64(nextCap) > limit+1 {
				nextCap = int(limit + 1)
			}
			if nextCap <= cap(buf) {
				nextCap = cap(buf) + 1
			}
			grown := make([]byte, len(buf), nextCap)
			copy(grown, buf)
			buf = grown
		}
		n, err := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if int64(len(buf)) > limit {
			return nil, fmt.Errorf("file exceeds %d MiB limit", limit>>20)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
	}
	return buf, nil
}
