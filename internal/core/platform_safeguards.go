package core

import (
	"errors"
	"fmt"
)

const directoryTrustUnavailable = "ownership and directory permissions cannot be verified on this build"

var (
	errConfigLockUnsupported    = fmt.Errorf("configuration and state file locking is unavailable on this build: %w", errors.ErrUnsupported)
	errWorkspaceLockUnsupported = fmt.Errorf("workspace repair locking is unavailable on this build: %w", errors.ErrUnsupported)
	errTreeLockUnsupported      = fmt.Errorf("tree state locking is unavailable on this build: %w", errors.ErrUnsupported)
)
