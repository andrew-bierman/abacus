//go:build !unix

package core

import (
	"errors"
	"fmt"
	"os/exec"
)

func setProcessGroup(*exec.Cmd) error {
	return fmt.Errorf("guarded subprocess launch requires process-group containment and cancellation, which are unavailable on this build: %w", errors.ErrUnsupported)
}
