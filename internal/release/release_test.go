package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

type member struct {
	name, body, link string
	typ              byte
}

func tarGz(t *testing.T, members ...member) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, m := range members {
		typ := m.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		h := &tar.Header{Name: m.name, Typeflag: typ, Mode: 0o755, Size: int64(len(m.body)), Linkname: m.link}
		if typ != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			if _, err := tw.Write([]byte(m.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func scriptsDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.Abs("../../scripts")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// packageRelease runs scripts/package-release.sh with a prebuilt binary, so the test
// needs no network and no tool downloads: the archive is abacus, LICENSE and the notices.
func packageRelease(t *testing.T, out string, extra ...string) (string, error) {
	t.Helper()
	prebuilt := filepath.Join(t.TempDir(), "abacus-prebuilt")
	must(t, os.WriteFile(prebuilt, []byte("fake abacus binary"), 0o755))
	cmd := exec.Command("bash", append([]string{filepath.Join(scriptsDir(t), "package-release.sh"), "0.0.1", "--out", out}, extra...)...)
	cmd.Env = append(os.Environ(), "ABACUS_PACKAGE_PREBUILT_BIN="+prebuilt, "SOURCE_DATE_EPOCH=1700000000")
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	return buf.String(), err
}

func TestPackageUntouchedArchivePasses(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	if _, err := packageRelease(t, out, "--platforms", "linux-amd64"); err != nil {
		t.Fatalf("%v", err)
	}
	ents, err := os.ReadDir(out)
	must(t, err)
	var files []string
	for _, e := range ents {
		files = append(files, e.Name())
	}
	sort.Strings(files)
	if strings.Join(files, " ") != "SHA256SUMS abacus_0.0.1_linux_amd64.tar.gz" {
		t.Fatalf("out: %s", files)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "SHA256SUMS")); !strings.Contains(string(b), "abacus_0.0.1_linux_amd64.tar.gz") {
		t.Fatalf("SHA256SUMS: %q", b)
	}
	dir := t.TempDir()
	must(t, exec.Command("tar", "-xzf", filepath.Join(out, "abacus_0.0.1_linux_amd64.tar.gz"), "-C", dir).Run())
	base := filepath.Join(dir, "abacus_0.0.1_linux_amd64")
	if b, _ := os.ReadFile(filepath.Join(base, "LICENSE")); len(b) == 0 {
		t.Fatal("LICENSE missing from the archive")
	}
	listing, err := exec.Command("tar", "-tzf", filepath.Join(out, "abacus_0.0.1_linux_amd64.tar.gz")).Output()
	must(t, err)
	var members []string
	for _, l := range strings.Split(strings.TrimSpace(string(listing)), "\n") {
		if !strings.HasSuffix(l, "/") {
			members = append(members, strings.TrimPrefix(l, "abacus_0.0.1_linux_amd64/"))
		}
	}
	sort.Strings(members)
	if got := strings.Join(members, " "); got != "LICENSE THIRD_PARTY_NOTICES.md abacus" {
		t.Fatalf("archive files: %s", got)
	}
	notices, err := os.ReadFile(filepath.Join(base, "THIRD_PARTY_NOTICES.md"))
	must(t, err)
	for module := range licenseGateLinkedFor(t, "linux", "amd64") {
		if !strings.Contains(string(notices), "\n## "+module+" ") {
			t.Errorf("notices lack linked module %s", module)
		}
	}
	if !strings.Contains(string(notices), "\n## Go standard library and runtime\n") {
		t.Error("notices lack the Go standard library")
	}

	// The Linux packager must accept exactly what package-release.sh writes.
	if runtime.GOOS == "linux" {
		stage := exec.Command("bash", "-c", `set -eu; source "$1"; archive_root=abacus_0.0.1_linux_amd64; stage_linux_archive "$2" "$3"`,
			"bash", filepath.Join(scriptsDir(t), "package-linux-release.sh"),
			filepath.Join(out, "abacus_0.0.1_linux_amd64.tar.gz"), filepath.Join(t.TempDir(), "payload"))
		if b, err := stage.CombinedOutput(); err != nil {
			t.Errorf("package-linux-release.sh refuses the release archive: %v\n%s", err, b)
		}
	}
	fi, _ := os.Stat(filepath.Join(base, "abacus"))
	if fi.Mode().Perm() != 0o755 {
		t.Fatalf("abacus mode %v", fi.Mode().Perm())
	}
}

func TestPackageIsAllOrNothingAcrossPlatforms(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	// A bad platform name fails the whole run and leaves no partial output.
	if _, err := packageRelease(t, out, "--platforms", "linux-amd64 bogus"); err == nil {
		t.Fatal("a bad platform must fail")
	}
	ents, _ := os.ReadDir(out)
	if len(ents) != 0 {
		t.Fatalf("partial output left behind: %v", ents)
	}
}

func TestPackageRejectsBadVersion(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	if _, err := packageRelease(t, out, "--platforms", "linux-amd64"); err != nil {
		t.Fatal(err)
	}
	// The version check lives in the script; a version with a slash is refused.
	cmd := exec.Command("bash", filepath.Join(scriptsDir(t), "package-release.sh"), "0.0.1/x", "--out", out)
	if err := cmd.Run(); err == nil {
		t.Fatal("a version with a slash must be refused")
	}
}
