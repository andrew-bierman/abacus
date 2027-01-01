package agents

import (
	"io"
	"os"
	"strconv"
)

// environOf is a process's environment; one that cannot be inspected (another user's) has none.
func environOf(pid int) []byte {
	f, err := os.Open("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxEnviron))
	if err != nil {
		return nil
	}
	return b
}
