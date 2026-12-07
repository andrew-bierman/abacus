package release

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func releaseWorkflow(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../.github/workflows/release.yml")
	must(t, err)
	return string(b)
}

// jobBlock returns the text of one top-level job (from "  name:" to the next job).
func jobBlock(t *testing.T, wf, name string) string {
	t.Helper()
	i := strings.Index(wf, "\n  "+name+":\n")
	if i < 0 {
		t.Fatalf("no job %q", name)
	}
	rest := wf[i+1:]
	if j := regexp.MustCompile(`\n  [a-z0-9-]+:\n`).FindStringIndex(rest[1:]); j != nil {
		rest = rest[:j[0]+1]
	}
	return rest
}

func TestReleaseWorkflowActionsArePinnedByCommitSHA(t *testing.T) {
	wf := releaseWorkflow(t)
	uses := regexp.MustCompile(`(?m)^\s*(?:- )?uses: (\S+)`).FindAllStringSubmatch(wf, -1)
	if len(uses) == 0 {
		t.Fatal("no actions found")
	}
	for _, u := range uses {
		if strings.HasPrefix(u[1], "./") {
			continue
		}
		if !regexp.MustCompile(`@[0-9a-f]{40}$`).MatchString(u[1]) {
			t.Errorf("%s is not pinned by commit SHA", u[1])
		}
	}
}

func TestReleaseWorkflowGrantsAttestationPermissionsOnlyToPublish(t *testing.T) {
	wf := releaseWorkflow(t)
	top := wf[strings.Index(wf, "\npermissions:"):strings.Index(wf, "\njobs:")]
	if strings.Contains(top, "id-token") || strings.Contains(top, "attestations") || strings.Contains(top, "contents: write") {
		t.Error("workflow-level permissions must stay read-only")
	}
	for _, job := range []string{"build", "sign-macos", "verify-arm64"} {
		b := jobBlock(t, wf, job)
		if strings.Contains(b, "id-token") || strings.Contains(b, "attestations") || strings.Contains(b, "contents: write") {
			t.Errorf("job %s must not get write or attestation permissions", job)
		}
	}
	pub := jobBlock(t, wf, "publish")
	for _, want := range []string{"contents: write", "id-token: write", "attestations: write"} {
		if !strings.Contains(pub, want) {
			t.Errorf("publish lacks %q", want)
		}
	}
}

func TestReleaseWorkflowAttestsFinalFilesBeforePublishingAndNeverOnADryRun(t *testing.T) {
	pub := jobBlock(t, releaseWorkflow(t), "publish")
	cks, att, rel := strings.Index(pub, "name: checksums"), strings.Index(pub, "attest-build-provenance@"), strings.Index(pub, "gh release create")
	if cks < 0 || att < 0 || rel < 0 || !(cks < att && att < rel) {
		t.Fatal("publish must write SHA256SUMS, then attest, then create the release")
	}
	step := pub[att:]
	step = step[:strings.Index(step, "- name: publish")]
	for _, want := range []string{"dist/*.tar.gz", "dist/SHA256SUMS", "_sbom.spdx.json"} {
		if !strings.Contains(step, want) {
			t.Errorf("attestation subjects lack %s", want)
		}
	}
	pre := pub[strings.LastIndex(pub[:att], "- name:"):att]
	if !strings.Contains(pre, "github.event_name == 'push' || inputs.publish") {
		t.Error("attestation must run only when publishing (a dispatch dry run never attests)")
	}
	if !strings.Contains(pub[strings.Index(pub, "assets=("):], "dist/*_sbom.spdx.json") {
		t.Error("the SBOM must be a release asset")
	}
}
