//go:build !linux && !darwin

package agents

// environOf is not read on this system.
func environOf(int) []byte { return nil }
