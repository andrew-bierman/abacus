package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAddonStatusReportsOverrideAndPATH(t *testing.T) {
	root := t.TempDir()
	t.Setenv(ToolsDirEnv, root)
	// Isolate from the real home config and PATH.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	tool := filepath.Join(root, "my-bd")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ABACUS_BD_BIN", tool)
	if s := addonStatus("bd"); !s.Installed || s.Source != "override" || s.Path != tool {
		t.Fatalf("override status = %+v", s)
	}
	t.Setenv("ABACUS_BD_BIN", "")
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "lambe"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	if s := addonStatus("lambe"); !s.Installed || s.Source != "PATH" {
		t.Fatalf("PATH status = %+v", s)
	}
	t.Setenv("PATH", t.TempDir())
	if s := addonStatus("lambe"); s.Installed || s.Source != "" {
		t.Fatalf("absent status = %+v", s)
	}
}
