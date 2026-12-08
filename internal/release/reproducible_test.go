package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func checkReproducible(r *rig) (string, error) {
	cmd := exec.Command("bash", filepath.Join(scriptsDir(r.t), "check-reproducible.sh"), "0.0.1", r.out, "linux-amd64")
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// The same source and pins give the same archive when built again from an export of HEAD in another directory, and a
// different archive is reported with both hashes. (The export is of the committed tree.)
func TestCheckReproducibleRebuildsFromAnotherDirectory(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	if err := exec.Command("git", "-C", "../..", "rev-parse", "--verify", "HEAD").Run(); err != nil {
		t.Skip("not a git checkout")
	}
	r := newRig(t, nil)
	if out, err := r.pkg("--platforms", "linux-amd64"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := checkReproducible(r); err != nil || !strings.Contains(out, "reproducible: abacus_0.0.1_linux_amd64.tar.gz") {
		t.Fatalf("a fresh build must reproduce: %v\n%s", err, out)
	}
	f, err := os.OpenFile(filepath.Join(r.out, "abacus_0.0.1_linux_amd64.tar.gz"), os.O_APPEND|os.O_WRONLY, 0)
	must(t, err)
	_, _ = f.WriteString("x")
	must(t, f.Close())
	out, err := checkReproducible(r)
	if err == nil || !strings.Contains(out, "NOT reproducible") {
		t.Fatalf("a different archive must fail: %v\n%s", err, out)
	}
}

// Packaging twice at different times gives byte-identical archives: SOURCE_DATE_EPOCH, not the clock, sets every mtime.
func TestPackagedArchiveDoesNotDependOnTheClock(t *testing.T) {
	sums := map[string]string{}
	for _, epoch := range []string{"1700000000", "1700000000"} {
		r := newRig(t, nil)
		r.env = append(r.env, "SOURCE_DATE_EPOCH="+epoch)
		if out, err := r.pkg("--platforms", "linux-amd64"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		b, err := os.ReadFile(filepath.Join(r.out, "SHA256SUMS"))
		must(t, err)
		sums[string(b)] = epoch
	}
	if len(sums) != 1 {
		t.Fatalf("two builds of the same source differ: %v", sums)
	}
	r := newRig(t, nil)
	r.env = append(r.env, "SOURCE_DATE_EPOCH=1700000001")
	if out, err := r.pkg("--platforms", "linux-amd64"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, _ := os.ReadFile(filepath.Join(r.out, "SHA256SUMS"))
	if _, same := sums[string(b)]; same {
		t.Error("a different SOURCE_DATE_EPOCH must change the archive (it sets the entry times)")
	}
	// A malformed epoch is refused.
	r = newRig(t, nil)
	r.env = append(r.env, "SOURCE_DATE_EPOCH=yesterday")
	if out, err := r.pkg("--platforms", "linux-amd64"); err == nil || !strings.Contains(out, "SOURCE_DATE_EPOCH must be seconds") {
		t.Errorf("%v\n%s", err, out)
	}
}
