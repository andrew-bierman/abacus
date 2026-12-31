// Package packs implements declarative packs: a manifest of pinned,
// checksum-verified add-ons plus config. Install never executes scripts,
// never overwrites user config or installed tools, and records a receipt
// so remove takes out only what the pack added.
package packs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
	Command []string `json:"command"` // argv for the tracker executable
}

// Receipt records what an install added, for remove.
type Receipt struct {
	Name         string            `json:"name"`
	Addons       []string          `json:"addons,omitempty"`
	Config       []string          `json:"config,omitempty"`        // keys this pack set (only unset ones)
	ConfigValues map[string]string `json:"config_values,omitempty"` // key -> value this pack set, so remove only clears unchanged keys
	Skipped      []string          `json:"skipped,omitempty"`
	LambeFile    string            `json:"lambe_file,omitempty"`   // .lambe/config.yaml this pack created (only if absent)
	LambeSHA256  string            `json:"lambe_sha256,omitempty"` // hash of the content this pack wrote, so remove only deletes it unchanged
}

// validPackName is the only shape a pack name may take: a single safe
// basename, so a name can never escape its directory via ".." or "/".
var packNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func validPackName(name string) bool { return packNameRE.MatchString(name) }

// installAddon / installedAddon are the add-on edges; tests stub them.
var (
	installAddon   = core.InstallAddon
	installedAddon = core.InstalledAddon
)

func Dir() (string, error) {
	root, err := core.ToolsDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "packs"), nil
}

func receiptPath(name string) (string, error) {
	if !validPackName(name) {
		return "", fmt.Errorf("invalid pack name %q", name)
	}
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
	if !validPackName(name) {
		return m, fmt.Errorf("invalid pack name %q", name)
	}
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
	if !validPackName(m.Name) {
		return m, fmt.Errorf("pack %s: invalid manifest name %q", name, m.Name)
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
		// Carry the previous receipt's file and hash forward so a re-install
		// does not forget which file the pack created.
		if p, err := receiptPath(name); err == nil {
			if b, err := os.ReadFile(p); err == nil {
				var prev Receipt
				if json.Unmarshal(b, &prev) == nil && prev.LambeFile == path {
					r.LambeFile = path
					r.LambeSHA256 = prev.LambeSHA256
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
	sum := sha256.Sum256([]byte(b.String()))
	r.LambeFile = path
	r.LambeSHA256 = hex.EncodeToString(sum[:])
	return nil
}

// writeReceipt persists r, so a failed install still leaves a receipt
// recording what was already added and remove can take it out.
func writeReceipt(r Receipt) error {
	p, err := receiptPath(r.Name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o600)
}

// Install applies m: installs missing add-ons (never overwrites an
// installed one), sets config keys only where unset, writes a receipt.
// The receipt is written after each stage, so a failure part-way leaves
// a receipt for what already landed.
func Install(ctx context.Context, m Manifest) (Receipt, error) {
	if !validPackName(m.Name) {
		return Receipt{}, fmt.Errorf("invalid pack name %q", m.Name)
	}
	var r Receipt
	r.Name = m.Name
	for _, a := range m.Addons {
		if installedAddon(a) != "" {
			r.Skipped = append(r.Skipped, a+" (already installed)")
			continue
		}
		if _, err := installAddon(ctx, a); err != nil {
			_ = writeReceipt(r)
			return r, fmt.Errorf("pack %s: install %s: %w", m.Name, a, err)
		}
		r.Addons = append(r.Addons, a)
		_ = writeReceipt(r) // partial install: record this add-on now
	}
	if len(m.Config) > 0 {
		path, err := core.DefaultConfigPath()
		if err != nil {
			_ = writeReceipt(r)
			return r, err
		}
		store := core.ConfigStore{Path: path}
		// Collect inside Update, commit to r only on success: Update
		// writes nothing when its callback fails.
		var setKeys []string
		values := map[string]string{}
		var skipped []string
		keys := make([]string, 0, len(m.Config))
		for k := range m.Config {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if err := store.Update(func(c *core.Config) error {
			for _, k := range keys {
				v := m.Config[k]
				// Only set where unset: never overwrite user config.
				if cur, err := c.Get(k); err == nil && cur != "" {
					skipped = append(skipped, k+" (already set)")
					continue
				}
				if err := c.Set(k, v); err != nil {
					return fmt.Errorf("pack %s: config %s: %w", m.Name, k, err)
				}
				setKeys = append(setKeys, k)
				values[k] = v
			}
			return nil
		}); err != nil {
			_ = writeReceipt(r)
			return r, err
		}
		r.Config = setKeys
		if len(values) > 0 {
			r.ConfigValues = values
		}
		r.Skipped = append(r.Skipped, skipped...)
		_ = writeReceipt(r)
	}
	if m.Lambe != nil && len(m.Lambe.Command) > 0 {
		if err := writeLambeConfig(m.Lambe, &r, m.Name); err != nil {
			_ = writeReceipt(r)
			return r, err
		}
	}
	return r, writeReceipt(r)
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
				want, ok := r.ConfigValues[k]
				if !ok {
					continue // pre-hash receipt: cannot prove the value is unchanged, leave it
				}
				if cur, err := c.Get(k); err == nil && cur == want {
					_ = c.Set(k, "")
				}
			}
			return nil
		}); err != nil {
			return false, err
		}
	}
	if r.LambeFile != "" && r.LambeSHA256 != "" {
		// Only delete the file the pack wrote, and only if unchanged.
		if data, err := os.ReadFile(r.LambeFile); err == nil {
			sum := sha256.Sum256(data)
			if hex.EncodeToString(sum[:]) == r.LambeSHA256 {
				_ = os.Remove(r.LambeFile)
			}
		}
	}
	return true, os.Remove(p)
}
