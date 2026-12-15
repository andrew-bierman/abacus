//go:build unix

package core

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSavedFiltersLockContentionKeepsFile(t *testing.T) {
	f := SavedFilters{Path: filepath.Join(t.TempDir(), "saved-filters.json")}
	if err := f.Save("default", "status:open"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(f.Path)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := lockConfig(f.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err := f.TogglePin("default"); !errors.Is(err, ErrFiltersBusy) {
		t.Fatalf("toggle while locked = %v, want %v", err, ErrFiltersBusy)
	}
	after, err := os.ReadFile(f.Path)
	if err != nil || string(before) != string(after) {
		t.Fatalf("locked mutation changed the file: %q, %v", after, err)
	}
}
