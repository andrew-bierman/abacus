package probes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
)

const (
	defaultDropinTTL     = 60 * time.Second
	defaultDropinTimeout = 10 * time.Second
)

// Dropin describes one SwiftBar-style executable script under ~/.config/<brand>/probes.d/.
type Dropin struct {
	Name string
	Path string
	TTL  time.Duration
}

// DefaultDropinsDir returns $XDG_CONFIG_HOME/<brand>/probes.d or ~/.config/<brand>/probes.d.
func DefaultDropinsDir() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, brand.Name, "probes.d"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("cannot resolve home directory for probes.d")
	}
	return filepath.Join(home, ".config", brand.Name, "probes.d"), nil
}

// DiscoverDropins finds safe, executable, non-world/group-writable scripts in dir.
// Missing dir returns (nil, nil). Filenames may encode a SwiftBar-style TTL before the
// extension (e.g. custom-quota.60s.sh, spend.5m.py).
func DiscoverDropins(dir string) ([]Dropin, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, nil
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(absDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var dropins []Dropin
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || entry.IsDir() {
			continue
		}
		fullPath := filepath.Join(absDir, name)
		fi, err := os.Lstat(fullPath)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		mode := fi.Mode().Perm()
		// Must be executable by owner and must not be group/world-writable.
		if mode&0o100 == 0 || mode&0o022 != 0 {
			continue
		}
		probeName, ttl := parseDropinFilename(name)
		dropins = append(dropins, Dropin{
			Name: probeName,
			Path: fullPath,
			TTL:  ttl,
		})
	}

	sort.Slice(dropins, func(i, j int) bool {
		if dropins[i].Name != dropins[j].Name {
			return dropins[i].Name < dropins[j].Name
		}
		return dropins[i].Path < dropins[j].Path
	})
	return dropins, nil
}

func parseDropinFilename(filename string) (name string, ttl time.Duration) {
	ttl = defaultDropinTTL
	stem := filename
	if ext := filepath.Ext(stem); ext != "" {
		stem = strings.TrimSuffix(stem, ext)
	}
	if dot := strings.LastIndexByte(stem, '.'); dot > 0 {
		candidate := stem[dot+1:]
		if d, err := time.ParseDuration(candidate); err == nil && d > 0 {
			ttl = d
			stem = stem[:dot]
		}
	}
	return stem, ttl
}

// RunDropin executes a discovered drop-in script with a bounded timeout and 1 MiB stdout cap,
// decoding its JSON output via DecodeEnvelope (abacus.quota.v1, abacus.spend.v1, or abacus.tasks.v1).
func RunDropin(ctx context.Context, d Dropin) (any, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultDropinTimeout)
		defer cancel()
	}

	cmd := exec.CommandContext(ctx, d.Path)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &dropinLimitWriter{buf: &stdout, max: MaxPayloadBytes + 1}
	cmd.Stderr = &dropinLimitWriter{buf: &stderr, max: 4096}
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(core.Sanitize(stderr.String()))
		if msg != "" {
			return nil, fmt.Errorf("dropin %s failed (%v): %s", d.Name, err, msg)
		}
		return nil, fmt.Errorf("dropin %s failed: %w", d.Name, err)
	}
	if stdout.Len() > MaxPayloadBytes {
		return nil, ErrPayloadTooLarge
	}
	return DecodeEnvelope(stdout.Bytes())
}

const maxDropinWorkers = 4

type cachedDropin struct {
	payload   any
	expiresAt time.Time
}

type inflightDropin struct {
	done    chan struct{}
	payload any
	err     error
	gen     uint64
}

// DropinResult holds the outcome of running one Dropin in DropinRunner.RunAll.
type DropinResult struct {
	Dropin  Dropin
	Payload any
	Err     error
}

// DropinRunner executes probes.d drop-ins with per-dropin TTL caching (honoring Dropin.TTL)
// and in-flight singleflight coalescing so concurrent callers share one subprocess execution.
type DropinRunner struct {
	Now func() time.Time
	Run func(context.Context, Dropin) (any, error)

	mu       sync.Mutex
	cached   map[string]cachedDropin
	inflight map[string]*inflightDropin
	cacheGen uint64
}

// NewDropinRunner constructs a DropinRunner with default clock and RunDropin executor.
func NewDropinRunner() *DropinRunner {
	return &DropinRunner{Now: time.Now, Run: RunDropin}
}

func (r *DropinRunner) now() time.Time {
	if r != nil && r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *DropinRunner) exec(ctx context.Context, d Dropin) (any, error) {
	if r != nil && r.Run != nil {
		return r.Run(ctx, d)
	}
	return RunDropin(ctx, d)
}

// Invalidate clears the cached result for path (or all entries when path is empty).
func (r *DropinRunner) Invalidate(path string) {
	r.mu.Lock()
	r.cacheGen++
	if path == "" {
		clear(r.cached)
	} else {
		delete(r.cached, path)
	}
	r.mu.Unlock()
}

// Fetch returns a cached payload when within d.TTL, coalesces concurrent misses onto a
// single subprocess execution, or runs d and caches its decoded payload.
func (r *DropinRunner) Fetch(ctx context.Context, d Dropin) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := r.now()
	r.mu.Lock()
	if c, ok := r.cached[d.Path]; ok && now.Before(c.expiresAt) {
		r.mu.Unlock()
		return c.payload, nil
	}
	if call, ok := r.inflight[d.Path]; ok {
		r.mu.Unlock()
		select {
		case <-call.done:
			return call.payload, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if r.inflight == nil {
		r.inflight = make(map[string]*inflightDropin)
	}
	call := &inflightDropin{done: make(chan struct{}), gen: r.cacheGen}
	r.inflight[d.Path] = call
	r.mu.Unlock()

	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultDropinTimeout)
	go func() {
		defer cancel()
		payload, err := r.exec(runCtx, d)
		call.payload = payload
		call.err = err

		ttl := d.TTL
		if ttl == 0 {
			ttl = defaultDropinTTL
		}
		r.mu.Lock()
		if err == nil && ttl > 0 && r.cacheGen == call.gen {
			if r.cached == nil {
				r.cached = make(map[string]cachedDropin)
			}
			r.cached[d.Path] = cachedDropin{payload: payload, expiresAt: r.now().Add(ttl)}
		}
		if r.inflight[d.Path] == call {
			delete(r.inflight, d.Path)
		}
		r.mu.Unlock()
		close(call.done)
	}()

	select {
	case <-call.done:
		return call.payload, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// RunAll executes dropins concurrently (bounded to maxDropinWorkers) while preserving order.
func (r *DropinRunner) RunAll(ctx context.Context, dropins []Dropin) []DropinResult {
	results := make([]DropinResult, len(dropins))
	if len(dropins) == 0 {
		return results
	}
	workers := min(maxDropinWorkers, len(dropins))
	jobs := make(chan int, len(dropins))
	for i := range dropins {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				d := dropins[idx]
				payload, err := r.Fetch(ctx, d)
				results[idx] = DropinResult{Dropin: d, Payload: payload, Err: err}
			}
		}()
	}
	wg.Wait()
	return results
}

type dropinLimitWriter struct {
	buf *bytes.Buffer
	max int
}

func (w *dropinLimitWriter) Write(p []byte) (int, error) {
	rem := w.max - w.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			_, _ = w.buf.Write(p[:rem])
		} else {
			_, _ = w.buf.Write(p)
		}
	}
	return len(p), nil
}
