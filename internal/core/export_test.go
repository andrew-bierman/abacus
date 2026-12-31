package core

import (
	"path/filepath"
	"time"
)

// SnippetAround exposes the excerpt function to the external tests.
var SnippetAround = snippetAround

// SetLockTimeoutForTest shortens how long an install waits for another abacus.
func SetLockTimeoutForTest(d time.Duration) (restore func()) {
	o := lockTimeout
	lockTimeout = d
	return func() { lockTimeout = o }
}

// LockAcquisitions is how many times an extraction lock was taken so far.
func LockAcquisitions() int { return int(lockAcquisitions.Load()) }

// LockPath is the add-on install lock file under root.
func LockPath(root string) string { return filepath.Join(root, "addons.lock") }
