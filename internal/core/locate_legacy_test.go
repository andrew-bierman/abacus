package core

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A legacy copy under <ToolsDir>/<hash>/<name> whose bytes hash to the
// compiled-in extracted pin is reported on resolution, with no network
// and no write: detection is a read, so the copy stays in its hash dir
// until an explicit install adopts it.
func TestLocateReportsLegacyCopyWithMatchingHash(t *testing.T) {
	root := t.TempDir()
	t.Setenv(ToolsDirEnv, root)
	SidecarDirs = func() []string { return []string{filepath.Join(root, "empty")} }
	t.Cleanup(func() { SidecarDirs = func() []string { return nil } })
	dir := filepath.Join(root, "0123456789abcdef")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "bd")
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho legacy bd\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	old := legacyHashLookup
	legacyHashLookup = func(name, platform string) (string, bool) {
		return mustHash(p), true
	}
	defer func() { legacyHashLookup = old }()

	f, detail := LocateFound("bd", "", func(string) (string, error) { return "", errors.New("no") })
	if detail != "" || f.Bin != p || f.Src != SourceAddon {
		t.Fatalf("LocateFound = %+v, %q; want legacy copy %s", f, detail, p)
	}
	if _, err := os.Stat(filepath.Join(root, "addons", "bd", "bd")); !os.IsNotExist(err) {
		t.Fatalf("LocateFound wrote into addons/: %v", err)
	}
}

// A legacy copy whose bytes do not hash to the compiled-in pin is ignored.
func TestLocateIgnoresLegacyCopyWithWrongHash(t *testing.T) {
	root := t.TempDir()
	t.Setenv(ToolsDirEnv, root)
	SidecarDirs = func() []string { return []string{filepath.Join(root, "empty")} }
	t.Cleanup(func() { SidecarDirs = func() []string { return nil } })
	dir := filepath.Join(root, "0123456789abcdef")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bd"), []byte("#!/bin/sh\necho fake\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	old := legacyHashLookup
	legacyHashLookup = func(name, platform string) (string, bool) {
		return "0000000000000000000000000000000000000000000000000000000000000000", true
	}
	defer func() { legacyHashLookup = old }()

	f, detail := LocateFound("bd", "", func(string) (string, error) { return "", errors.New("no") })
	if f.Bin != "" || detail == "" {
		t.Fatalf("LocateFound = %+v, %q; want absent", f, detail)
	}
	if _, err := os.Stat(filepath.Join(root, "addons", "bd", "bd")); !os.IsNotExist(err) {
		t.Fatalf("wrong-hash legacy copy was installed: %v", err)
	}
}
