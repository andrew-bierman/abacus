package release

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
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
	pub := jobBlock(t, releaseWorkflow(t), "publish")
	m, a := strings.Index(pub, "scripts/sbom-add-tools.sh"), strings.Index(pub, "attest-build-provenance@")
	if m < 0 || a < 0 || m > a {
		t.Fatal("publish must merge the bundled tools into the SBOM before attesting")
	}
}
