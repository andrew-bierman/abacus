//go:build !unix

package core

import (
	"context"
	"os"
	"time"
)

func tryFlock(string, bool) (*os.File, bool, error) {
	return nil, false, errEmbeddedCoordinationUnsupported
}

func closeLock(*os.File) {}

func lockWait(context.Context, string, time.Duration) (func(), error) {
	return nil, errEmbeddedCoordinationUnsupported
}

func holdInUse(string, func() error) error { return errEmbeddedCoordinationUnsupported }

// Extraction is unavailable in this build. Callers still observe cancellation from their parent.
func interruptContext(p context.Context) (context.Context, func()) { return p, func() {} }
