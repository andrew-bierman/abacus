//go:build !windows

package repoaudit

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestHostileFIFOIsNotOpened(t *testing.T) {
	dir := goodRepo(t)
	p := filepath.Join(dir, "AGENTS.md")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(p, 0o644); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	r := auditAt(t, dir)
	if rr := row(t, r, "contract-files"); rr.Status != StatusFail || !strings.Contains(rr.Detail, "regular file") {
		t.Fatalf("fifo contract-files=%+v", rr)
	}
}
