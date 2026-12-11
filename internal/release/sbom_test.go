package release

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// The release SBOM must list exactly the bundled tools in bundled-tools.json, with version, license and
// the pinned sha256 values.
func TestSBOMListsEveryBundledTool(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	dir := t.TempDir()
	sbom := filepath.Join(dir, "sbom.json")
	must(t, os.WriteFile(sbom, []byte(`{"spdxVersion":"SPDX-2.3","packages":[{"name":"example.com/mod","versionInfo":"v1.0.0"}]}`), 0o600))
	out, err := exec.Command("../../scripts/sbom-add-tools.sh", sbom, "../../bundled-tools.json").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	// Running it twice must not duplicate the tools.
	if out, err := exec.Command("../../scripts/sbom-add-tools.sh", sbom, "../../bundled-tools.json").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var doc struct {
		Packages []struct {
			Name, VersionInfo, LicenseDeclared string
			Comment                            string
			Checksums                          []struct{ Algorithm, ChecksumValue string }
		}
	}
	b, err := os.ReadFile(sbom)
	must(t, err)
	must(t, json.Unmarshal(b, &doc))
	var pins struct {
		Tools []struct {
			Name, Version, License, Lockfile string
			Assets                           map[string]struct{ Sha256 string }
			BunRuntime                       map[string]struct{ Sha256 string } `json:"bun_runtime"`
			LockfileSha256                   string                             `json:"lockfile_sha256"`
		}
	}
	pb, err := os.ReadFile("../../bundled-tools.json")
	must(t, err)
	must(t, json.Unmarshal(pb, &pins))
	got := map[string][]string{}
	var mod int
	for _, p := range doc.Packages {
		if !strings.HasPrefix(p.Comment, "bundled tool") {
			mod++
			continue
		}
		var s []string
		for _, c := range p.Checksums {
			if c.Algorithm != "SHA256" {
				t.Errorf("%s: unexpected checksum algorithm %s", p.Name, c.Algorithm)
			}
			s = append(s, c.ChecksumValue)
		}
		sort.Strings(s)
		got[p.Name+"|"+p.VersionInfo+"|"+p.LicenseDeclared] = s
	}
	if mod != 1 {
		t.Errorf("Go module packages kept: %d, want 1", mod)
	}
	if len(got) != len(pins.Tools) {
		t.Fatalf("SBOM lists %d bundled tools, bundled-tools.json has %d", len(got), len(pins.Tools))
	}
	for _, tl := range pins.Tools {
		s, ok := got[tl.Name+"|"+tl.Version+"|"+tl.License]
		if !ok {
			t.Errorf("tool %s %s (%s) is not in the SBOM", tl.Name, tl.Version, tl.License)
			continue
		}
		want := map[string]bool{}
		for _, a := range tl.Assets {
			if a.Sha256 != "" {
				want[a.Sha256] = true
			}
		}
		for _, a := range tl.BunRuntime {
			want[a.Sha256] = true
		}
		if tl.LockfileSha256 != "" {
			want[tl.LockfileSha256] = true
		}
		if len(want) == 0 || len(s) != len(want) {
			t.Errorf("tool %s: %d checksums in the SBOM, %d pinned", tl.Name, len(s), len(want))
		}
		for _, v := range s {
			if !want[v] {
				t.Errorf("tool %s: checksum %s is not pinned", tl.Name, v)
			}
		}
	}
}

// The release workflow must run the merge on the SBOM it ships, before the attestation.
func TestReleaseWorkflowMergesBundledToolsIntoSBOM(t *testing.T) {
	wf := releaseWorkflow(t)
	pub := jobBlock(t, wf, "publish")
	generatorIndex, generator := workflowStep(t, pub, "sbom")
	mergeIndex, merge := workflowStep(t, pub, "add the bundled tools and their dependencies to the sbom")
	attestIndex, _ := workflowStep(t, pub, "attest the release files")
	publishIndex, _ := workflowStep(t, pub, "publish")
	if !(generatorIndex < mergeIndex && mergeIndex < attestIndex && mergeIndex < publishIndex) {
		t.Fatal("publish must generate and merge the SBOM before attesting or publishing it")
	}

	const version = "${{ needs.build.outputs.version }}"
	for _, want := range []string{
		"uses: anchore/sbom-action@",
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

	const mergeCommand = "run: scripts/sbom-add-tools.sh \"dist/abacus_${VERSION}_sbom.spdx.json\" bundled-tools.json dist/tool-deps.json"
	if !strings.Contains(merge+"\n", "\n        "+mergeCommand+"\n") {
		t.Errorf("the merge must take the generated SPDX path, bundled-tools.json and dist/tool-deps.json with %q", mergeCommand)
	}
	if strings.Contains(merge, "\n        if:") || allowsStepFailure(merge) {
		t.Error("the SBOM merge must run unconditionally and its failure must block publication")
	}

	_, upload := workflowStep(t, jobBlock(t, wf, "build"), "keep the archives for the next jobs")
	if !strings.Contains(upload, "\n          name: unsigned-archives\n") ||
		!strings.Contains(upload, "\n            dist/tool-deps.json\n") {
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
		if out, err := runScript(t, "", "../../scripts/sbom-add-tools.sh", sbom, "../../bundled-tools.json", deps); err != nil {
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
				if strings.HasPrefix(id, "SPDXRef-ToolDep-") || strings.HasPrefix(comment, "bundled tool dependency of ") {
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
				toolID := "SPDXRef-BundledTool-" + dep.tool
				if len(packages[toolID]) != 1 {
					t.Errorf("want exactly one bundled-tool package with ID %s, got %v", toolID, packages[toolID])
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
				if p["name"] != dep.name || p["versionInfo"] != dep.version || p["comment"] != "bundled tool dependency of "+dep.tool {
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
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	dir := t.TempDir()
	sbom := filepath.Join(dir, "sbom.json")
	deps := filepath.Join(dir, "missing-tool-deps.json")
	const original = `{"spdxVersion":"SPDX-2.3","packages":[{"SPDXID":"SPDXRef-Abacus","name":"example.com/mod"}]}`
	must(t, os.WriteFile(sbom, []byte(original), 0o600))

	out, err := runScript(t, "", "../../scripts/sbom-add-tools.sh", sbom, "../../bundled-tools.json", deps)
	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() <= 0 {
		t.Errorf("merge with missing %s must exit nonzero, got %v: %s", deps, err, out)
	}
	got, err := os.ReadFile(sbom)
	must(t, err)
	if string(got) != original {
		t.Errorf("failed merge changed the original SBOM: got %q, want %q", got, original)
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
