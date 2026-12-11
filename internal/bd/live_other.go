//go:build !unix

package bd

import "os"

func openLiveState(string) (*os.File, error) { return nil, errGuardedLiveRead }

func isSymlinkRefusal(error) bool { return false }
