package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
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

// workflowStep returns the position and body of the step that uses an action or runs a command.
func workflowStep(t *testing.T, job, identifier string) (int, string) {
	t.Helper()
	const stepStart = "\n      - "
	preamble, steps, _ := strings.Cut(job, stepStart)
	offset := len(preamble)
	for _, body := range strings.Split(steps, stepStart) {
		if strings.Contains(body, identifier) {
			return offset, "      - " + body
		}
		offset += len(stepStart) + len(body)
	}
	t.Fatalf("no step matching %q", strings.TrimSpace(identifier))
	return 0, ""
}

func allowsStepFailure(step string) bool {
	return strings.Contains(step, "\n        continue-on-error:") &&
		!strings.Contains(step+"\n", "\n        continue-on-error: false\n")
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
	checksumsIndex, _ := workflowStep(t, pub, "\n          sha256sum \"${archives[@]}\"")
	attestIndex, attest := workflowStep(t, pub, "\n        uses: actions/attest-build-provenance@")
	publishIndex, publish := workflowStep(t, pub, "\n          gh release create ")
	if !(checksumsIndex < attestIndex && attestIndex < publishIndex) {
		t.Fatal("publish must write SHA256SUMS, then attest, then create the release")
	}

	const sbomAsset = "dist/*_sbom.spdx.json"
	_, subjects, found := strings.Cut(attest, "\n          subject-path: |\n")
	if !found {
		t.Fatal("the provenance action must have an explicit subject-path")
	}
	for _, want := range []string{"dist/*.tar.gz", "dist/*.deb", "dist/*.rpm", "dist/*.dmg", "dist/SHA256SUMS", sbomAsset} {
		if !slices.Contains(strings.Split(subjects, "\n"), "            "+want) {
			t.Errorf("attestation subjects lack %s", want)
		}
	}

	assets := regexp.MustCompile(`(?m)^          assets=\(([^)\n]*)\)$`).FindStringSubmatch(publish)
	if len(assets) == 0 || !strings.Contains(publish, "gh release create \"v$VERSION\" \"${assets[@]}\"") {
		t.Fatal("release creation must upload the assets array")
	}
	for _, want := range []string{sbomAsset, "dist/*.deb", "dist/*.rpm"} {
		if !slices.Contains(strings.Fields(assets[1]), want) {
			t.Errorf("the release assets lack %s", want)
		}
	}

	// With no status function in these conditions, GitHub Actions applies its implicit success() check.
	const releaseCondition = "\n        if: github.event_name == 'push' || inputs.publish\n"
	for _, step := range []string{attest, publish} {
		if !strings.Contains(step+"\n", releaseCondition) {
			t.Errorf("%s must require prior success and skip dispatch dry runs", strings.SplitN(step, "\n", 2)[0])
		}
	}
}

func TestReleaseWorkflowPublishAttachesLinuxPackagesWithOrWithoutAppcast(t *testing.T) {
	publish := jobBlock(t, releaseWorkflow(t), "publish")
	_, step := workflowStep(t, publish, "name: publish\n")
	_, script, ok := strings.Cut(step, "        run: |\n")
	if !ok {
		t.Fatal("missing publish script")
	}
	script, _, _ = strings.Cut(script, "\n      #")

	for _, tc := range []struct {
		name    string
		version string
		app     string
	}{
		{name: "prerelease without app", version: "1.2.3-rc.1", app: "false"},
		{name: "stable with app", version: "1.2.3", app: "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			must(t, os.Mkdir(filepath.Join(dir, "dist"), 0o755))
			must(t, os.WriteFile(filepath.Join(dir, "CHANGELOG.md"), nil, 0o644))
			must(t, os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/bash\nprintf '%s\\n' \"$@\"\n"), 0o755))

			prefix := "abacus_" + tc.version + "_linux_"
			packages := []string{
				"dist/" + prefix + "amd64.deb", "dist/" + prefix + "amd64.rpm",
				"dist/" + prefix + "arm64.deb", "dist/" + prefix + "arm64.rpm",
			}
			for _, path := range packages {
				must(t, os.WriteFile(filepath.Join(dir, path), []byte(path), 0o644))
			}
			if tc.app == "true" {
				must(t, os.WriteFile(filepath.Join(dir, "dist", "appcast.xml"), []byte("<rss/>"), 0o644))
			}

			cmd := exec.Command("bash", "--noprofile", "--norc", "-eo", "pipefail", "-c", script)
			cmd.Dir = dir
			cmd.Env = []string{
				"PATH=" + dir + ":" + os.Getenv("PATH"), "HOME=" + dir,
				"VERSION=" + tc.version, "APP=" + tc.app, "SIGNED=true", "GITHUB_SHA=test-sha",
			}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("publish failed: %v\n%s", err, out)
			}
			args := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
			if len(args) < 3 || !slices.Equal(args[:3], []string{"release", "create", "v" + tc.version}) {
				t.Fatalf("expected gh release create for v%s, got %q", tc.version, args)
			}
			for _, asset := range packages {
				if !slices.Contains(args, asset) {
					t.Errorf("missing Linux package %s in %q", asset, args)
				}
			}
			if hasAppcast := slices.Contains(args, "dist/appcast.xml"); hasAppcast != (tc.app == "true") {
				t.Errorf("appcast presence = %t with APP=%s in %q", hasAppcast, tc.app, args)
			}
		})
	}
}

func TestReleaseWorkflowVerifiesLinuxPackagesBeforePublishing(t *testing.T) {
	wf := releaseWorkflow(t)
	build := jobBlock(t, wf, "build")
	setup, _ := workflowStep(t, build, "uses: actions/setup-go@")
	install, installStep := workflowStep(t, build, "go install github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.48.0")
	pkg, packageStep := workflowStep(t, build, "scripts/package-release.sh")
	archiveAmd, _ := workflowStep(t, build, "name: verify the linux/amd64 archive")
	verifyAmd, amdStep := workflowStep(t, build, `run: scripts/verify-linux-packages.sh "$VERSION" amd64 dist`)
	upload, uploadStep := workflowStep(t, build, "name: linux-packages")
	if !(setup < install && install < pkg && pkg < archiveAmd && archiveAmd < verifyAmd && verifyAmd < upload) {
		t.Fatal("build must install nFPM, build assets, verify the amd64 archive and packages, then upload")
	}
	for _, step := range []string{installStep, packageStep, amdStep, uploadStep} {
		if !strings.Contains(step, "steps.exists.outputs.exists != 'true'") || allowsStepFailure(step) {
			t.Errorf("release guard or failure gate is missing from %q", strings.SplitN(step, "\n", 2)[0])
		}
	}
	for _, want := range []string{`>> "$GITHUB_PATH"`, "--linux-packages", "rm -rf -- dist",
		"uses: actions/upload-artifact@", "dist/*.deb", "dist/*.rpm", "if-no-files-found: error"} {
		if !strings.Contains(installStep+packageStep+uploadStep, want) {
			t.Errorf("build package handling lacks %q", want)
		}
	}

	arm := jobBlock(t, wf, "verify-arm64")
	armArchives, _ := workflowStep(t, arm, "name: unsigned-archives")
	armPackages, armDownload := workflowStep(t, arm, "name: linux-packages")
	archiveArm, _ := workflowStep(t, arm, "name: verify the linux/arm64 archive")
	verifyArm, armStep := workflowStep(t, arm, `run: scripts/verify-linux-packages.sh "$VERSION" arm64 dist`)
	if !strings.Contains(arm, "runs-on: ubuntu-24.04-arm") || !strings.Contains(arm, "needs: build") ||
		armArchives >= archiveArm || armPackages >= verifyArm || archiveArm >= verifyArm || allowsStepFailure(armStep) {
		t.Fatal("verify-arm64 must download and verify the archive and packages on a native runner")
	}

	pub := jobBlock(t, wf, "publish")
	pubDownload, pubDownloadStep := workflowStep(t, pub, "name: linux-packages")
	checksums, _ := workflowStep(t, pub, "name: checksums")
	if pubDownload >= checksums || !strings.Contains(pub, "needs.verify-arm64.result == 'success'") {
		t.Fatal("publish must wait for arm64 verification and download packages before calculating checksums")
	}
	for _, step := range []string{armDownload, pubDownloadStep} {
		if !strings.Contains(step, "uses: actions/download-artifact@") || !strings.Contains(step, "path: dist") {
			t.Errorf("packages must be downloaded alongside the archives in dist: %s", step)
		}
	}
}

func TestReleaseWorkflowChecksumsRequireExactlyFourLinuxPackages(t *testing.T) {
	publish := jobBlock(t, releaseWorkflow(t), "publish")
	_, step := workflowStep(t, publish, "name: checksums")
	_, script, ok := strings.Cut(step, "        run: |\n")
	if !ok {
		t.Fatal("missing checksum script")
	}
	// The final step text can contain YAML comments after the run block.
	script, _, _ = strings.Cut(script, "\n      #")
	archives := []string{
		"abacus_1.2.3-rc.1_darwin_amd64.tar.gz", "abacus_1.2.3-rc.1_darwin_arm64.tar.gz",
		"abacus_1.2.3-rc.1_linux_amd64.tar.gz", "abacus_1.2.3-rc.1_linux_arm64.tar.gz",
	}
	packages := []string{
		"abacus_1.2.3-rc.1_linux_amd64.deb", "abacus_1.2.3-rc.1_linux_amd64.rpm",
		"abacus_1.2.3-rc.1_linux_arm64.deb", "abacus_1.2.3-rc.1_linux_arm64.rpm",
	}
	for _, tc := range []struct {
		name    string
		omit    string
		empty   string
		extra   string
		wantErr string
	}{
		{name: "all required packages"},
		{name: "missing", omit: packages[0], wantErr: "expected exactly 4 Linux packages"},
		{name: "empty", empty: packages[1], wantErr: "missing or empty Linux package"},
		{name: "extra", extra: "unexpected.rpm", wantErr: "expected exactly 4 Linux packages"},
		{name: "wrong name", omit: packages[2], extra: "wrong_version.deb", wantErr: "missing or empty Linux package"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dist := filepath.Join(dir, "dist")
			must(t, os.Mkdir(dist, 0o755))
			for _, name := range append(slices.Concat(archives, packages), tc.extra) {
				if name == "" || name == tc.omit {
					continue
				}
				content := []byte(name)
				if name == tc.empty {
					content = nil
				}
				must(t, os.WriteFile(filepath.Join(dist, name), content, 0o644))
			}
			cmd := exec.Command("bash", "-e", "-o", "pipefail", "-c", script)
			cmd.Dir = dir
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "VERSION=1.2.3-rc.1", "APP=false"}
			out, err := cmd.CombinedOutput()
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(string(out), tc.wantErr) {
					t.Fatalf("expected %q, got %v\n%s", tc.wantErr, err, out)
				}
				return
			}
			if err != nil {
				t.Fatalf("checksums failed: %v\n%s", err, out)
			}
			manifest, err := os.ReadFile(filepath.Join(dist, "SHA256SUMS"))
			must(t, err)
			lines := strings.Split(strings.TrimSpace(string(manifest)), "\n")
			if len(lines) != len(archives)+len(packages) {
				t.Fatalf("expected one checksum per archive and package, got %q", manifest)
			}
			for _, name := range packages {
				if !strings.Contains(string(manifest), "  "+name+"\n") || !strings.Contains(string(out), name+": OK\n") {
					t.Errorf("missing verified checksum for %s", name)
				}
			}
		})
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
		"ABACUS_ARCHIVE_DIR=",                   // the shipped engines (both darwin archives), not another build
		"app-dmg-output: ${{ env.ABACUS_DMG }}", // helper, app, dmg signed in that order by sign-macos.sh
		"verify-native.sh \"$ABACUS_DMG\"",      // stapler validate, codesign --deep --strict, spctl exec
		"name: signed-mac-dmg",
		"ABACUS_EXPECT_UNIVERSAL",       // arm64 and x86_64 slices required, in the app and the helper
		"Abacus-$VERSION-universal.dmg", // the one disk image for both architectures
	} {
		if !strings.Contains(job, want) {
			t.Errorf("mac-app lacks %q", want)
		}
	}
	if strings.Contains(job, "inputs.publish") || strings.Contains(job, "gh release") {
		t.Error("mac-app must not depend on or perform publishing")
	}
	if strings.Contains(wf, "arm64.dmg") {
		t.Error("the only disk image is the universal one; no workflow step may name an arm64 image")
	}
	pub := jobBlock(t, wf, "publish")
	for _, want := range []string{"mac-app", "name: signed-mac-dmg", "Abacus-${VERSION}-universal.dmg", "dist/*.dmg"} {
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
		"gh release download", "PREVIOUS_DMG_DIR", "appcast/*.delta", // the earlier images in, the deltas out
	} {
		if !strings.Contains(job, want) {
			t.Errorf("appcast lacks %q", want)
		}
	}
	if strings.Contains(job, "inputs.publish") || strings.Contains(job, "gh release create") {
		t.Error("appcast must not depend on or perform publishing")
	}
	if n := strings.Count(wf, "SPARKLE_ED_PRIVATE_KEY:"); n != 1 || strings.Count(wf, "secrets.SPARKLE_ED_PRIVATE_KEY") != 1 {
		t.Error("the Sparkle private key must be referenced exactly once, in the appcast job")
	}
	pub := jobBlock(t, wf, "publish")
	for _, want := range []string{"appcast", "name: appcast", "dist/appcast.xml", "dist/*.delta", `${deltas[@]+"${deltas[@]}"} > SHA256SUMS`} {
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
	if !strings.Contains(att, "dist/appcast.xml") || !strings.Contains(att, "dist/*.delta") {
		t.Error("the appcast and the delta updates must be attested")
	}
	if !strings.Contains(pub[strings.Index(pub, "assets=("):], "dist/*.delta") {
		t.Error("the delta updates must be release assets")
	}
	// Deltas are a bonus: finding no earlier image or none that works must warn, never fail the release.
	step := job[strings.Index(job, "earlier disk images for delta updates"):strings.Index(job, "sign the disk image")]
	if !strings.Contains(step, "::warning") || strings.Contains(step, "exit 1") {
		t.Error("the step that fetches earlier images must warn and never fail")
	}
}

func TestVerifyNativeRequiresDeveloperIDOrigin(t *testing.T) {
	b, err := os.ReadFile("../../apps/mac/scripts/verify-native.sh")
	must(t, err)
	for _, want := range []string{"stapler validate", "codesign --verify --deep --strict", "spctl -a -t exec", "origin=Developer ID Application", "Sparkle.framework", "SUFeedURL", "SUPublicEDKey", "ABACUS_EXPECT_UNIVERSAL", "for a in arm64 x86_64", "arch -x86_64"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("verify-native.sh lacks %q", want)
		}
	}
}

// The macOS archive acceptance script runs on the sign-macos runner after the archives are signed and
// verified and before they are uploaded, and a failure there blocks publish.
func TestReleaseWorkflowRunsMacAcceptanceBeforePublish(t *testing.T) {
	wf := releaseWorkflow(t)
	job := jobBlock(t, wf, "sign-macos")
	sign, reArchive := strings.Index(job, "uses: ./.github/actions/sign-and-notarize"), strings.Index(job, "name: re-archive the signed directories")
	verify, acc, keep := strings.Index(job, "name: verify the signed archives"), strings.Index(job, "scripts/release-acceptance-macos.sh"), strings.Index(job, "name: keep the signed archives")
	if sign < 0 || !(sign < reArchive && reArchive < verify && verify < acc && acc < keep) {
		t.Fatal("sign-macos must sign, re-archive, verify, run the acceptance script, then upload")
	}
	step := job[acc:keep]
	for _, want := range []string{"signed/", "--signed", "darwin_arm64"} {
		if !strings.Contains(job[strings.LastIndex(job[:acc], "- name:"):keep], want) {
			t.Errorf("acceptance step lacks %q", want)
		}
	}
	if strings.Contains(step, "|| true") || strings.Contains(step, "continue-on-error") {
		t.Error("the acceptance step must fail the job")
	}
	if strings.Contains(job, "continue-on-error") {
		t.Error("sign-macos must not ignore failures")
	}
	pub := jobBlock(t, wf, "publish")
	if !strings.Contains(pub, "needs: [build, sign-macos,") || !strings.Contains(pub, "(needs.sign-macos.result == 'success' || needs.sign-macos.result == 'skipped')") {
		t.Error("publish must wait for sign-macos and run only when it succeeded or was skipped")
	}
	// No extra runner: the acceptance script is not run by any other job.
	if strings.Count(wf, "scripts/release-acceptance-macos.sh") != 1 {
		t.Error("the acceptance script must run once, in sign-macos")
	}
}

// The release app is universal: Swift built for both architectures, the helper is the two shipped engines
// joined with lipo, and each slice must equal the engine in its archive.
func TestPackageNativeBuildsAUniversalAppFromBothShippedEngines(t *testing.T) {
	b, err := os.ReadFile("../../apps/mac/scripts/package-native.sh")
	must(t, err)
	for _, want := range []string{
		"ABACUS_ARCHIVE_DIR", "lipo -create", `archs="arm64 x86_64"`, `ARCHS="$archs"`,
		"abacus_${version}_darwin_$a.tar.gz", `-thin "${pair%:*}"`, `cmp "$work/slice"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("package-native.sh lacks %q", want)
		}
	}
}

// The build job rebuilds linux/amd64 from a copy of the source and fails when the archive differs.
func TestReleaseWorkflowChecksReproducibilityBeforeUploading(t *testing.T) {
	job := jobBlock(t, releaseWorkflow(t), "build")
	pkg, rep, keep := strings.Index(job, "name: package"), strings.Index(job, "scripts/check-reproducible.sh"), strings.Index(job, "name: keep the archives for the next jobs")
	if pkg < 0 || !(pkg < rep && rep < keep) {
		t.Fatal("build must package, check reproducibility, then upload the archives")
	}
	step := job[strings.LastIndex(job[:rep], "- name:"):rep]
	step += job[rep : rep+strings.Index(job[rep:], "\n      #")]
	if !strings.Contains(step, "steps.exists.outputs.exists != 'true'") || strings.Contains(step, "|| true") || strings.Contains(step, "continue-on-error") {
		t.Error("the reproducibility step must run with the build and fail the job")
	}
	// No second job or runner: only one rebuild.
	if strings.Count(releaseWorkflow(t), "check-reproducible.sh") != 1 {
		t.Error("the reproducibility check must run once")
	}
}
