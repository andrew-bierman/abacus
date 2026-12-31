// Package packs implements declarative packs: a manifest of pinned,
// checksum-verified add-ons plus config. Install never executes scripts,
// never overwrites user config or installed tools, and records a receipt
// so remove takes out only what the pack added.
package packs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Manifest is packs/<name>/pack.json. No scripts are run by install.
type Manifest struct {
	Name    string            `json:"name"`
	Tracker string            `json:"tracker,omitempty"` // taskstore adapter this pack prefers (files, tk, ...)
	Addons  []string          `json:"addons,omitempty"`  // add-on names, pinned in core.AddonPins
	Config  map[string]string `json:"config,omitempty"`  // applied only where the key is unset
	Lambe   *LambeConfig      `json:"lambe,omitempty"`   // lambe command tracker, written to .lambe/config.yaml
	Notes   string            `json:"notes,omitempty"`
}

// LambeConfig configures lambe's tracker as a protocol v1 command.
type LambeConfig struct {
	Command []string `json:"command"` // e.g. ["abacus", "tracker", "serve"]
}

// Receipt records what an install added, for remove.
type Receipt struct {
	Name      string   `json:"name"`
	Addons    []string `json:"addons,omitempty"`
	Config    []string `json:"config,omitempty"` // keys this pack set (only unset ones)
	Skipped   []string `json:"skipped,omitempty"`
	LambeFile string   `json:"lambe_file,omitempty"` // .lambe/config.yaml this pack created (only if absent)
}

func Dir() (string, error) {
	root, err := core.ToolsDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "packs"), nil
}

func receiptPath(name string) (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, name+".json"), nil
}

// List returns pack names found in the embedded packs directory (packs/).
func List(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			if _, err := os.Stat(filepath.Join(root, e.Name(), "pack.json")); err == nil {
				names = append(names, e.Name())
			}
		}
	}
	sort.Strings(names)
	return names, nil
}

func Load(root, name string) (Manifest, error) {
	var m Manifest
	b, err := os.ReadFile(filepath.Join(root, name, "pack.json"))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("pack %s: %w", name, err)
	}
	if m.Name == "" {
		m.Name = name
	}
	for _, a := range m.Addons {
		if _, ok := core.LookupAddonPin(a); !ok {
			return m, fmt.Errorf("pack %s: unknown add-on %q", name, a)
		}
	}
	return m, nil
}

// Preview describes what Install would do, without changing anything.
func Preview(m Manifest) string {
	s := fmt.Sprintf("pack %s", m.Name)
	if m.Tracker != "" {
		s += fmt.Sprintf(" (tracker: %s)", m.Tracker)
	}
	s += "\n  add-ons: "
	if len(m.Addons) == 0 {
		s += "none"
	} else {
		s += fmt.Sprint(m.Addons)
	}
	s += "\n  config (only where unset): "
	if len(m.Config) == 0 {
		s += "none"
	} else {
		keys := make([]string, 0, len(m.Config))
		for k := range m.Config {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		s += fmt.Sprint(keys)
	}
	if m.Lambe != nil {
		s += "\n  lambe: command tracker " + strings.Join(m.Lambe.Command, " ") + " (writes .lambe/config.yaml only if absent)"
	}
	return s
}

// writeLambeConfig writes <cwd>/.lambe/config.yaml pointing lambe's tracker
// at the pack's command, only when no file is there yet. It records the
// path in the receipt so remove takes out only what the pack added.
func writeLambeConfig(lc *LambeConfig, r *Receipt, name string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	path := filepath.Join(cwd, ".lambe", "config.yaml")
	if _, err := os.Stat(path); err == nil {
		r.Skipped = append(r.Skipped, ".lambe/config.yaml (already exists)")
		// Carry the previous receipt's file forward so a re-install does
		// not forget which file the pack created.
		if p, err := receiptPath(name); err == nil {
			if b, err := os.ReadFile(p); err == nil {
				var prev Receipt
				if json.Unmarshal(b, &prev) == nil && prev.LambeFile == path {
					r.LambeFile = path
				}
			}
		}
		return nil
	}
	var b strings.Builder
	// path is .. because lambe resolves a relative tracker path from the
	// directory holding this file (.lambe/), not from the project root.
	b.WriteString("trackers:\n  - name: default\n    type: command\n    path: ..\n    command: [")
	for i, arg := range lc.Command {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(fmt.Sprintf("%q", arg))
	}
	b.WriteString("]\n")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return err
	}
	r.LambeFile = path
	return nil
}

// Install applies m: installs missing add-ons (never overwrites an
// installed one), sets config keys only where unset, writes a receipt.
func Install(ctx context.Context, m Manifest) (Receipt, error) {
	var r Receipt
	r.Name = m.Name
	for _, a := range m.Addons {
		if core.InstalledAddon(a) != "" {
			r.Skipped = append(r.Skipped, a+" (already installed)")
			continue
		}
		if _, err := core.InstallAddon(ctx, a); err != nil {
			return r, fmt.Errorf("pack %s: install %s: %w", m.Name, a, err)
		}
		r.Addons = append(r.Addons, a)
	}
	if len(m.Config) > 0 {
		path, err := core.DefaultConfigPath()
		if err != nil {
			return r, err
		}
		store := core.ConfigStore{Path: path}
		if err := store.Update(func(c *core.Config) error {
			for k, v := range m.Config {
				// Only set where unset: never overwrite user config.
				if cur, err := c.Get(k); err == nil && cur != "" {
					r.Skipped = append(r.Skipped, k+" (already set)")
					continue
				}
				if err := c.Set(k, v); err != nil {
					return fmt.Errorf("pack %s: config %s: %w", m.Name, k, err)
				}
				r.Config = append(r.Config, k)
			}
			return nil
		}); err != nil {
			return r, err
		}
	}
	if m.Lambe != nil && len(m.Lambe.Command) > 0 {
		if err := writeLambeConfig(m.Lambe, &r, m.Name); err != nil {
			return r, err
		}
	}
	p, err := receiptPath(m.Name)
	if err != nil {
		return r, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return r, err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return r, err
	}
	return r, os.WriteFile(p, b, 0o600)
}

// Remove takes out only what the receipt says the pack added.
func Remove(name string) (bool, error) {
	p, err := receiptPath(name)
	if err != nil {
		return false, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	var r Receipt
	if err := json.Unmarshal(b, &r); err != nil {
		return false, err
	}
	for _, a := range r.Addons {
		if _, err := core.RemoveAddon(a); err != nil {
			return false, err
		}
	}
	if len(r.Config) > 0 {
		path, err := core.DefaultConfigPath()
		if err != nil {
			return false, err
		}
		store := core.ConfigStore{Path: path}
		if err := store.Update(func(c *core.Config) error {
			for _, k := range r.Config {
				_ = c.Set(k, "")
			}
			return nil
		}); err != nil {
			return false, err
		}
	}
	if r.LambeFile != "" {
		_ = os.Remove(r.LambeFile)
	}
	return true, os.Remove(p)
}
