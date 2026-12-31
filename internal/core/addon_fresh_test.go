package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// installFromFile into a brand-new ToolsDir (no addons/ yet) must create
// <ToolsDir>/addons/<name> itself, not fail with "no such file or directory".
func TestInstallFromFileCreatesAddonsDirOnFreshToolsDir(t *testing.T) {
	root := t.TempDir()
	t.Setenv(ToolsDirEnv, root)
	src := filepath.Join(root, "src-bd")
	if err := os.WriteFile(src, []byte("#!/bin/sh\necho hi\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	dst, err := installFromFile(context.Background(), "bd", src)
	if err != nil {
		t.Fatalf("installFromFile on fresh ToolsDir: %v", err)
	}
	if dst != filepath.Join(root, "addons", "bd", "bd") {
		t.Fatalf("dst = %q", dst)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("installed file missing: %v", err)
	}
}

// A legacy copy whose bytes do not match the compiled-in extracted-binary hash
// must be ignored, not installed.
func TestReuseLegacyCopyRejectsWrongHash(t *testing.T) {
	root := t.TempDir()
	t.Setenv(ToolsDirEnv, root)
	dir := filepath.Join(root, "0123456789abcdef")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "bd")
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho FAKE_LEGACY_BD\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := reuseLegacyCopy(context.Background(), "bd")
	if err != nil {
		t.Fatalf("reuseLegacyCopy: %v", err)
	}
	if got != "" {
		t.Fatalf("legacy copy with wrong hash was reused: %q", got)
	}
	if _, err := os.Stat(filepath.Join(root, "addons", "bd", "bd")); !os.IsNotExist(err) {
		t.Fatalf("wrong-hash legacy copy was installed: %v", err)
	}
}
