//go:build !unix

package core

func lockWorkspace(string) (func(), error) { return nil, errWorkspaceLockUnsupported }
