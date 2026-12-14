// Package release tests the packaging scripts offline: tiny fake archives, a fake gh, and a
// manifest and cache the scripts are pointed at through their environment. Nothing here touches
// the network, a real tool or the real manifest.
package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/embedtools"
	"github.com/klauspost/compress/zstd"
)

var platforms = []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64"}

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

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

type rig struct {
	t                        *testing.T
	root, cache, remote, out string
	manifest                 string
	env                      []string
	license                  string
}

func scriptsDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.Abs("../../scripts")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// newRig writes, for every platform, a fake bd archive into the cache (and the same into a fake
// "remote" for gh), and a manifest pinning them.
func newRig(t *testing.T, members func(platform string) []member) *rig {
	t.Helper()
	for _, tool := range []string{"jq", "bash", "tar", "paste", "awk"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	r := &rig{t: t, root: t.TempDir()}
	r.cache, r.remote, r.out = filepath.Join(r.root, "cache"), filepath.Join(r.root, "remote"), filepath.Join(r.root, "out")
	for _, d := range []string{filepath.Join(r.cache, "bd"), r.remote, r.out} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.license = "FAKE LICENSE TEXT\n"
	if members == nil {
		members = func(string) []member {
			return []member{{name: "./bd", body: "#!/bin/sh\necho fake bd\n"}, {name: "./LICENSE", body: r.license}}
		}
	}
	assets := map[string]any{}
	var sums strings.Builder
	for _, p := range platforms {
		b := tarGz(t, members(p)...)
		name := "fake_" + strings.ReplaceAll(p, "-", "_") + ".tar.gz"
		must(t, os.WriteFile(filepath.Join(r.cache, "bd", name), b, 0o644))
		must(t, os.WriteFile(filepath.Join(r.remote, name), b, 0o644))
		assets[p] = map[string]string{"asset": name, "sha256": sum(b), "member": "bd"}
		sums.WriteString(sum(b) + "  " + name + "\n")
	}
	must(t, os.WriteFile(filepath.Join(r.remote, "checksums.txt"), []byte(sums.String()), 0o644))
	m := map[string]any{"schema": 1, "linked_licenses": realLinkedLicenses(t), "tools": []any{map[string]any{
		"name": "bd", "repo": "o/fake", "license": "MIT", "version": "1.0.0", "tag_template": "v{version}",
		"asset_template": "fake_{os}_{arch}.tar.gz", "checksums_asset": "checksums.txt", "member": "bd",
		"license_source": map[string]string{"from": "archive", "member": "LICENSE"},
		"assets":         assets, "license_sha256": sum([]byte(r.license)),
	}}}
	r.manifest = filepath.Join(r.root, "bundled-tools.json")
	r.writeManifest(m)
	prebuilt := filepath.Join(r.root, "abacus-prebuilt")
	must(t, os.WriteFile(prebuilt, []byte("fake abacus binary"), 0o755))
	// A fake gh that serves files from the remote dir; the real one must never run here.
	bin := filepath.Join(r.root, "bin")
	must(t, os.MkdirAll(bin, 0o755))
	must(t, os.WriteFile(filepath.Join(bin, "gh"), []byte(`#!/bin/sh
name=""; outfile=""; outdir="."
[ -z "$FAKE_GH_LOG" ] || echo "$*" >>"$FAKE_GH_LOG"
while [ $# -gt 0 ]; do case "$1" in -p) name=$2; shift 2;; -O) outfile=$2; shift 2;; -D) outdir=$2; shift 2;; *) shift;; esac; done
src="$FAKE_GH_REMOTE/$name"; [ -f "$src" ] || { echo "fake gh: no $name" >&2; exit 1; }
if [ -n "$outfile" ]; then cp "$src" "$outfile"; else cp "$src" "$outdir/$name"; fi
`), 0o755))
	r.env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"HOME="+r.root, "ABACUS_EMBED_BLOBS_DIR="+filepath.Join(r.root, "blobs"), "GOMODCACHE="+goEnv(t, "GOMODCACHE"), "GOCACHE="+goEnv(t, "GOCACHE"),
		"GOFLAGS=-mod=mod", "FAKE_GH_REMOTE="+r.remote, "FAKE_GH_LOG="+filepath.Join(r.root, "gh.log"),
		"ABACUS_BUNDLE_MANIFEST="+r.manifest, "ABACUS_BUNDLE_CACHE="+r.cache, "ABACUS_PACKAGE_PREBUILT_BIN="+prebuilt)
	return r
}

// realLinkedLicenses is the real manifest's linked_licenses (gopsutil and sqlite): the rig links the real
// module graph, so it needs the real pin to package against.
func realLinkedLicenses(t *testing.T) any {
	t.Helper()
	b, err := os.ReadFile("../../bundled-tools.json")
	must(t, err)
	var m map[string]any
	must(t, json.Unmarshal(b, &m))
	if m["linked_licenses"] == nil {
		t.Fatal("the real manifest has no linked_licenses")
	}
	return m["linked_licenses"]
}

// goEnv reads a Go setting from the process running the tests, so the packaging script (which
// lists linked modules) reuses the real module cache instead of building a read-only one under
// the test's temporary HOME, which TempDir cleanup cannot remove.
func goEnv(t *testing.T, key string) string {
	t.Helper()
	out, err := exec.Command("go", "env", key).Output()
	must(t, err)
	return strings.TrimSpace(string(out))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (r *rig) writeManifest(m any) {
	b, _ := json.MarshalIndent(m, "", "  ")
	must(r.t, os.WriteFile(r.manifest, b, 0o644))
}

func (r *rig) editTop(f func(m map[string]any)) {
	var m map[string]any
	b, err := os.ReadFile(r.manifest)
	must(r.t, err)
	must(r.t, json.Unmarshal(b, &m))
	f(m)
	r.writeManifest(m)
}

func (r *rig) editManifest(f func(tool map[string]any)) {
	var m map[string]any
	b, err := os.ReadFile(r.manifest)
	must(r.t, err)
	must(r.t, json.Unmarshal(b, &m))
	f(m["tools"].([]any)[0].(map[string]any))
	r.writeManifest(m)
}

func (r *rig) run(script string, args ...string) (string, error) {
	cmd := exec.Command("bash", append([]string{filepath.Join(scriptsDir(r.t), script)}, args...)...)
	cmd.Env = r.env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func (r *rig) pkg(extra ...string) (string, error) {
	return r.run("package-release.sh", append([]string{"0.0.1", "--out", r.out}, extra...)...)
}

func (r *rig) outFiles() []string {
	es, _ := os.ReadDir(r.out)
	var n []string
	for _, e := range es {
		n = append(n, e.Name())
	}
	return n
}

func TestPackageUntouchedArchivePasses(t *testing.T) {
	r := newRig(t, nil)
	must(t, os.WriteFile(filepath.Join(r.out, "SHA256SUMS"), []byte("stale\n"), 0o644))
	if out, err := r.pkg("--platforms", "linux-amd64"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	files := strings.Join(r.outFiles(), " ")
	if files != "EMBEDDED_TOOLS.md SHA256SUMS abacus_0.0.1_linux_amd64.tar.gz tool-deps.json" {
		t.Fatalf("out: %s", files)
	}
	if b, _ := os.ReadFile(filepath.Join(r.out, "SHA256SUMS")); strings.Contains(string(b), "stale") || !strings.Contains(string(b), "abacus_0.0.1_linux_amd64.tar.gz") {
		t.Fatalf("SHA256SUMS: %q", b)
	}
	// Unpack and check the layout, the executable and the license.
	dir := t.TempDir()
	must(t, exec.Command("tar", "-xzf", filepath.Join(r.out, "abacus_0.0.1_linux_amd64.tar.gz"), "-C", dir).Run())
	base := filepath.Join(dir, "abacus_0.0.1_linux_amd64")
	if b, _ := os.ReadFile(filepath.Join(base, "third_party", "bd", "LICENSE")); string(b) != r.license {
		t.Fatalf("license not verbatim: %q", b)
	}
	// The archive is one binary plus notices: no sidecar folder, no scripts, no manifest, no README.
	listing, err := exec.Command("tar", "-tzf", filepath.Join(r.out, "abacus_0.0.1_linux_amd64.tar.gz")).Output()
	must(t, err)
	var members []string
	for _, l := range strings.Split(strings.TrimSpace(string(listing)), "\n") {
		if !strings.HasSuffix(l, "/") {
			members = append(members, strings.TrimPrefix(l, "abacus_0.0.1_linux_amd64/"))
		}
	}
	sort.Strings(members)
	if got := strings.Join(members, " "); got != "LICENSE THIRD_PARTY_NOTICES.md abacus third_party/bd/LICENSE third_party/gopsutil/LICENSE third_party/sqlite/LICENSE" {
		t.Fatalf("archive files: %s", got)
	}
	fi, _ := os.Stat(filepath.Join(base, "abacus"))
	if fi.Mode().Perm() != 0o755 {
		t.Fatalf("abacus mode %v", fi.Mode().Perm())
	}
	// The notices in the archive are the very file embedded in the binary's blob set, and the blob
	// round-trips to the verified executable.
	blobs := filepath.Join(r.root, "blobs", "linux-amd64")
	an, _ := os.ReadFile(filepath.Join(base, "THIRD_PARTY_NOTICES.md"))
	bn, _ := os.ReadFile(filepath.Join(blobs, "THIRD_PARTY_NOTICES.md"))
	if len(an) == 0 || !bytes.Equal(an, bn) {
		t.Fatal("the archive notices differ from the embedded ones")
	}
	mb, err := os.ReadFile(filepath.Join(blobs, "manifest.json"))
	must(t, err)
	m, err := embedtools.Parse(mb)
	must(t, err)
	tl, ok := m.Tool("bd")
	if !ok || tl.SHA256 != sum([]byte("#!/bin/sh\necho fake bd\n")) || tl.Version != "1.0.0" || tl.LicenseFile != "licenses/bd/LICENSE" {
		t.Fatalf("manifest: %+v", m)
	}
	f, err := os.Open(filepath.Join(blobs, tl.File))
	must(t, err)
	defer f.Close()
	dec, err := zstd.NewReader(f)
	must(t, err)
	defer dec.Close()
	raw, err := io.ReadAll(dec)
	must(t, err)
	if string(raw) != "#!/bin/sh\necho fake bd\n" {
		t.Fatalf("blob round trip: %q", raw)
	}
	rel, _ := os.ReadFile(filepath.Join(r.out, "EMBEDDED_TOOLS.md"))
	if !strings.Contains(string(rel), "| linux-amd64 | bd | 1.0.0 | `"+tl.SHA256+"` |") {
		t.Fatalf("release notes lack the executable hash:\n%s", rel)
	}
}

// fakeNfpm writes the staged executable as the package payload so the tests can
// compare it to the corresponding tarball without requiring nFPM on PATH.
func (r *rig) fakeNfpm() string {
	log := filepath.Join(r.root, "nfpm.log")
	r.env = append(r.env, "FAKE_NFPM_LOG="+log, "SOURCE_DATE_EPOCH=1700000000")
	must(r.t, os.WriteFile(filepath.Join(r.root, "bin", "nfpm"), []byte(`#!/bin/sh
set -eu
[ "$#" = 7 ] && [ "$1" = package ] && [ "$2" = --config ] &&
    [ "$4" = --packager ] && [ "$6" = --target ] || exit 2
test -f "$3"
test -x "$ABACUS_PACKAGE_STAGE/abacus"
test -s "$ABACUS_PACKAGE_STAGE/LICENSE"
test -s "$ABACUS_PACKAGE_STAGE/THIRD_PARTY_NOTICES.md"
test -s "$ABACUS_PACKAGE_STAGE/third_party/bd/LICENSE"
printf '%s %s %s %s %s\n' "${7##*/}" "$5" "$ABACUS_PACKAGE_ARCH" "$ABACUS_PACKAGE_VERSION" "$SOURCE_DATE_EPOCH" >>"$FAKE_NFPM_LOG"
if [ "$ABACUS_PACKAGE_ARCH/$5" = arm64/rpm ]; then
    case "${FAKE_NFPM_FAILURE:-}" in
        fail) exit 42 ;;
        missing) exit 0 ;;
        empty) : >"$7"; exit 0 ;;
    esac
fi
cp "$ABACUS_PACKAGE_STAGE/abacus" "$7"
`), 0o755))
	return log
}

func TestPackageLinuxAssets(t *testing.T) {
	for _, tc := range []struct {
		name, version, packageVersion, targets string
		platforms                              []string
	}{
		{"stable", "1.2.3", "1.2.3", "linux-amd64 darwin-arm64 linux-arm64 linux-amd64", []string{"linux-amd64", "darwin-arm64", "linux-arm64"}},
		{"dash prerelease", "1.2.3-rc.1", "1.2.3~rc.1", "linux-amd64", []string{"linux-amd64"}},
		{"dot prerelease", "1.2.3.rc.1", "1.2.3~rc.1", "linux-arm64", []string{"linux-arm64"}},
		{"macOS only", "snapshot", "", "darwin-arm64", []string{"darwin-arm64"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, nil)
			log := r.fakeNfpm()
			if out, err := r.run("package-release.sh", "v"+tc.version, "--out", r.out, "--linux-packages", "--platforms", tc.targets); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}

			var wantSums, wantInvocations strings.Builder
			wantFiles := []string{"EMBEDDED_TOOLS.md", "SHA256SUMS", "tool-deps.json"}
			for _, platform := range tc.platforms {
				base := "abacus_" + tc.version + "_" + strings.ReplaceAll(platform, "-", "_")
				archive := base + ".tar.gz"
				archiveBytes, err := os.ReadFile(filepath.Join(r.out, archive))
				must(t, err)
				wantFiles = append(wantFiles, archive)
				wantSums.WriteString(sum(archiveBytes) + "  " + archive + "\n")
				arch, linux := strings.CutPrefix(platform, "linux-")
				if !linux {
					continue
				}
				binary, err := exec.Command("tar", "-xOzf", filepath.Join(r.out, archive), base+"/abacus").Output()
				must(t, err)
				for _, format := range []string{"deb", "rpm"} {
					asset := base + "." + format
					payload, err := os.ReadFile(filepath.Join(r.out, asset))
					must(t, err)
					if !bytes.Equal(payload, binary) {
						t.Errorf("%s did not use the archive's executable", asset)
					}
					wantFiles = append(wantFiles, asset)
					wantSums.WriteString(sum(payload) + "  " + asset + "\n")
					wantInvocations.WriteString(strings.Join([]string{asset, format, arch, tc.packageVersion, "1700000000"}, " ") + "\n")
				}
			}
			sort.Strings(wantFiles)
			if got := r.outFiles(); !slices.Equal(got, wantFiles) {
				t.Errorf("output files = %v, want %v", got, wantFiles)
			}
			sums, err := os.ReadFile(filepath.Join(r.out, "SHA256SUMS"))
			must(t, err)
			if string(sums) != wantSums.String() {
				t.Errorf("SHA256SUMS = %q, want %q", sums, wantSums.String())
			}
			invocations, err := os.ReadFile(log)
			if wantInvocations.Len() == 0 && os.IsNotExist(err) {
				return
			}
			must(t, err)
			if string(invocations) != wantInvocations.String() {
				t.Errorf("nFPM invocations = %q, want %q", invocations, wantInvocations.String())
			}
		})
	}
}

func TestPackageLinuxFailureDoesNotPromoteAssets(t *testing.T) {
	for _, tc := range []struct{ failure, diagnostic string }{
		{"fail", "nFPM failed to build"},
		{"missing", "nFPM did not produce a nonempty"},
		{"empty", "nFPM did not produce a nonempty"},
	} {
		t.Run(tc.failure, func(t *testing.T) {
			r := newRig(t, nil)
			log := r.fakeNfpm()
			r.env = append(r.env, "FAKE_NFPM_FAILURE="+tc.failure)
			must(t, os.WriteFile(filepath.Join(r.out, "SHA256SUMS"), []byte("stale\n"), 0o644))
			out, err := r.pkg("--linux-packages", "--platforms", "linux-amd64 linux-arm64")
			want := tc.diagnostic + " abacus_0.0.1_linux_arm64.rpm"
			if err == nil || !strings.Contains(out, want) {
				t.Fatalf("wanted failure containing %q, got %v\n%s", want, err, out)
			}
			calls, err := os.ReadFile(log)
			must(t, err)
			if !strings.Contains(string(calls), "abacus_0.0.1_linux_amd64.rpm") {
				t.Fatalf("expected the earlier platform to build first, got %q", calls)
			}
			if got := r.outFiles(); len(got) != 0 {
				t.Fatalf("failed package build left output files %v", got)
			}
		})
	}
}

func TestPackageLinuxRequiresNfpm(t *testing.T) {
	r := newRig(t, nil)
	// Hide any host nFPM and expose only the commands used before its lookup.
	bin := filepath.Join(r.root, "bin")
	for _, tool := range []string{"dirname", "go", "jq", "mkdir", "rm"} {
		path, err := exec.LookPath(tool)
		must(t, err)
		must(t, os.Symlink(path, filepath.Join(bin, tool)))
	}
	r.env = append(r.env, "PATH="+bin, "SOURCE_DATE_EPOCH=1700000000")
	must(t, os.WriteFile(filepath.Join(r.out, "SHA256SUMS"), []byte("stale\n"), 0o644))
	out, err := r.pkg("--linux-packages", "--platforms", "linux-amd64")
	if err == nil || !strings.Contains(out, "nfpm") {
		t.Fatalf("wanted missing nFPM failure, got %v\n%s", err, out)
	}
	if got := r.outFiles(); len(got) != 0 {
		t.Fatalf("missing nFPM left output files %v", got)
	}
}

// unpack packages linux-amd64 and returns the extracted archive root.
func (r *rig) unpack() string { return r.unpackFor("linux-amd64") }

// unpackFor packages one platform and unpacks its archive.
func (r *rig) unpackFor(platform string) string {
	r.t.Helper()
	if out, err := r.pkg("--platforms", platform); err != nil {
		r.t.Fatalf("%v\n%s", err, out)
	}
	name := "abacus_0.0.1_" + strings.ReplaceAll(platform, "-", "_")
	dir := r.t.TempDir()
	must(r.t, exec.Command("tar", "-xzf", filepath.Join(r.out, name+".tar.gz"), "-C", dir).Run())
	return filepath.Join(dir, name)
}

func realLinkedPin(t *testing.T) (module, version, licenseSHA string) {
	t.Helper()
	b, err := os.ReadFile("../../bundled-tools.json")
	must(t, err)
	var m struct {
		Linked []struct {
			Name, Module, Version string
			SHA                   string `json:"license_sha256"`
		} `json:"linked_licenses"`
	}
	must(t, json.Unmarshal(b, &m))
	for _, l := range m.Linked {
		if l.Name == "gopsutil" {
			return l.Module, l.Version, l.SHA
		}
	}
	t.Fatal("no gopsutil entry in linked_licenses")
	return
}

// The notices must say what is true: bd, lambe and beads-lease are separate programs, gopsutil and
// sqlite are linked libraries (no program ships for them), and every linked Go module is listed with
// its license text, ending the file.
func TestPackageNoticesAreTruthfulAboutLinkedGoCode(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	base := newRig(t, nil).unpack()
	b, err := os.ReadFile(filepath.Join(base, "THIRD_PARTY_NOTICES.md"))
	must(t, err)
	n := string(b)
	_, version, _ := realLinkedPin(t)
	for _, want := range []string{
		"unmodified", "single file", "subprocess",
		"## gopsutil " + version + " (linked library)",
		"statically links parts of gopsutil's Go packages (gopsutil " + version,
		"BSD-3-Clause",
		"third_party/gopsutil/LICENSE",
		"## Go modules linked into abacus",
		"### github.com/shirou/gopsutil/v4 " + version, "### modernc.org/sqlite v",
		"Redistribution and use in source and binary forms", // a license text, verbatim
	} {
		if !strings.Contains(n, want) {
			t.Errorf("notices lack %q", want)
		}
	}
	// the linked libraries are not shipped programs, and no module the binary no longer links is named.
	for _, not := range []string{"bundled/gopsutil", "ABACUS_GRAPH_ENGINE", "beads_viewer", "gonum.org"} {
		if strings.Contains(n, not) {
			t.Errorf("notices still say %q", not)
		}
	}
	// The Go module list ends the file: the linked-library sections come before it, and the last
	// section is the Go toolchain's.
	if strings.Index(n, "## gopsutil ") > strings.Index(n, "## Go modules linked into abacus") {
		t.Error("the gopsutil entry must come before the Go module list")
	}
	if i := strings.LastIndex(n, "### "); !strings.HasPrefix(n[i:], "### Go standard library and runtime") {
		t.Errorf("the notices must end with the Go module list, last section %q", n[i:i+60])
	}
	// One section per module, however many of its packages are linked.
	if c := strings.Count(n, "### modernc.org/sqlite v"); c != 1 {
		t.Errorf("sqlite has %d sections, want 1", c)
	}
	// The main module is not listed.
	for _, not := range []string{"### github.com/andrew-bierman/abacus"} {
		if strings.Contains(n, not) {
			t.Errorf("lists %q, which is not a linked dependency", not)
		}
	}
}

// gopsutil is linked, so its license ships verbatim even though no sidecar does: the file in the
// archive is the pinned module's LICENSE, and its sha256 is the pin in the manifest.
func TestPackageShipsALinkedLicenseVerbatimMatchingThePin(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	r := newRig(t, nil)
	base := r.unpack()
	got, err := os.ReadFile(filepath.Join(base, "third_party", "gopsutil", "LICENSE"))
	must(t, err)
	module, version, pin := realLinkedPin(t)
	if sum(got) != pin {
		t.Fatalf("third_party/gopsutil/LICENSE sha256 %s, the pin says %s", sum(got), pin)
	}
	out, err := exec.Command("go", "mod", "download", "-json", module+"@"+version).Output()
	must(t, err)
	var dl struct{ Dir string }
	must(t, json.Unmarshal(out, &dl))
	want, err := os.ReadFile(filepath.Join(dl.Dir, "LICENSE"))
	must(t, err)
	if !bytes.Equal(got, want) {
		t.Fatal("third_party/gopsutil/LICENSE is not the module's LICENSE byte for byte")
	}
	if _, err := os.Stat(filepath.Join(base, "bundled")); !os.IsNotExist(err) {
		t.Fatalf("no sidecar folder may ship: %v", err)
	}
}

func TestPackageFailsClosedWhenALinkedLicenseChangedFromItsPin(t *testing.T) {
	r := newRig(t, nil)
	r.editTop(func(m map[string]any) {
		m["linked_licenses"].([]any)[0].(map[string]any)["license_sha256"] = strings.Repeat("0", 64)
	})
	out, err := r.pkg("--platforms", "linux-amd64")
	if err == nil || !strings.Contains(out, "gopsutil: license changed from its pin") {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(r.outFiles()) != 0 {
		t.Fatalf("a failed build must leave nothing in the output: %v", r.outFiles())
	}
}

func TestPackageFailsClosedWhenTheLinkedVersionIsNotThePinnedOne(t *testing.T) {
	r := newRig(t, nil)
	r.editTop(func(m map[string]any) { m["linked_licenses"].([]any)[0].(map[string]any)["version"] = "v0.0.1" })
	out, err := r.pkg("--platforms", "linux-amd64")
	if err == nil || !strings.Contains(out, "is linked at") {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(r.outFiles()) != 0 {
		t.Fatalf("%v", r.outFiles())
	}
}

func TestPackageFailsClosedWhenALinkedModuleHasNoLicenseEntry(t *testing.T) {
	r := newRig(t, nil)
	r.editTop(func(m map[string]any) { delete(m, "linked_licenses") })
	out, err := r.pkg("--platforms", "linux-amd64")
	if err == nil || !strings.Contains(out, "no linked_licenses entry") {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(r.outFiles()) != 0 {
		t.Fatalf("%v", r.outFiles())
	}
}

func TestPackageFailsClosedOnAFlippedByte(t *testing.T) {
	r := newRig(t, nil)
	must(t, os.WriteFile(filepath.Join(r.out, "SHA256SUMS"), []byte("stale\n"), 0o644))
	p := filepath.Join(r.cache, "bd", "fake_linux_amd64.tar.gz")
	b, _ := os.ReadFile(p)
	b[len(b)-1] ^= 0xff
	must(t, os.WriteFile(p, b, 0o644))
	out, err := r.pkg("--platforms", "linux-amd64")
	if err == nil || !strings.Contains(out, "does not match the pin") {
		t.Fatalf("a tampered asset must fail with the sha message: %v\n%s", err, out)
	}
	if len(r.outFiles()) != 0 {
		t.Fatalf("a failed build must leave nothing in the output: %v", r.outFiles())
	}
}

func TestPackageFailsWhenTheLicenseChangedFromItsPin(t *testing.T) {
	r := newRig(t, nil)
	r.editManifest(func(tool map[string]any) { tool["license_sha256"] = strings.Repeat("0", 64) })
	out, err := r.pkg("--platforms", "linux-amd64")
	if err == nil || !strings.Contains(out, "license changed from its pin") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestPackageRefusesLinkAndPathEscapingMembers(t *testing.T) {
	cases := map[string][]member{
		"symlink":  {{name: "./bd", body: "x"}, {name: "./LICENSE", body: "FAKE LICENSE TEXT\n"}, {name: "./evil", typ: tar.TypeSymlink, link: "/etc/passwd"}},
		"hardlink": {{name: "./bd", body: "x"}, {name: "./LICENSE", body: "FAKE LICENSE TEXT\n"}, {name: "./hl", typ: tar.TypeLink, link: "bd"}},
		"dotdot":   {{name: "./bd", body: "x"}, {name: "./LICENSE", body: "FAKE LICENSE TEXT\n"}, {name: "../escape", body: "x"}},
		"absolute": {{name: "./bd", body: "x"}, {name: "./LICENSE", body: "FAKE LICENSE TEXT\n"}, {name: "/abs/path", body: "x"}},
	}
	for name, ms := range cases {
		r := newRig(t, func(string) []member { return ms })
		out, err := r.pkg("--platforms", "linux-amd64")
		if err == nil || !(strings.Contains(out, "link member") || strings.Contains(out, "unsafe member")) {
			t.Errorf("%s member must be refused: %v\n%s", name, err, out)
		}
	}
	// The executable itself being a symlink is refused too.
	r := newRig(t, func(string) []member {
		return []member{{name: "./bd", typ: tar.TypeSymlink, link: "/bin/sh"}, {name: "./LICENSE", body: "FAKE LICENSE TEXT\n"}}
	})
	if out, err := r.pkg("--platforms", "linux-amd64"); err == nil {
		t.Errorf("a symlink executable must be refused:\n%s", out)
	}
}

func TestPackageIsAllOrNothingAcrossPlatforms(t *testing.T) {
	r := newRig(t, nil)
	r.editManifest(func(tool map[string]any) { delete(tool["assets"].(map[string]any), "linux-arm64") })
	out, err := r.pkg("--platforms", "linux-amd64 linux-arm64")
	if err == nil || !strings.Contains(out, "has no pin for linux-arm64") {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(r.outFiles()) != 0 {
		t.Fatalf("the first platform's archive must not be left behind: %v", r.outFiles())
	}
}

func (r *rig) removeChecksumFor(platform string) {
	name := "fake_" + strings.ReplaceAll(platform, "-", "_") + ".tar.gz"
	p := filepath.Join(r.remote, "checksums.txt")
	b, _ := os.ReadFile(p)
	var keep []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if !strings.HasSuffix(l, name) {
			keep = append(keep, l)
		}
	}
	must(r.t, os.WriteFile(p, []byte(strings.Join(keep, "\n")+"\n"), 0o644))
}

func TestUpdateRefusesWhenUpstreamPublishesNoChecksumUnlessTrusted(t *testing.T) {
	r := newRig(t, nil)
	r.removeChecksumFor("linux-arm64")
	// Start from an unpinned manifest so the script has real work to do.
	r.editManifest(func(tool map[string]any) { delete(tool, "assets"); delete(tool, "license_sha256") })
	before, _ := os.ReadFile(r.manifest)
	out, err := r.run("update-bundled-tools.sh", "bd", "1.0.0")
	if err == nil || !strings.Contains(out, "publishes no checksum") || !strings.Contains(out, "--trust-first-download") {
		t.Fatalf("%v\n%s", err, out)
	}
	if after, _ := os.ReadFile(r.manifest); !bytes.Equal(before, after) {
		t.Fatalf("a refused update must leave the manifest untouched:\n%s", after)
	}
	if left, _ := filepath.Glob(r.manifest + ".*"); len(left) != 0 {
		t.Fatalf("temp files left behind: %v", left)
	}
	out, err = r.run("update-bundled-tools.sh", "bd", "1.0.0", "--trust-first-download")
	if err != nil || !strings.Contains(out, "WARNING") {
		t.Fatalf("%v\n%s", err, out)
	}
	var m struct {
		Tools []struct {
			Version string
			Assets  map[string]struct{ Sha256 string }
			License string `json:"license_sha256"`
		}
	}
	b, _ := os.ReadFile(r.manifest)
	must(t, json.Unmarshal(b, &m))
	arm, _ := os.ReadFile(filepath.Join(r.remote, "fake_linux_arm64.tar.gz"))
	if m.Tools[0].Assets["linux-arm64"].Sha256 != sum(arm) || m.Tools[0].License != sum([]byte(r.license)) || m.Tools[0].Version != "1.0.0" {
		t.Fatalf("%+v", m.Tools[0])
	}
}

func TestUpdateRejectsADownloadThatDoesNotMatchUpstream(t *testing.T) {
	r := newRig(t, nil)
	// The remote checksum file says one thing, the asset served is another.
	p := filepath.Join(r.remote, "fake_linux_amd64.tar.gz")
	b, _ := os.ReadFile(p)
	b[len(b)-1] ^= 0xff
	must(t, os.WriteFile(p, b, 0o644))
	must(t, os.Remove(filepath.Join(r.cache, "bd", "fake_linux_amd64.tar.gz")))
	out, err := r.run("update-bundled-tools.sh", "bd", "1.0.0")
	if err == nil || !strings.Contains(out, "does not match upstream") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestUpdateRepinsALinkedLicenseFromTheModuleCache(t *testing.T) {
	r := newRig(t, nil)
	_, _, pin := realLinkedPin(t)
	r.editTop(func(m map[string]any) {
		m["linked_licenses"].([]any)[0].(map[string]any)["license_sha256"] = strings.Repeat("0", 64)
	})
	if out, err := r.run("update-bundled-tools.sh", "--license", "gopsutil"); err != nil || !strings.Contains(out, "pinned license of gopsutil") {
		t.Fatalf("%v\n%s", err, out)
	}
	var m struct {
		Linked []struct {
			SHA string `json:"license_sha256"`
		} `json:"linked_licenses"`
	}
	b, _ := os.ReadFile(r.manifest)
	must(t, json.Unmarshal(b, &m))
	if m.Linked[0].SHA != pin {
		t.Fatalf("re-pinned to %s, want the module's license %s", m.Linked[0].SHA, pin)
	}
}

// gopsutil (the Agents process list) and the SQLite driver (OpenCode's session database) are linked, so
// their licenses ship verbatim, and the notices say so.
func TestPackageShipsLinkedLibraryLicensesVerbatim(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	base := newRig(t, nil).unpack()
	for _, l := range []struct{ name, module string }{{"gopsutil", "github.com/shirou/gopsutil/v4"}, {"sqlite", "modernc.org/sqlite"}} {
		got, err := os.ReadFile(filepath.Join(base, "third_party", l.name, "LICENSE"))
		must(t, err)
		out, err := exec.Command("go", "mod", "download", "-json", l.module+"@"+goModVersion(t, l.module)).Output()
		must(t, err)
		var dl struct{ Dir string }
		must(t, json.Unmarshal(out, &dl))
		want, err := os.ReadFile(filepath.Join(dl.Dir, "LICENSE"))
		must(t, err)
		if !bytes.Equal(got, want) {
			t.Fatalf("third_party/%s/LICENSE is not the module's LICENSE byte for byte", l.name)
		}
		notices, _ := os.ReadFile(filepath.Join(base, "THIRD_PARTY_NOTICES.md"))
		if !strings.Contains(string(notices), l.name) || !strings.Contains(string(notices), "third_party/"+l.name+"/LICENSE") {
			t.Fatalf("the notices do not name %s and its license file", l.name)
		}
	}
}

// goModVersion is the version go.mod requires of module.
func goModVersion(t *testing.T, module string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	must(t, err)
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == module {
			return f[1]
		}
		if f := strings.Fields(l); len(f) >= 3 && f[0] == "require" && f[1] == module {
			return f[2]
		}
	}
	t.Fatalf("go.mod does not require %s", module)
	return ""
}

// linkedModules are the modules compiled into the binary for a shipped platform, as the notices
// script derives them (go list -deps, cgo off).
func linkedModules(t *testing.T, goos, goarch string) map[string][2]string {
	t.Helper()
	cmd := exec.Command("go", "list", "-deps", "-f", `{{with .Module}}{{if not .Main}}{{.Path}}{{"\t"}}{{.Version}}{{"\t"}}{{.Dir}}{{end}}{{end}}`, "./cmd/abacus")
	cmd.Dir = filepath.Join("..", "..")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
	out, err := cmd.Output()
	must(t, err)
	mods := map[string][2]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if f := strings.Split(l, "\t"); len(f) == 3 {
			mods[f[0]] = [2]string{f[1], f[2]}
		}
	}
	return mods
}

// Every module linked into a shipped binary has an entry in the notices, and its license is one
// abacus can redistribute (permissive, so compatible with the GPL-3.0 tools carried beside it). A new
// dependency with a license this list does not know fails here until someone reads it.
func TestEveryLinkedModuleHasANoticeAndAPermissiveLicense(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	permissive := []string{"Apache License", "Permission is hereby granted", "Redistribution and use in source and binary forms", "MIT License", "BSD 3-Clause", "BSD 2-Clause", "ISC License", "distributed under BSD license"}
	notices, err := os.ReadFile(filepath.Join(newRig(t, nil).unpack(), "THIRD_PARTY_NOTICES.md"))
	must(t, err)
	for _, p := range [][2]string{{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "amd64"}, {"darwin", "arm64"}} {
		for path, vd := range linkedModules(t, p[0], p[1]) {
			files, _ := filepath.Glob(filepath.Join(vd[1], "LICEN[SC]E*"))
			if len(files) == 0 {
				t.Errorf("%s/%s: %s has no license file", p[0], p[1], path)
				continue
			}
			var text string
			for _, f := range files {
				b, _ := os.ReadFile(f)
				text += string(b)
			}
			ok := false
			for _, s := range permissive {
				ok = ok || strings.Contains(text, s)
			}
			if !ok {
				t.Errorf("%s/%s: %s has a license this test does not recognize as permissive", p[0], p[1], path)
			}
			if p[0] == "linux" && p[1] == "amd64" && !strings.Contains(string(notices), "### "+path+" "+vd[0]) {
				t.Errorf("the notices have no entry for %s %s", path, vd[0])
			}
		}
	}
}

// The notices of each platform name exactly the modules linked there: the SQLite driver's transitive
// modules (uuid, go-humanize, bigfft, libc, mathutil, memory) everywhere, go-strftime and purego only on
// darwin, numcpus only on linux.
func TestNoticesNameTheTransitiveModulesOfEachPlatform(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	everywhere := []string{"modernc.org/sqlite", "modernc.org/libc", "modernc.org/mathutil", "modernc.org/memory", "github.com/google/uuid", "github.com/dustin/go-humanize", "github.com/remyoudompheng/bigfft"}
	for _, c := range []struct {
		platform, goos, goarch string
		only, never            []string
	}{
		{"linux-amd64", "linux", "amd64", []string{"github.com/tklauser/numcpus"}, []string{"github.com/ncruces/go-strftime", "github.com/ebitengine/purego"}},
		{"darwin-arm64", "darwin", "arm64", []string{"github.com/ncruces/go-strftime", "github.com/ebitengine/purego"}, []string{"github.com/tklauser/numcpus"}},
	} {
		b, err := os.ReadFile(filepath.Join(newRig(t, nil).unpackFor(c.platform), "THIRD_PARTY_NOTICES.md"))
		must(t, err)
		notices := string(b)
		linked := linkedModules(t, c.goos, c.goarch)
		for _, m := range append(append([]string(nil), everywhere...), c.only...) {
			v, ok := linked[m]
			if !ok {
				t.Errorf("%s: %s is not linked, but the test expects it", c.platform, m)
				continue
			}
			if !strings.Contains(notices, "### "+m+" "+v[0]) {
				t.Errorf("%s: the notices have no entry for %s %s", c.platform, m, v[0])
			}
		}
		for _, m := range c.never {
			if strings.Contains(notices, "### "+m+" ") {
				t.Errorf("%s: the notices name %s, which is not linked there", c.platform, m)
			}
		}
	}
}
