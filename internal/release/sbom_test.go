package release

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const bundledToolManifest = "../../bundled-tools.json"
const bundledToolSPDXPrefix = "SPDXRef-BundledTool-"
const bundledToolPinComment = "bundled tool pinned in bundled-tools.json"

type sbomChecksum struct {
	Algorithm, ChecksumValue string
}

type sbomPackage struct {
	SPDXID, Name, VersionInfo, LicenseDeclared, Comment string
	Checksums                                           []sbomChecksum
}

type bundledToolDigestPin struct {
	SHA256 string
}

type bundledToolPin struct {
	Name, Version, License string
	Assets                 map[string]bundledToolDigestPin
	BunRuntime             map[string]bundledToolDigestPin `json:"bun_runtime"`
	LockfileSHA256         string                          `json:"lockfile_sha256"`
}

func TestSBOMListsEveryBundledTool(t *testing.T) {
	sbom := newSBOMFixture(t)
	pins := readBundledToolPins(t, bundledToolManifest)
	for merge := 1; merge <= 2; merge++ {
		packages := mergeSBOMTools(t, sbom, bundledToolManifest)
		if err := compareSBOMToolPackages(packages, pins); err != nil {
			t.Errorf("merge %d: %v", merge, err)
		}
		if want := len(pins) + 1; len(packages) != want {
			t.Errorf("merge %d: %d package rows, want %d including the Go module", merge, len(packages), want)
		}
	}
}

func newSBOMFixture(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	sbom := filepath.Join(t.TempDir(), "sbom.json")
	must(t, os.WriteFile(sbom, []byte(`{"spdxVersion":"SPDX-2.3","packages":[{"name":"example.com/mod","versionInfo":"v1.0.0"}]}`), 0o600))
	return sbom
}

func readBundledToolPins(t *testing.T, manifest string) []bundledToolPin {
	t.Helper()
	var pins struct{ Tools []bundledToolPin }
	data, err := os.ReadFile(manifest)
	must(t, err)
	must(t, json.Unmarshal(data, &pins))
	return pins.Tools
}

func mergeSBOMTools(t *testing.T, sbom, manifest string) []sbomPackage {
	t.Helper()
	if out, err := runScript(t, "", "../../scripts/sbom-add-tools.sh", sbom, manifest); err != nil {
		t.Fatalf("merge SBOM: %v: %s", err, out)
	}
	var doc struct{ Packages []sbomPackage }
	data, err := os.ReadFile(sbom)
	must(t, err)
	must(t, json.Unmarshal(data, &doc))
	return doc.Packages
}

func compareSBOMToolPackages(packages []sbomPackage, pins []bundledToolPin) error {
	expected := make(map[string]bundledToolPin, len(pins))
	for _, pin := range pins {
		expected[pin.Name] = pin
	}

	seen := make(map[string]bool, len(pins))
	var errs []error
	for _, pkg := range packages {
		if !strings.HasPrefix(pkg.SPDXID, bundledToolSPDXPrefix) && pkg.Comment != bundledToolPinComment {
			continue
		}
		pin, ok := expected[pkg.Name]
		if !ok {
			errs = append(errs, fmt.Errorf("%s: unexpected bundled-tool package", pkg.Name))
			continue
		}
		if seen[pkg.Name] {
			errs = append(errs, fmt.Errorf("%s: duplicate bundled-tool package", pkg.Name))
			continue
		}
		if want := bundledToolSPDXPrefix + pkg.Name; pkg.SPDXID != want {
			errs = append(errs, fmt.Errorf("%s: SPDXID = %q, want %q", pkg.Name, pkg.SPDXID, want))
		}
		if pkg.VersionInfo != pin.Version {
			errs = append(errs, fmt.Errorf("%s: versionInfo = %q, want %q", pkg.Name, pkg.VersionInfo, pin.Version))
		}
		if pkg.LicenseDeclared != pin.License {
			errs = append(errs, fmt.Errorf("%s: licenseDeclared = %q, want %q", pkg.Name, pkg.LicenseDeclared, pin.License))
		}
		if err := compareSBOMToolChecksums(pkg.Checksums, pin); err != nil {
			errs = append(errs, err)
		}
		seen[pkg.Name] = true
	}
	for _, pin := range pins {
		if !seen[pin.Name] {
			errs = append(errs, fmt.Errorf("%s: missing bundled-tool package", pin.Name))
		}
	}
	return errors.Join(errs...)
}

func compareSBOMToolChecksums(checksums []sbomChecksum, pin bundledToolPin) error {
	expected := make(map[string]bool)
	for _, assets := range []map[string]bundledToolDigestPin{pin.Assets, pin.BunRuntime} {
		for _, asset := range assets {
			if asset.SHA256 != "" {
				expected[asset.SHA256] = true
			}
		}
	}
	if pin.LockfileSHA256 != "" {
		expected[pin.LockfileSHA256] = true
	}

	seen := make(map[string]bool, len(checksums))
	var errs []error
	for _, checksum := range checksums {
		digest := checksum.ChecksumValue
		if checksum.Algorithm != "SHA256" {
			errs = append(errs, fmt.Errorf("%s: checksum %q algorithm = %q, want SHA256", pin.Name, digest, checksum.Algorithm))
			continue
		}
		if seen[digest] {
			errs = append(errs, fmt.Errorf("%s: duplicate SHA-256 checksum %q", pin.Name, digest))
			continue
		}
		seen[digest] = true
		if !expected[digest] {
			errs = append(errs, fmt.Errorf("%s: unexpected SHA-256 checksum %q", pin.Name, digest))
		}
	}
	var missing []string
	for digest := range expected {
		if !seen[digest] {
			missing = append(missing, digest)
		}
	}
	slices.Sort(missing)
	for _, digest := range missing {
		errs = append(errs, fmt.Errorf("%s: missing SHA-256 checksum %q", pin.Name, digest))
	}
	return errors.Join(errs...)
}

func TestSBOMRejectsBundledToolDrift(t *testing.T) {
	packages := mergeSBOMTools(t, newSBOMFixture(t), bundledToolManifest)
	pins := readBundledToolPins(t, bundledToolManifest)
	must(t, compareSBOMToolPackages(packages, pins))
	board := slices.IndexFunc(packages, func(pkg sbomPackage) bool { return pkg.Name == "board" })
	if board < 0 || len(packages[board].Checksums) < 2 {
		t.Fatal("fixture needs a Board package with at least two checksums")
	}

	for _, tc := range []struct {
		name string
		edit func([]sbomPackage, int) []sbomPackage
		want string
	}{
		{"missing package", func(rows []sbomPackage, i int) []sbomPackage {
			return slices.Delete(rows, i, i+1)
		}, "board: missing bundled-tool package"},
		{"unexpected package", func(rows []sbomPackage, i int) []sbomPackage {
			extra := rows[i]
			extra.Name, extra.SPDXID, extra.Comment = "extra", bundledToolSPDXPrefix+"extra", ""
			return append(rows, extra)
		}, "extra: unexpected bundled-tool package"},
		{"duplicate package", func(rows []sbomPackage, i int) []sbomPackage {
			return append(rows, rows[i])
		}, "board: duplicate bundled-tool package"},
		{"noncanonical ID", func(rows []sbomPackage, i int) []sbomPackage {
			rows[i].SPDXID = "SPDXRef-Board"
			return rows
		}, "board: SPDXID"},
		{"wrong version", func(rows []sbomPackage, i int) []sbomPackage {
			rows[i].VersionInfo += "-wrong"
			return rows
		}, "board: versionInfo"},
		{"wrong license", func(rows []sbomPackage, i int) []sbomPackage {
			rows[i].LicenseDeclared = "NOASSERTION"
			return rows
		}, "board: licenseDeclared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := tc.edit(slices.Clone(packages), board)
			requireSBOMDrift(t, compareSBOMToolPackages(rows, pins), tc.want)
		})
	}

	unpinned := sbomChecksum{Algorithm: "SHA256", ChecksumValue: strings.Repeat("0", 64)}
	for _, tc := range []struct {
		name string
		edit func([]sbomChecksum) []sbomChecksum
		want []string
	}{
		{"missing checksum", func(sums []sbomChecksum) []sbomChecksum {
			return sums[1:]
		}, []string{"board: missing SHA-256 checksum"}},
		{"extra checksum", func(sums []sbomChecksum) []sbomChecksum {
			return append(sums, unpinned)
		}, []string{"board: unexpected SHA-256 checksum"}},
		{"wrong checksum", func(sums []sbomChecksum) []sbomChecksum {
			sums[0] = unpinned
			return sums
		}, []string{"board: unexpected SHA-256 checksum", "board: missing SHA-256 checksum"}},
		{"wrong algorithm", func(sums []sbomChecksum) []sbomChecksum {
			sums[0].Algorithm = "SHA1"
			return sums
		}, []string{fmt.Sprintf("board: checksum %q algorithm = \"SHA1\", want SHA256", packages[board].Checksums[0].ChecksumValue)}},
		{"extra duplicate checksum", func(sums []sbomChecksum) []sbomChecksum {
			return append(sums, sums[0])
		}, []string{"board: duplicate SHA-256 checksum"}},
		{"duplicate checksum replaces a pin", func(sums []sbomChecksum) []sbomChecksum {
			sums[0] = sums[1]
			return sums
		}, []string{"board: duplicate SHA-256 checksum", "board: missing SHA-256 checksum"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := slices.Clone(packages)
			rows[board].Checksums = tc.edit(slices.Clone(rows[board].Checksums))
			requireSBOMDrift(t, compareSBOMToolPackages(rows, pins), tc.want...)
		})
	}
}

func requireSBOMDrift(t *testing.T, err error, diagnostics ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected SBOM drift diagnostics %q", diagnostics)
	}
	for _, diagnostic := range diagnostics {
		if !strings.Contains(err.Error(), diagnostic) {
			t.Errorf("missing diagnostic %q in %v", diagnostic, err)
		}
	}
}

func TestSBOMAcceptsUpdatedManifestPin(t *testing.T) {
	sbom := newSBOMFixture(t)
	manifest := filepath.Join(filepath.Dir(sbom), "bundled-tools.json")
	digest := strings.Repeat("1", 64)
	out, err := runScript(t, "", "jq", "--arg", "digest", digest,
		`(.tools[] | select(.name == "board") | .lockfile_sha256) = $digest`, bundledToolManifest)
	if err != nil {
		t.Fatalf("update temporary manifest: %v: %s", err, out)
	}
	must(t, os.WriteFile(manifest, []byte(out), 0o600))
	packages := mergeSBOMTools(t, sbom, manifest)
	must(t, compareSBOMToolPackages(packages, readBundledToolPins(t, manifest)))
	requireSBOMDrift(t, compareSBOMToolPackages(packages, readBundledToolPins(t, bundledToolManifest)),
		"board: unexpected SHA-256 checksum", "board: missing SHA-256 checksum")
}

// The release workflow must run the merge on the SBOM it ships, before the attestation.
func TestReleaseWorkflowMergesBundledToolsIntoSBOM(t *testing.T) {
	pub := jobBlock(t, releaseWorkflow(t), "publish")
	m, a := strings.Index(pub, "scripts/sbom-add-tools.sh"), strings.Index(pub, "attest-build-provenance@")
	if m < 0 || a < 0 || m > a {
		t.Fatal("publish must merge the bundled tools into the SBOM before attesting")
	}
	if !strings.Contains(pub[m:a], "dist/tool-deps.json") {
		t.Error("the merge must include the bundled tools' own dependencies (dist/tool-deps.json)")
	}
	wf := releaseWorkflow(t)
	keep := wf[strings.Index(wf, "name: unsigned-archives"):]
	keep = keep[:strings.Index(keep, "retention-days")]
	if !strings.Contains(keep, "dist/tool-deps.json") {
		t.Error("the build job must pass dist/tool-deps.json to publish with the unsigned archives")
	}
}

func runScript(t *testing.T, stdin string, name string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

type toolDep struct{ Ecosystem, Name, Version string }

// tool-deps.sh reads the Go build info (the fixture is `go version -m` output): the main module is the
// tool itself and is left out, a replaced module is listed as what was linked.
func TestToolDepsListsGoModulesFromBuildInfo(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	fixture, err := os.ReadFile("testdata/go-version-m.txt")
	must(t, err)
	out, err := runScript(t, string(fixture), "../../scripts/tool-deps.sh", "go", "-")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var got []toolDep
	must(t, json.Unmarshal([]byte(out), &got))
	want := []toolDep{
		{"golang", "github.com/a/one", "v0.1.0"},
		{"golang", "github.com/b/fork", "v2.0.1"},
		{"golang", "golang.org/x/sys", "v0.30.0"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("dep %d = %v, want %v", i, got[i], want[i])
		}
	}
	// No build info is an error, never an empty list.
	if out, err := runScript(t, "not a go binary\n", "../../scripts/tool-deps.sh", "go", "-"); err == nil {
		t.Errorf("a binary without build info must fail, got %s", out)
	}
}

func TestToolDepsListsNpmLockfilePackages(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	lock := filepath.Join(t.TempDir(), "package-lock.json")
	must(t, os.WriteFile(lock, []byte(`{"lockfileVersion":3,"packages":{"":{"name":"root"},"node_modules/left":{"version":"1.0.0"},"node_modules/left/node_modules/@s/inner":{"version":"2.1.0"}}}`), 0o600))
	out, err := runScript(t, "", "../../scripts/tool-deps.sh", "npm", lock)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var got []toolDep
	must(t, json.Unmarshal([]byte(out), &got))
	if len(got) != 2 || got[0] != (toolDep{"npm", "@s/inner", "2.1.0"}) || got[1] != (toolDep{"npm", "left", "1.0.0"}) {
		t.Fatalf("got %v", got)
	}
}

// With a tool-deps file, every dependency becomes a package with a purl and a DEPENDENCY_OF relationship to its
// tool, and running the merge again does not duplicate anything.
func TestSBOMIncludesTheBundledToolsOwnDependencies(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	dir := t.TempDir()
	sbom, deps := filepath.Join(dir, "sbom.json"), filepath.Join(dir, "tool-deps.json")
	must(t, os.WriteFile(sbom, []byte(`{"spdxVersion":"SPDX-2.3","packages":[{"name":"example.com/mod","versionInfo":"v1.0.0"}],"relationships":[{"spdxElementId":"SPDXRef-DOCUMENT","relationshipType":"DESCRIBES","relatedSpdxElement":"SPDXRef-x"}]}`), 0o600))
	must(t, os.WriteFile(deps, []byte(`{"bd":[{"ecosystem":"golang","name":"github.com/a/one","version":"v0.1.0"}],"board":[{"ecosystem":"npm","name":"@s/inner","version":"2.1.0"}]}`), 0o600))
	for i := 0; i < 2; i++ {
		if out, err := exec.Command("../../scripts/sbom-add-tools.sh", sbom, "../../bundled-tools.json", deps).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	var doc struct {
		Packages []struct {
			SPDXID, Name, VersionInfo, Comment string
			ExternalRefs                       []struct{ ReferenceLocator string }
		}
		Relationships []struct{ SpdxElementId, RelationshipType, RelatedSpdxElement string }
	}
	b, err := os.ReadFile(sbom)
	must(t, err)
	must(t, json.Unmarshal(b, &doc))
	purls := map[string]string{} // purl -> comment
	for _, p := range doc.Packages {
		if strings.HasPrefix(p.Comment, "bundled tool dependency of ") {
			if len(p.ExternalRefs) != 1 {
				t.Fatalf("%s: want one purl, got %v", p.Name, p.ExternalRefs)
			}
			purls[p.ExternalRefs[0].ReferenceLocator] = p.Comment
		}
	}
	if len(purls) != 2 || purls["pkg:golang/github.com/a/one@v0.1.0"] != "bundled tool dependency of bd" || purls["pkg:npm/%40s/inner@2.1.0"] != "bundled tool dependency of board" {
		t.Errorf("tool dependency packages = %v", purls)
	}
	var rel, kept int
	for _, r := range doc.Relationships {
		switch {
		case r.RelationshipType == "DEPENDENCY_OF" && (r.RelatedSpdxElement == "SPDXRef-BundledTool-bd" || r.RelatedSpdxElement == "SPDXRef-BundledTool-board"):
			rel++
		case r.RelationshipType == "DESCRIBES":
			kept++
		}
	}
	if rel != 2 || kept != 1 {
		t.Errorf("relationships: %d DEPENDENCY_OF (want 2), %d original kept (want 1): %+v", rel, kept, doc.Relationships)
	}
}

// Every Go tool and the Board CLI in the manifest says how its dependencies are listed; abtop (Rust) cannot.
func TestManifestSaysWhichToolsListTheirDependencies(t *testing.T) {
	var pins struct {
		Tools []struct {
			Name     string
			SbomDeps string `json:"sbom_deps"`
		}
	}
	pb, err := os.ReadFile("../../bundled-tools.json")
	must(t, err)
	must(t, json.Unmarshal(pb, &pins))
	want := map[string]string{"bd": "go-buildinfo", "lambe": "go-buildinfo", "beads-lease": "go-buildinfo", "board": "npm-lockfile", "abtop": ""}
	for _, tl := range pins.Tools {
		if w, ok := want[tl.Name]; !ok || tl.SbomDeps != w {
			t.Errorf("tool %s: sbom_deps %q, want %q", tl.Name, tl.SbomDeps, w)
		}
	}
}
