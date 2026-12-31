package core

import (
	"os"
	"path/filepath"
	"testing"
)

// A tampered installed add-on (different bytes than its .ok marker) is refused
// by CheckInstalled, and the marker is not rewritten to bless the new bytes.
func TestCheckInstalledRefusesTamperedAddon(t *testing.T) {
	root := t.TempDir()
	t.Setenv(ToolsDirEnv, root)
	src := filepath.Join(root, "src-bd")
	if err := os.WriteFile(src, []byte("#!/bin/sh\necho real\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	dst, err := installFromFile(t.Context(), "bd", src)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckInstalled(dst); err != nil {
		t.Fatalf("fresh install refused: %v", err)
	}
	markerBefore, _ := os.ReadFile(markerOf(dst))
	if err := os.WriteFile(dst, []byte("#!/bin/sh\necho fake\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CheckInstalled(dst); err == nil {
		t.Fatal("tampered installed add-on was accepted")
	}
	markerAfter, _ := os.ReadFile(markerOf(dst))
	if string(markerBefore) != string(markerAfter) {
		t.Fatalf(".ok was rewritten to bless different bytes: %q -> %q", markerBefore, markerAfter)
	}
	if InstalledAddon("bd") != "" {
		t.Fatal("tampered add-on still reported installed")
	}
}

// A symlink or group-writable file at the add-on path is refused, not run.
func TestCheckInstalledRefusesSymlinkAndGroupWritable(t *testing.T) {
	root := t.TempDir()
	t.Setenv(ToolsDirEnv, root)
	src := filepath.Join(root, "src-bd")
	if err := os.WriteFile(src, []byte("#!/bin/sh\necho real\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	dst, err := installFromFile(t.Context(), "bd", src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dst, 0o770); err != nil {
		t.Fatal(err)
	}
	if err := CheckInstalled(dst); err == nil {
		t.Fatal("group-writable add-on was accepted")
	}
	if err := os.Chmod(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(src, dst); err != nil {
		t.Fatal(err)
	}
	if err := CheckInstalled(dst); err == nil {
		t.Fatal("symlinked add-on was accepted")
	}
}
