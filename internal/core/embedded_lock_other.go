//go:build !unix

package core

import (
	"context"
	"os"
	"time"
)

func tryFlock(path string, exclusive bool) (*os.File, bool, error) { return nil, true, nil }
func closeLock(*os.File)                                           {}

// shortcut: on Windows there is no cross-process lock, so two abacus starts may both unpack (the atomic rename keeps it safe); add one if Windows becomes a target.
func lockWait(context.Context, string, time.Duration) (func(), error) { return func() {}, nil }
func holdInUse(string)                                                {}
func interruptContext(p context.Context) (context.Context, func())    { return p, func() {} }
