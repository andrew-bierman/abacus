//go:build linux || darwin

package agents

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// The reader against a real child process of this test, which is the only process it looks at. The
// child is this test binary: macOS does not show the environment of its own system binaries.
func TestRexBlockReadsAChildProcess(t *testing.T) {
	if os.Getenv("ABACUS_TEST_SLEEP") == "1" {
		time.Sleep(30 * time.Second)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRexBlockReadsAChildProcess$")
	cmd.Env = append(os.Environ(), "ABACUS_TEST_SLEEP=1", "REX_BLOCK="+testBlock)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	var got string
	for i := 0; i < 100 && got == ""; i++ {
		if got = rexBlockOf(environOf(cmd.Process.Pid)); got == "" {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if got != testBlock {
		t.Fatalf("got %q", got)
	}
}
