//go:build !unix

package core

import "time"

func lockConfig(string) (func(), error) { return nil, errConfigLockUnsupported }

func lockWithin(string, time.Duration) (func(), error) { return nil, errConfigLockUnsupported }
