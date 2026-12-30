//go:build !linux && !darwin

package agents

// rexBlock is not read on this system.
func rexBlock(int) string { return "" }
