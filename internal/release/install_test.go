package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeExe(t *testing.T, path, body string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(body), 0o755))
}

func runInstall(t *testing.T, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", append([]string{filepath.Join(scriptsDir(t), "install.sh")}, args...)...)
	cmd.Env = append([]string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin"}, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// A Homebrew-managed abacus stops the installer before any download, unless --force.
func TestInstallRefusesWhenHomebrewManagesAbacus(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	prefix := filepath.Join(root, "brew")
	must(t, os.MkdirAll(filepath.Join(prefix, "Cellar", "abacus", "0.18.0"), 0o755))
	writeExe(t, filepath.Join(root, "bin", "brew"), "#!/bin/sh\necho "+prefix+"\n")
	path := "PATH=" + filepath.Join(root, "bin") + ":/usr/bin:/bin"
	out, err := runInstall(t, []string{path})
	if err == nil || !strings.Contains(out, "brew upgrade abacus") || !strings.Contains(out, "--force") {
		t.Fatalf("want a refusal pointing at brew upgrade and --force: err=%v\n%s", err, out)
	}
	if strings.Contains(out, "Downloading") {
		t.Fatalf("must stop before downloading:\n%s", out)
	}
}

func TestInstallRejectsUnknownOption(t *testing.T) {
	t.Parallel()
	if out, err := runInstall(t, nil, "--nope"); err == nil || !strings.Contains(out, "unknown option") {
		t.Fatalf("err=%v\n%s", err, out)
	}
}

// The end-of-install warning names every other abacus on PATH and stays silent for the installed one.
func TestInstallWarnsAboutOtherAbacusOnPath(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	target := filepath.Join(root, "local", "abacus")
	other := filepath.Join(root, "brewbin", "abacus")
	writeExe(t, target, "#!/bin/sh\n")
	writeExe(t, other, "#!/bin/sh\n")
	link := filepath.Join(root, "alias", "abacus") // a symlink to the target is not a second copy
	must(t, os.MkdirAll(filepath.Dir(link), 0o755))
	must(t, os.Symlink(target, link))
	run := func(path string) string {
		cmd := exec.Command("bash", "-c", `source "$1" && warn_duplicates "$2"`, "x", filepath.Join(scriptsDir(t), "install.sh"), target)
		cmd.Env = []string{"ABACUS_INSTALL_SOURCE_ONLY=1", "PATH=" + path}
		out, err := cmd.CombinedOutput()
		must(t, err)
		return string(out)
	}
	got := run(strings.Join([]string{filepath.Dir(link), filepath.Dir(target), filepath.Dir(other), "/usr/bin", "/bin"}, ":"))
	if !strings.Contains(got, other) || strings.Contains(got, link) || strings.Count(got, root) < 1 {
		t.Fatalf("want a warning naming only %s:\n%s", other, got)
	}
	if got := run(filepath.Dir(target) + ":/usr/bin:/bin"); got != "" {
		t.Fatalf("one install must be silent:\n%s", got)
	}
}
