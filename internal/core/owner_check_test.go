package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmbeddedOwnershipRejectsUnknownOwnership(t *testing.T) {
	t.Setenv(ToolsDirEnv, "")

	dir := t.TempDir()
	file := filepath.Join(dir, "tool")
	if err := os.WriteFile(file, []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "tools")

	stubOwner := func(t *testing.T, uid int, ok bool) {
		t.Helper()
		old := sidecarOwnerUID
		t.Cleanup(func() { sidecarOwnerUID = old })
		sidecarOwnerUID = func(os.FileInfo) (int, bool) {
			return uid, ok
		}
	}

	t.Run("isMine rejects unknown ownership", func(t *testing.T) {
		stubOwner(t, 0, false)
		if isMine(fi) {
			t.Fatal("isMine = true for unknown ownership, want false")
		}
	})

	t.Run("isMine accepts current user", func(t *testing.T) {
		stubOwner(t, currentUID(), true)
		if !isMine(fi) {
			t.Fatal("isMine = false for current user, want true")
		}
	})

	t.Run("checkAncestors rejects unknown ownership", func(t *testing.T) {
		stubOwner(t, 0, false)
		err := checkAncestors(root)
		if err == nil {
			t.Fatal("checkAncestors = nil for unknown ownership, want error")
		}
		if !strings.Contains(err.Error(), "ownership cannot be verified") {
			t.Fatalf("checkAncestors error = %q, want mention of ownership cannot be verified", err.Error())
		}
	})

	t.Run("checkAncestors accepts current user", func(t *testing.T) {
		stubOwner(t, currentUID(), true)
		if err := checkAncestors(root); err != nil {
			t.Fatalf("checkAncestors = %v, want nil", err)
		}
	})

	t.Run("checkAncestors accepts root", func(t *testing.T) {
		stubOwner(t, 0, true)
		if err := checkAncestors(root); err != nil {
			t.Fatalf("checkAncestors = %v, want nil", err)
		}
	})
}
