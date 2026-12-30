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

// RunDropin executes a discovered drop-in script with a bounded timeout, a 1 MiB stdout cap and the
// environment CommandEnv allows,
// decoding its JSON output via DecodeEnvelope (abacus.quota.v1, abacus.spend.v1, or abacus.tasks.v1).
func RunDropin(ctx context.Context, d Dropin) (any, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultDropinTimeout)
		defer cancel()
	}

	cmd := exec.CommandContext(ctx, d.Path)
	cmd.Env = CommandEnv(ctx, os.Environ())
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
