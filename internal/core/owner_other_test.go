//go:build !unix

package core

import (
	"os"
	"path/filepath"
	"testing"
)

// On builds without the Unix ownership check, ownerUID must report unknown ownership so
// callers fail closed instead of treating a sidecar or directory as owned by the current user.
func TestNonUnixOwnerUIDReportsUnknown(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "fixture-tool")
	if err := os.WriteFile(file, []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	fileInfo, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		info os.FileInfo
	}{
		{"directory", dirInfo},
		{"file", fileInfo},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if uid, ok := ownerUID(tt.info); uid != 0 || ok {
				t.Fatalf("ownerUID = (%d, %t), want (0, false)", uid, ok)
			}
			why, ok := ownerOK(tt.info)
			if ok || why != "ownership cannot be verified on this build" {
				t.Fatalf("ownerOK = (%q, %t), want refusal naming this build", why, ok)
			}
		})
	}
}

// A private-looking sidecar must still be refused when this build cannot verify ownership.
func TestNonUnixSafeToolRefusesUnverifiableOwnership(t *testing.T) {
	dir := t.TempDir()
	const tool = "fixture-tool"
	if err := os.WriteFile(filepath.Join(dir, tool), []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}

	if got, why := safeTool(dir, tool); got != "" || why != "ownership cannot be verified on this build" {
		t.Fatalf("safeTool = (%q, %q), want refusal naming this build", got, why)
	}
	if why := safeDir(dir); why != "its directory: ownership cannot be verified on this build" {
		t.Fatalf("safeDir = %q, want refusal naming this build", why)
	}
}
