package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A legacy copy under <ToolsDir>/<hash>/<name> (the old embedded layout) is reused
// instead of downloaded, when its bytes hash to the compiled-in extracted-binary hash.
func TestReuseLegacyCopy(t *testing.T) {
	root := t.TempDir()
	t.Setenv(ToolsDirEnv, root)
	// Pin the expected hash to this file's own bytes for the test.
	old := legacyHashLookup
	legacyHashLookup = func(name, platform string) (string, bool) {
		return mustHash(filepath.Join(root, "0123456789abcdef", "bd")), true
	}
	defer func() { legacyHashLookup = old }()
	dir := filepath.Join(root, "0123456789abcdef")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "bd")
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho legacy bd\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(markerOf(p), []byte("v1 "+mustHash(p)+" "+itoa(fi.Size())+" "+itoa(fi.ModTime().UnixNano())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := reuseLegacyCopy(context.Background(), "bd")
	if err != nil || got == "" {
		t.Fatalf("reuseLegacyCopy = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "addons", "bd", "bd")); err != nil {
		t.Fatalf("legacy copy not installed as an add-on: %v", err)
	}
	// A tampered file (different bytes than the marker) is refused, not
	// re-blessed: the marker is never rewritten over different bytes.
	if err := os.WriteFile(p, []byte("tampered"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := reuseLegacyCopy(context.Background(), "bd"); got != "" || err != nil {
		t.Fatalf("tampered legacy copy was reused: %q, %v", got, err)
	}
}
