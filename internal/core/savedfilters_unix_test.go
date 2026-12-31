//go:build unix

package core_test

import (
	"syscall"
	"errors"
	"os"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestSavedFiltersStartupRespectsTheConfigLock(t *testing.T) {
	f, path := filtersAt(t)
	if err := f.Save("one", "label:ui"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lock := flockExclusive(t, path+".lock")
	if err := f.SetStartup("one", true); !errors.Is(err, core.ErrFiltersBusy) {
		t.Fatalf("set while locked = %v, want ErrFiltersBusy", err)
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
		t.Fatalf("busy mutation changed the file: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.SetStartup("one", true); err != nil {
		t.Fatal(err)
	}
	assertSavedStartup(t, f, "one", "label:ui")
}

// flockExclusive takes an exclusive flock on path and returns the open file.
func flockExclusive(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	return f
}
