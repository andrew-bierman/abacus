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

// #11: addonStatus must not call a bad installed file "installed" (the
// InstalledAddon check behind it refuses symlinks and group-writable files),
// and a verified sidecar copy must be reported as source "sidecar".
func TestAddonStatusRefusesBadInstalledFileAndReportsSidecar(t *testing.T) {
	root := t.TempDir()
	t.Setenv(ToolsDirEnv, root)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	t.Setenv("PATH", t.TempDir())
	dst, err := InstallTestAddon("bd", "#!/bin/sh\necho real\n")
	if err != nil {
		t.Fatal(err)
	}
	if s := addonStatus("bd"); !s.Installed || s.Source != "addon" || s.Path != dst {
		t.Fatalf("good installed status = %+v", s)
	}
	if err := os.Chmod(dst, 0o770); err != nil {
		t.Fatal(err)
	}
	if s := addonStatus("bd"); s.Installed || s.Source != "" {
		t.Fatalf("group-writable installed file reported as installed: %+v", s)
	}
	if err := os.Chmod(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, "real-bd")
	if err := os.WriteFile(src, []byte("#!/bin/sh\necho real\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(src, dst); err != nil {
		t.Fatal(err)
	}
	if s := addonStatus("bd"); s.Installed || s.Source != "" {
		t.Fatalf("symlinked installed file reported as installed: %+v", s)
	}
	// Sidecar: a verified copy next to the executable, PATH empty.
	side := t.TempDir()
	if err := os.WriteFile(filepath.Join(side, "lambe"), []byte("#!/bin/sh\necho lambe\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	old := SidecarDirs
	SidecarDirs = func() []string { return []string{side} }
	t.Cleanup(func() { SidecarDirs = old })
	if s := addonStatus("lambe"); !s.Installed || s.Source != "sidecar" {
		t.Fatalf("sidecar status = %+v", s)
	}
}
