package release

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// addonManifest is a pins.json generated from the pins compiled into abacus.
func addonManifest(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "pins.json")
	cmd := exec.Command("go", "run", "./internal/release/cmd/pins")
	cmd.Dir = filepath.Join("..", "..")
	b, err := cmd.Output()
	must(t, err)
	must(t, os.WriteFile(out, b, 0o644))
	return out
}

const addonSPDXPrefix = "SPDXRef-Addon-"
const addonPinComment = "add-on pinned in internal/core/pins.go"

type sbomChecksum struct {
	Algorithm, ChecksumValue string
}

type sbomPackage struct {
	SPDXID, Name, VersionInfo, LicenseDeclared, Comment string
	Checksums                                           []sbomChecksum
}

type addonToolDigestPin struct {
	SHA256 string
}

type addonPin struct {
	Name, Version, License string
	Assets                 map[string]addonToolDigestPin
	BunRuntime             map[string]addonToolDigestPin `json:"bun_runtime"`
	LockfileSHA256         string                        `json:"lockfile_sha256"`
}

func TestSBOMListsEveryAddonTool(t *testing.T) {
	t.Parallel()
	sbom := newSBOMFixture(t)
	pins := readAddonPins(t, addonManifest(t))
	for merge := 1; merge <= 2; merge++ {
		packages := mergeSBOMTools(t, sbom, addonManifest(t))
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

func readAddonPins(t *testing.T, manifest string) []addonPin {
	t.Helper()
	var pins struct{ Tools []addonPin }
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

func compareSBOMToolPackages(packages []sbomPackage, pins []addonPin) error {
	expected := make(map[string]addonPin, len(pins))
	for _, pin := range pins {
		expected[pin.Name] = pin
	}

	seen := make(map[string]bool, len(pins))
	var errs []error
	for _, pkg := range packages {
		if !strings.HasPrefix(pkg.SPDXID, addonSPDXPrefix) && pkg.Comment != addonPinComment {
			continue
		}
		pin, ok := expected[pkg.Name]
		if !ok {
			errs = append(errs, fmt.Errorf("%s: unexpected add-on package", pkg.Name))
			continue
		}
		if seen[pkg.Name] {
			errs = append(errs, fmt.Errorf("%s: duplicate add-on package", pkg.Name))
			continue
		}
		if want := addonSPDXPrefix + pkg.Name; pkg.SPDXID != want {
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
			errs = append(errs, fmt.Errorf("%s: missing add-on package", pin.Name))
		}
	}
	return errors.Join(errs...)
}

func compareSBOMToolChecksums(checksums []sbomChecksum, pin addonPin) error {
	expected := make(map[string]bool)
	for _, assets := range []map[string]addonToolDigestPin{pin.Assets, pin.BunRuntime} {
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

func TestSBOMRejectsAddonToolDrift(t *testing.T) {
	t.Parallel()
	packages := mergeSBOMTools(t, newSBOMFixture(t), addonManifest(t))
	pins := readAddonPins(t, addonManifest(t))
	must(t, compareSBOMToolPackages(packages, pins))
	bd := slices.IndexFunc(packages, func(pkg sbomPackage) bool { return pkg.Name == "bd" })
	if bd < 0 || len(packages[bd].Checksums) < 2 {
		t.Fatal("fixture needs a bd package with at least two checksums")
	}

	for _, tc := range []struct {
		name string
		edit func([]sbomPackage, int) []sbomPackage
		want string
	}{
		{"missing package", func(rows []sbomPackage, i int) []sbomPackage {
			return slices.Delete(rows, i, i+1)
		}, "bd: missing add-on package"},
		{"unexpected package", func(rows []sbomPackage, i int) []sbomPackage {
			extra := rows[i]
			extra.Name, extra.SPDXID, extra.Comment = "extra", addonSPDXPrefix+"extra", ""
			return append(rows, extra)
		}, "extra: unexpected add-on package"},
		{"duplicate package", func(rows []sbomPackage, i int) []sbomPackage {
			return append(rows, rows[i])
		}, "bd: duplicate add-on package"},
		{"noncanonical ID", func(rows []sbomPackage, i int) []sbomPackage {
			rows[i].SPDXID = "SPDXRef-Board"
			return rows
		}, "bd: SPDXID"},
		{"wrong version", func(rows []sbomPackage, i int) []sbomPackage {
			rows[i].VersionInfo += "-wrong"
			return rows
		}, "bd: versionInfo"},
		{"wrong license", func(rows []sbomPackage, i int) []sbomPackage {
			rows[i].LicenseDeclared = "NOASSERTION"
			return rows
		}, "bd: licenseDeclared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := tc.edit(slices.Clone(packages), bd)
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
		}, []string{"bd: missing SHA-256 checksum"}},
		{"extra checksum", func(sums []sbomChecksum) []sbomChecksum {
			return append(sums, unpinned)
		}, []string{"bd: unexpected SHA-256 checksum"}},
		{"wrong checksum", func(sums []sbomChecksum) []sbomChecksum {
			sums[0] = unpinned
			return sums
		}, []string{"bd: unexpected SHA-256 checksum", "bd: missing SHA-256 checksum"}},
		{"wrong algorithm", func(sums []sbomChecksum) []sbomChecksum {
			sums[0].Algorithm = "SHA1"
			return sums
		}, []string{fmt.Sprintf("bd: checksum %q algorithm = \"SHA1\", want SHA256", packages[bd].Checksums[0].ChecksumValue)}},
		{"extra duplicate checksum", func(sums []sbomChecksum) []sbomChecksum {
			return append(sums, sums[0])
		}, []string{"bd: duplicate SHA-256 checksum"}},
		{"duplicate checksum replaces a pin", func(sums []sbomChecksum) []sbomChecksum {
			sums[0] = sums[1]
			return sums
		}, []string{"bd: duplicate SHA-256 checksum", "bd: missing SHA-256 checksum"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := slices.Clone(packages)
			rows[bd].Checksums = tc.edit(slices.Clone(rows[bd].Checksums))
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
	t.Parallel()
	sbom := newSBOMFixture(t)
	manifest := filepath.Join(filepath.Dir(sbom), "pins.json")
	digest := strings.Repeat("1", 64)
	out, err := runScript(t, "", "jq", "--arg", "digest", digest,
		`(.tools[] | select(.name == "bd") | .assets["linux-amd64"].sha256) = $digest`, addonManifest(t))
	if err != nil {
		t.Fatalf("update temporary manifest: %v: %s", err, out)
	}
	must(t, os.WriteFile(manifest, []byte(out), 0o600))
	packages := mergeSBOMTools(t, sbom, manifest)
	must(t, compareSBOMToolPackages(packages, readAddonPins(t, manifest)))
	requireSBOMDrift(t, compareSBOMToolPackages(packages, readAddonPins(t, addonManifest(t))),
		"bd: unexpected SHA-256 checksum", "bd: missing SHA-256 checksum")
}

// The release workflow must run the merge on the SBOM it ships, before the attestation.
func TestReleaseWorkflowMergesAddonToolsIntoSBOM(t *testing.T) {
	t.Parallel()
	wf := releaseWorkflow(t)
	pub := jobBlock(t, wf, "publish")
	generatorIndex, generator := workflowStep(t, pub, "\n        uses: anchore/sbom-action@")
	mergeIndex, merge := workflowStep(t, pub, "\n        run: scripts/sbom-add-tools.sh ")
	attestIndex, _ := workflowStep(t, pub, "\n        uses: actions/attest-build-provenance@")
	publishIndex, _ := workflowStep(t, pub, "\n          gh release create ")
	if !(generatorIndex < mergeIndex && mergeIndex < attestIndex && mergeIndex < publishIndex) {
		t.Fatal("publish must generate and merge the SBOM before attesting or publishing it")
	}

	const version = "${{ needs.build.outputs.version }}"
	for _, want := range []string{
		"format: spdx-json\n",
		"output-file: dist/abacus_" + version + "_sbom.spdx.json\n",
		"upload-artifact: false\n",
		"upload-release-assets: false\n",
	} {
		if !strings.Contains(generator+"\n", want) {
			t.Errorf("SBOM generator lacks %q", strings.TrimSpace(want))
		}
	}
	if !strings.Contains(pub[:generatorIndex], "\n      VERSION: "+version+"\n") {
		t.Error("the merge must use the same build version as the generator")
	}

	const mergeCommand = "run: scripts/sbom-add-tools.sh \"dist/abacus_${VERSION}_sbom.spdx.json\" dist/pins.json"
	if !strings.Contains(merge+"\n", "\n        "+mergeCommand+"\n") {
		t.Errorf("the merge must take the generated SPDX path and dist/pins.json with %q", mergeCommand)
	}
	if strings.Contains(merge, "\n        if:") || allowsStepFailure(merge) {
		t.Error("the SBOM merge must run unconditionally and its failure must block publication")
	}

	_, upload := workflowStep(t, jobBlock(t, wf, "build"), "\n        uses: actions/upload-artifact@")
	if !strings.Contains(upload, "\n          name: unsigned-archives\n") ||
		!strings.Contains(upload, "\n            dist/pins.json\n") {
		t.Error("the build job must pass dist/pins.json to publish with the unsigned archives")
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
	t.Parallel()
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
	t.Parallel()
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
func TestSBOMIncludesTheAddonToolsOwnDependencies(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	dir := t.TempDir()
	sbom, deps := filepath.Join(dir, "sbom.json"), filepath.Join(dir, "tool-deps.json")
	const moduleID = "SPDXRef-Abacus"
	module := map[string]any{
		"SPDXID":           moduleID,
		"name":             "example.com/mod",
		"versionInfo":      "v1.0.0",
		"downloadLocation": "https://example.com/mod",
		"filesAnalyzed":    false,
	}
	describes := map[string]any{
		"spdxElementId":      "SPDXRef-DOCUMENT",
		"relationshipType":   "DESCRIBES",
		"relatedSpdxElement": moduleID,
	}
	original, err := json.Marshal(map[string]any{
		"spdxVersion":   "SPDX-2.3",
		"packages":      []map[string]any{module},
		"relationships": []map[string]any{describes},
	})
	must(t, err)
	must(t, os.WriteFile(sbom, original, 0o600))
	must(t, os.WriteFile(deps, []byte(`{"bd":[{"ecosystem":"golang","name":"github.com/a/one","version":"v0.1.0"}],"board":[{"ecosystem":"npm","name":"@s/inner","version":"2.1.0"}]}`), 0o600))
	want := []struct{ id, name, version, tool, purl string }{
		{"SPDXRef-ToolDep-bd-golang-github.com-a-one-v0.1.0", "github.com/a/one", "v0.1.0", "bd", "pkg:golang/github.com/a/one@v0.1.0"},
		{"SPDXRef-ToolDep-board-npm--s-inner-2.1.0", "@s/inner", "2.1.0", "board", "pkg:npm/%40s/inner@2.1.0"},
	}

	for _, merge := range []string{"first merge", "second merge"} {
		if out, err := runScript(t, "", "../../scripts/sbom-add-tools.sh", sbom, addonManifest(t), deps); err != nil {
			t.Fatalf("%s: %v: %s", merge, err, out)
		}
		t.Run(merge, func(t *testing.T) {
			var doc struct {
				Packages, Relationships []map[string]any
			}
			b, err := os.ReadFile(sbom)
			must(t, err)
			must(t, json.Unmarshal(b, &doc))

			packages := make(map[string][]map[string]any)
			var depCount int
			for _, p := range doc.Packages {
				id, _ := p["SPDXID"].(string)
				comment, _ := p["comment"].(string)
				packages[id] = append(packages[id], p)
				if strings.HasPrefix(id, "SPDXRef-ToolDep-") || strings.HasPrefix(comment, "add-on dependency of ") {
					depCount++
				}
			}
			if got := packages[moduleID]; len(got) != 1 || !reflect.DeepEqual(got[0], module) {
				t.Errorf("original Go module package = %v, want exactly %v", got, module)
			}
			if depCount != len(want) {
				t.Errorf("tool dependency packages = %d, want %d", depCount, len(want))
			}

			relationships := make(map[string][]map[string]any)
			for _, r := range doc.Relationships {
				source, _ := r["spdxElementId"].(string)
				relationships[source] = append(relationships[source], r)
			}
			if got := relationships["SPDXRef-DOCUMENT"]; len(got) != 1 || !reflect.DeepEqual(got[0], describes) {
				t.Errorf("original Go module relationship = %v, want exactly %v", got, describes)
			}
			if len(doc.Relationships) != 1+len(want) {
				t.Errorf("total relationships = %d, want %d", len(doc.Relationships), 1+len(want))
			}

			for _, dep := range want {
				toolID := "SPDXRef-Addon-" + dep.tool
				if len(packages[toolID]) != 1 {
					t.Errorf("want exactly one add-on package with ID %s, got %v", toolID, packages[toolID])
				}
				wantRelationship := map[string]any{
					"spdxElementId":      dep.id,
					"relationshipType":   "DEPENDENCY_OF",
					"relatedSpdxElement": toolID,
				}
				if got := relationships[dep.id]; len(got) != 1 || !reflect.DeepEqual(got[0], wantRelationship) {
					t.Errorf("%s relationships = %v, want exactly %v", dep.id, got, wantRelationship)
				}

				got := packages[dep.id]
				if len(got) != 1 {
					t.Errorf("want exactly one dependency package with ID %s, got %v", dep.id, got)
					continue
				}
				p := got[0]
				if p["name"] != dep.name || p["versionInfo"] != dep.version || p["comment"] != "add-on dependency of "+dep.tool {
					t.Errorf("%s package = %v, want %s %s as a dependency of %s", dep.id, p, dep.name, dep.version, dep.tool)
				}
				wantRefs := []any{map[string]any{
					"referenceCategory": "PACKAGE-MANAGER",
					"referenceType":     "purl",
					"referenceLocator":  dep.purl,
				}}
				if !reflect.DeepEqual(p["externalRefs"], wantRefs) {
					t.Errorf("%s externalRefs = %v, want exactly %v", dep.id, p["externalRefs"], wantRefs)
				}
			}
		})
	}
}

func TestSBOMMissingExplicitToolDependenciesLeavesOriginalFile(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	dir := t.TempDir()
	sbom := filepath.Join(dir, "sbom.json")
	deps := filepath.Join(dir, "missing-tool-deps.json")
	const original = `{"spdxVersion":"SPDX-2.3","packages":[{"SPDXID":"SPDXRef-Abacus","name":"example.com/mod"}]}`
	must(t, os.WriteFile(sbom, []byte(original), 0o600))

	out, err := runScript(t, "", "../../scripts/sbom-add-tools.sh", sbom, addonManifest(t), deps)
	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() <= 0 {
		t.Errorf("merge with missing %s must exit nonzero, got %v: %s", deps, err, out)
	}
	got, err := os.ReadFile(sbom)
	must(t, err)
	if string(got) != original {
		t.Errorf("failed merge changed the original SBOM: got %q, want %q", got, original)
	}
}

// Every add-on pin carries a version, a repo and a license for the SBOM.
func TestPinsCarrySBOMFields(t *testing.T) {
	t.Parallel()
	var pins struct {
		Tools []struct {
			Name, Version, Repo, License, Kind string
			Assets                              map[string]struct{ SHA256 string }
		}
	}
	b, err := os.ReadFile(addonManifest(t))
	must(t, err)
	must(t, json.Unmarshal(b, &pins))
	if len(pins.Tools) == 0 {
		t.Fatal("no pins")
	}
	for _, tl := range pins.Tools {
		if tl.Version == "" || tl.License == "" {
			t.Errorf("pin %s: version %q license %q", tl.Name, tl.Version, tl.License)
		}
		if tl.Name != "board" && tl.Kind != "script" && len(tl.Assets) == 0 {
			t.Errorf("pin %s: no assets", tl.Name)
		}
	}
}
