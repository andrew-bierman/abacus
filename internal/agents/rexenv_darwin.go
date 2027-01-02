package agents

import "golang.org/x/sys/unix"

// environOf is a process's environment; one that cannot be inspected (another user's) has none.
func environOf(pid int) []byte {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) > maxEnviron {
		return nil
	}
	return procargsEnviron(b)
}
