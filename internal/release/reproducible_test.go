package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Packaging twice at the same SOURCE_DATE_EPOCH gives byte-identical archives: the epoch,
// not the clock, sets every mtime.
func TestPackagedArchiveDoesNotDependOnTheClock(t *testing.T) {
	t.Parallel()
	var first string
	for i := 0; i < 2; i++ {
		out := t.TempDir()
		if _, err := packageRelease(t, out, "--platforms", "linux-amd64"); err != nil {
			t.Fatalf("%v", err)
		}
		b, err := os.ReadFile(filepath.Join(out, "SHA256SUMS"))
		must(t, err)
		if first == "" {
			first = string(b)
		} else if string(b) != first {
			t.Fatalf("two builds of the same source differ:\n%s\n%s", first, b)
		}
	}
	// A malformed epoch is refused.
	cmd := exec.Command("bash", filepath.Join(scriptsDir(t), "package-release.sh"), "0.0.1", "--out", t.TempDir(), "--platforms", "linux-amd64")
	cmd.Env = append(os.Environ(), "SOURCE_DATE_EPOCH=yesterday")
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "SOURCE_DATE_EPOCH must be seconds") {
		t.Errorf("%v\n%s", err, out)
	}
}
