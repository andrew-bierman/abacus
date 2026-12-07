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
	for _, job := range []string{"build", "sign-macos", "mac-app", "appcast", "verify-arm64"} {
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
	for _, want := range []string{"dist/*.tar.gz", "dist/*.dmg", "dist/SHA256SUMS", "_sbom.spdx.json"} {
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

func TestReleaseWorkflowMacAppJob(t *testing.T) {
	wf := releaseWorkflow(t)
	job := jobBlock(t, wf, "mac-app")
	for _, want := range []string{
		"needs.build.outputs.signing == 'true'", // only with signing secrets
		"needs.build.outputs.exists != 'true'",
		"runs-on: macos-15", // Apple silicon
		"contents: read",
		"ABACUS_ARCHIVE=",                       // the shipped engine, not another build
		"app-dmg-output: ${{ env.ABACUS_DMG }}", // helper, app, dmg signed in that order by sign-macos.sh
		"verify-native.sh \"$ABACUS_DMG\"",      // stapler validate, codesign --deep --strict, spctl exec
		"name: signed-mac-dmg",
	} {
		if !strings.Contains(job, want) {
			t.Errorf("mac-app lacks %q", want)
		}
	}
	if strings.Contains(job, "inputs.publish") || strings.Contains(job, "gh release") {
		t.Error("mac-app must not depend on or perform publishing")
	}
	pub := jobBlock(t, wf, "publish")
	for _, want := range []string{"mac-app", "name: signed-mac-dmg", "Abacus-${VERSION}-arm64.dmg", "dist/*.dmg"} {
		if !strings.Contains(pub, want) {
			t.Errorf("publish lacks %q", want)
		}
	}
	if !strings.Contains(pub, `"${dmgs[@]}"`) || strings.Index(pub, "sha256sum \"${archives[@]}\"") < 0 {
		t.Error("SHA256SUMS must cover the disk image")
	}
}

func TestReleaseWorkflowAppcastJob(t *testing.T) {
	wf := releaseWorkflow(t)
	job := jobBlock(t, wf, "appcast")
	for _, want := range []string{
		"needs: [build, mac-app]", "needs.mac-app.result == 'success'", // only with the signed image
		"runs-on: macos-15", "contents: read",
		"name: signed-mac-dmg",           // signs the exact notarized image that ships
		"secrets.SPARKLE_ED_PRIVATE_KEY", // the private key reaches only this job
		"scripts/make-appcast.sh",        // generate_appcast, release notes from CHANGELOG.md, then verify-appcast.sh
		"name: appcast",
	} {
		if !strings.Contains(job, want) {
			t.Errorf("appcast lacks %q", want)
		}
	}
	if strings.Contains(job, "inputs.publish") || strings.Contains(job, "gh release") {
		t.Error("appcast must not depend on or perform publishing")
	}
	if n := strings.Count(wf, "SPARKLE_ED_PRIVATE_KEY:"); n != 1 || strings.Count(wf, "secrets.SPARKLE_ED_PRIVATE_KEY") != 1 {
		t.Error("the Sparkle private key must be referenced exactly once, in the appcast job")
	}
	pub := jobBlock(t, wf, "publish")
	for _, want := range []string{"appcast", "name: appcast", "dist/appcast.xml"} {
		if !strings.Contains(pub, want) {
			t.Errorf("publish lacks %q", want)
		}
	}
	if strings.Contains(pub, "SPARKLE_ED_PRIVATE_KEY") {
		t.Error("publish must never see the Sparkle private key")
	}
	// attested with the other files, and attached in the same `gh release create` as the image
	att := pub[strings.Index(pub, "attest-build-provenance@"):]
	att = att[:strings.Index(att, "- name: publish")]
	if !strings.Contains(att, "dist/appcast.xml") {
		t.Error("the appcast must be attested")
	}
	if !strings.Contains(pub[strings.Index(pub, "assets=("):], "dist/appcast.xml") {
		t.Error("the appcast must be a release asset")
	}
}

func TestVerifyNativeRequiresDeveloperIDOrigin(t *testing.T) {
	b, err := os.ReadFile("../../apps/mac/scripts/verify-native.sh")
	must(t, err)
	for _, want := range []string{"stapler validate", "codesign --verify --deep --strict", "spctl -a -t exec", "origin=Developer ID Application", "Sparkle.framework", "SUFeedURL", "SUPublicEDKey"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("verify-native.sh lacks %q", want)
		}
	}
}
