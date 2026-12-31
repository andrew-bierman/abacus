package core

import (
	"os"
	"path/filepath"
	"testing"
)

// addonStatus is a read: it must report a legacy hash-dir copy without
// writing anything into <ToolsDir>/addons (the real machine's abtop appeared
// there after plain `abacus addon list` runs).
func TestAddonStatusIsReadOnly(t *testing.T) {
	root := t.TempDir()
	t.Setenv(ToolsDirEnv, root)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	t.Setenv("PATH", t.TempDir())
	old := legacyHashLookup
	defer func() { legacyHashLookup = old }()
	dir := filepath.Join(root, "0123456789abcdef")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "bd")
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho legacy\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := fileSHA256(p)
	if err != nil {
		t.Fatal(err)
	}
	legacyHashLookup = func(name, platform string) (string, bool) { return got, true }
	if s := addonStatus("bd"); !s.Installed || s.Source != "addon" || s.Path != p {
		t.Fatalf("legacy status = %+v, want installed from %s", s, p)
	}
	if _, err := os.Stat(filepath.Join(root, "addons", "bd", "bd")); !os.IsNotExist(err) {
		t.Fatalf("addonStatus wrote into addons/: %v", err)
	}
}
