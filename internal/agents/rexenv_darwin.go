package agents

import "golang.org/x/sys/unix"

// rexBlock reads REX_BLOCK of a process; one that cannot be inspected (another user's) has none.
func rexBlock(pid int) string {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) > maxEnviron {
		return ""
	}
	return rexBlockOf(procargsEnviron(b))
}
