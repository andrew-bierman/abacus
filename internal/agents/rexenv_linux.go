package agents

import (
	"io"
	"os"
	"strconv"
)

// rexBlock reads REX_BLOCK of a process; one that cannot be inspected (another user's) has none.
func rexBlock(pid int) string {
	f, err := os.Open("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxEnviron))
	if err != nil {
		return ""
	}
	return rexBlockOf(b)
}
