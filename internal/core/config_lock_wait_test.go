//go:build unix

package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Another process that holds the settings lock and never lets go must not hold this one for ever.
func TestAStuckSettingsLockIsGivenUp(t *testing.T) {
	old := configLockWait
	configLockWait = 50 * time.Millisecond
	t.Cleanup(func() { configLockWait = old })
	st := ConfigStore{Path: filepath.Join(t.TempDir(), "config.json")}
	unlock, err := lockWithin(st.Path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	set := func(c *Config) error { return c.Set("actor", "mei") }
	if err := st.Update(set); err == nil || !strings.Contains(err.Error(), "nothing was written") {
		t.Fatalf("while it is held: %v", err)
	}
	if _, err := os.Stat(st.Path); err == nil {
		t.Error("the file was written without the lock")
	}
	unlock()
	if err := st.Update(set); err != nil {
		t.Fatalf("once it is free: %v", err)
	}
}
