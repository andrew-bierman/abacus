//go:build !unix

package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPlatformSafeguardFallbackLocksRefuse(t *testing.T) {
	if UnixSafeguardsAvailable {
		t.Fatal("the fallback build reports Unix safeguards as available")
	}
	parent := filepath.Join(t.TempDir(), "missing")
	path := filepath.Join(parent, "config.json")
	for _, tc := range []struct {
		name string
		lock func() (func(), error)
	}{
		{"config", func() (func(), error) { return lockConfig(path) }},
		{"bounded config", func() (func(), error) { return lockWithin(path, time.Second) }},
		{"workspace", func() (func(), error) { return lockWorkspace(parent) }},
		{"tree", func() (func(), error) { return lockTree(path, time.Second) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unlock, err := tc.lock()
			if unlock != nil || !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), "locking") {
				t.Fatalf("lock returned unlock=%t, err=%v", unlock != nil, err)
			}
		})
	}
	if _, err := os.Lstat(parent); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lock changed the missing parent: %v", err)
	}
}
