package release

import (
	"crypto/sha256"
	"fmt"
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	for _, want := range []string{"dist/*.tar.gz", "dist/*.dmg", "dist/SHA256SUMS", sbomAsset} {
		if !slices.Contains(strings.Split(subjects, "\n"), "            "+want) {
			t.Errorf("attestation subjects lack %s", want)
		}
	}

	assets := regexp.MustCompile(`(?m)^          assets=\(([^)\n]*)\)$`).FindStringSubmatch(publish)
	if len(assets) == 0 || !slices.Contains(strings.Fields(assets[1]), sbomAsset) ||
		!strings.Contains(publish, "gh release create \"v$VERSION\" \"${assets[@]}\"") {
		t.Error("release creation must upload the merged SBOM from the assets array")
	}

	// With no status function in these conditions, GitHub Actions applies its implicit success() check.
	const releaseCondition = "\n        if: github.event_name == 'push' || inputs.publish\n"
	for _, step := range []string{attest, publish} {
		if !strings.Contains(step+"\n", releaseCondition) {
			t.Errorf("%s must require prior success and skip dispatch dry runs", strings.SplitN(step, "\n", 2)[0])
		}
	}
}

func TestReleaseWorkflowMacAppJob(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	if !strings.Contains(pub[strings.Index(pub, "assets=("):], "dist/appcast.xml") {
		t.Error("the appcast must be a release asset")
	}
}

func TestVerifyNativeRequiresDeveloperIDOrigin(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

// The sign-macos smoke test checksums and unpacks the signed darwin/arm64 archive and runs its own
// binary; a `version` or `status --demo --json` failure fails the job and blocks publish (roadmap
// N8). TestMacOSReleaseAcceptance exercises the inner commands' non-zero exits.
func TestReleaseWorkflowSmokesSignedDarwinArm64Archive(t *testing.T) {
	t.Parallel()
	wf := releaseWorkflow(t)
	job := jobBlock(t, wf, "sign-macos")
	sign := strings.Index(job, "uses: ./.github/actions/sign-and-notarize")
	accIndex, smoke := workflowStep(t, job, "name: release acceptance (darwin/arm64)")
	if sign < 0 || sign >= accIndex {
		t.Fatal("the darwin/arm64 smoke test must run after signing")
	}
	for _, want := range []string{
		`[ "$(uname -m)" = arm64 ]`,
		`name="abacus_${VERSION}_darwin_arm64.tar.gz"`,
		`scripts/release-acceptance-macos.sh "signed/$name" "$RUNNER_TEMP/acceptance.sums" --signed`,
	} {
		if !strings.Contains(smoke, want) {
			t.Errorf("darwin/arm64 smoke step lacks %q", want)
		}
	}
	if allowsStepFailure(smoke) || strings.Contains(smoke, "|| true") {
		t.Error("the darwin/arm64 smoke step must fail the job")
	}
	if strings.Count(wf, "scripts/release-acceptance-macos.sh") != 1 {
		t.Error("the archive smoke test must run exactly once, in sign-macos")
	}
	script, err := os.ReadFile("../../scripts/release-acceptance-macos.sh")
	must(t, err)
	for _, want := range []string{
		`[ "$want" = "${got%% *}" ] || die "checksum mismatch for $name"`,
		`tar -xzf "$archive" -C "$work/extract"`,
		`run_abacus version > "$work/version.txt" || die "abacus version failed`,
		`run_abacus status --demo --json > "$work/status.json"`,
		`|| die "abacus status --demo --json failed`,
		`die "invalid output from abacus status --demo --json for $name"`,
	} {
		if !strings.Contains(string(script), want) {
			t.Errorf("release-acceptance-macos.sh lacks %q", want)
		}
	}
}

// The release app is universal: Swift built for both architectures, the helper is the two shipped engines
// joined with lipo, and each slice must equal the engine in its archive.
func TestPackageNativeBuildsAUniversalAppFromBothShippedEngines(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestReleaseWorkflowLinuxPackagesGatePublish(t *testing.T) {
	t.Parallel()
	wf := releaseWorkflow(t)
	pub := jobBlock(t, wf, "publish")
	stageIndex, stage := workflowStep(t, pub, `verify-release-inputs.sh "$VERSION" dist "$proof" "$SIGNED"`)
	checksumsIndex, checksums := workflowStep(t, pub, "sha256sum --strict -c SHA256SUMS")
	attestIndex, attest := workflowStep(t, pub, "uses: actions/attest-build-provenance@")
	publishIndex, publish := workflowStep(t, pub, "gh release create ")
	if !(stageIndex < checksumsIndex && checksumsIndex < attestIndex && attestIndex < publishIndex) ||
		allowsStepFailure(stage) || allowsStepFailure(checksums) {
		t.Fatal("producer verification and final checksums must gate attestation and publishing")
	}
	if !strings.Contains(pub, "needs: [build, sign-macos, mac-app, appcast, verify-arm64]") ||
		!strings.Contains(pub, "needs.build.result == 'success'") ||
		!strings.Contains(pub, "needs.verify-arm64.result == 'success'") {
		t.Fatal("publishing must require both Linux jobs to succeed")
	}

	for _, target := range []struct{ arch, rpm, job, runner string }{
		{"amd64", "x86_64", "build", "ubuntu-latest"},
		{"arm64", "aarch64", "verify-arm64", "ubuntu-24.04-arm"},
	} {
		job := jobBlock(t, wf, target.job)
		smokeIndex, smoke := workflowStep(t, job, "name: verify the linux/"+target.arch+" archive")
		installIndex, install := workflowStep(t, job, "sudo apt-get install -y -qq rpm")
		verifyIndex, verify := workflowStep(t, job, "scripts/verify-linux-packages.sh")
		uploadIndex, upload := workflowStep(t, job, "name: linux-packages-"+target.arch)
		hash := strings.Index(smoke, `--linux-archive "$VERSION" dist `+target.arch)
		unpack := strings.Index(smoke, "tar -xzf ")
		if !strings.Contains(job, "runs-on: "+target.runner) || hash < 0 || unpack <= hash ||
			!(smokeIndex < installIndex && installIndex < verifyIndex && verifyIndex < uploadIndex) {
			t.Errorf("%s needs a native runner, a checksum before extraction, then packaging and upload", target.job)
		}
		if !strings.Contains(verify, `scripts/package-linux-release.sh "$VERSION" `+target.arch) ||
			!strings.Contains(verify, `--linux-packages "$VERSION" "$packages" `+target.arch) ||
			!strings.Contains(upload, "SHA256SUMS.linux-"+target.arch) ||
			!strings.Contains(pub, "name: linux-packages-"+target.arch) {
			t.Errorf("%s must build, verify, and pass the package pair and its manifest to publish", target.job)
		}
		for _, step := range []string{smoke, install, verify, upload} {
			if allowsStepFailure(step) || (target.job == "build" && !strings.Contains(step, "if: steps.exists.outputs.exists != 'true'")) {
				t.Errorf("step must fail closed and honor the existing release gate: %s", strings.SplitN(step, "\n", 2)[0])
			}
		}
		for _, suffix := range []string{"_linux_" + target.arch + ".deb", "_linux_" + target.rpm + ".rpm"} {
			if !strings.Contains(upload, suffix) ||
				!strings.Contains(checksums, `"abacus_${VERSION}`+suffix+`"`) ||
				!strings.Contains(attest, "dist/abacus_${{ env.VERSION }}"+suffix) ||
				!strings.Contains(publish, `"dist/abacus_${VERSION}`+suffix+`"`) {
				t.Errorf("%s must be uploaded, checksummed, attested, and attached", suffix)
			}
		}
	}

	signed := jobBlock(t, wf, "sign-macos")
	acceptIndex, _ := workflowStep(t, signed, "scripts/release-acceptance-macos.sh")
	digestIndex, _ := workflowStep(t, signed, "> SHA256SUMS.signed-darwin")
	uploadIndex, upload := workflowStep(t, signed, "name: signed-darwin-archives")
	if !(acceptIndex < digestIndex && digestIndex < uploadIndex) ||
		!strings.Contains(upload, "signed/SHA256SUMS.signed-darwin") {
		t.Error("the signed digest manifest must describe the final accepted archives")
	}
}

func TestReleaseWorkflowVerifiesProducerDigests(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bash", "sha256sum", "awk"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is required for the Linux release verifier", tool)
		}
	}

	const version = "9.87.6-rc.1"
	archs := []string{"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"}
	archives := make([]string, len(archs))
	for i, arch := range archs {
		archives[i] = "abacus_" + version + "_" + arch + ".tar.gz"
	}
	packages := []string{
		"abacus_" + version + "_linux_amd64.deb",
		"abacus_" + version + "_linux_x86_64.rpm",
		"abacus_" + version + "_linux_arm64.deb",
		"abacus_" + version + "_linux_aarch64.rpm",
	}
	pub := jobBlock(t, releaseWorkflow(t), "publish")
	_, stage := workflowStep(t, pub, "name: stage and verify release inputs")
	_, checksums := workflowStep(t, pub, "name: checksums")
	_, publish := workflowStep(t, pub, "gh release create ")
	// Execute the same staging and checksum shell blocks that run in publish.
	runBlock := func(step string) string {
		t.Helper()
		_, body, ok := strings.Cut(step, "        run: |\n")
		if !ok {
			t.Fatal("expected a shell block in the publish job")
		}
		lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
		for i, line := range lines {
			lines[i] = strings.TrimPrefix(line, "          ")
		}
		return strings.Join(lines, "\n")
	}
	script, err := os.ReadFile("../../scripts/verify-release-inputs.sh")
	must(t, err)

	for _, tc := range []struct {
		name, wantError string
		signed          bool
	}{
		{name: "unsigned"},
		{name: "signed", signed: true},
		{name: "missing package", wantError: "expected exactly three files"},
		{name: "empty package", wantError: "expected a nonempty regular file"},
		{name: "unexpected package", wantError: "unexpected package in dist"},
		{name: "tampered package", wantError: ": FAILED"},
		{name: "tampered archive", wantError: ": FAILED"},
		{name: "duplicate Linux record", wantError: "duplicate checksum record"},
		{name: "missing Linux record", wantError: "missing checksum for"},
		{name: "malformed Linux record", wantError: "malformed, unexpected, or duplicate checksum record"},
		{name: "conflicting Linux archive digest", wantError: archives[2] + ": FAILED"},
		{name: "missing signed archive", signed: true, wantError: archives[0]},
		{name: "tampered signed archive", signed: true, wantError: archives[0] + ": FAILED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for _, dir := range []string{"dist", "scripts", "runner/release-linux-amd64", "runner/release-linux-arm64", "runner/release-signed-darwin"} {
				must(t, os.MkdirAll(filepath.Join(root, dir), 0o700))
			}
			must(t, os.WriteFile(filepath.Join(root, "scripts", "verify-release-inputs.sh"), script, 0o700))
			write := func(path, data string) {
				t.Helper()
				must(t, os.WriteFile(filepath.Join(root, path), []byte(data), 0o600))
			}
			record := func(name, data string) string {
				return fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(data)), name)
			}

			var original strings.Builder
			for _, name := range archives {
				data := "unsigned archive " + name
				write("dist/"+name, data)
				original.WriteString(record(name, data))
			}
			write("dist/SHA256SUMS", original.String())
			for i, arch := range []string{"amd64", "arm64"} {
				dir := "runner/release-linux-" + arch + "/"
				var proof strings.Builder
				for _, name := range packages[2*i : 2*i+2] {
					data := "verified package " + name
					write(dir+name, data)
					proof.WriteString(record(name, data))
				}
				name := archives[2+i]
				archiveRecord := record(name, "unsigned archive "+name)
				if i == 0 {
					switch tc.name {
					case "missing package":
						must(t, os.Remove(filepath.Join(root, dir, packages[0])))
					case "empty package":
						write(dir+packages[0], "")
					case "tampered package":
						write(dir+packages[0], "changed package")
					case "duplicate Linux record":
						proof.WriteString(record(packages[0], "verified package "+packages[0]))
					case "missing Linux record":
						archiveRecord = ""
					case "malformed Linux record":
						archiveRecord = strings.Replace(archiveRecord, "  ", "\x00  ", 1)
					case "conflicting Linux archive digest":
						archiveRecord = record(name, "different archive")
					}
				}
				write(dir+"SHA256SUMS.linux-"+arch, proof.String()+archiveRecord)
			}
			if tc.name == "tampered archive" {
				write("dist/"+archives[2], "changed archive")
			}
			if tc.name == "unexpected package" {
				write("dist/.extra.rpm", "extra package")
			}
			var macAssets []string
			if tc.signed {
				const signedDir = "runner/release-signed-darwin/"
				var proof strings.Builder
				for _, name := range archives[:2] {
					data := "signed archive " + name
					write(signedDir+name, data)
					proof.WriteString(record(name, data))
				}
				write(signedDir+"SHA256SUMS.signed-darwin", proof.String())
				if tc.name == "missing signed archive" {
					must(t, os.Remove(filepath.Join(root, signedDir, archives[0])))
				}
				if tc.name == "tampered signed archive" {
					write(signedDir+archives[0], "changed signed archive")
				}
				macAssets = []string{"Abacus-" + version + "-universal.dmg", "Abacus-previous.delta"}
				for _, name := range append(macAssets, "appcast.xml") {
					write("dist/"+name, "optional macOS asset")
				}
			}

			for _, arch := range []string{"amd64", "arm64"} {
				cmd := exec.Command("bash", "scripts/verify-release-inputs.sh", "--linux-archive", version, "dist", arch)
				cmd.Dir = root
				output, err := cmd.CombinedOutput()
				wantFailure := tc.name == "tampered archive" && arch == "amd64"
				if (err != nil) != wantFailure {
					t.Fatalf("native archive check for %s: %v\n%s", arch, err, output)
				}
			}

			cmd := exec.Command("bash", "-e", "-c", runBlock(stage)+"\n"+runBlock(checksums))
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "VERSION="+version, "RUNNER_TEMP="+filepath.Join(root, "runner"),
				fmt.Sprintf("SIGNED=%t", tc.signed), fmt.Sprintf("APP=%t", tc.signed))
			output, err := cmd.CombinedOutput()
			if tc.wantError != "" {
				if err == nil || !strings.Contains(string(output), tc.wantError) {
					t.Fatalf("expected rejection with %q: %v\n%s", tc.wantError, err, output)
				}
				if _, err := os.Stat(filepath.Join(root, "dist", "SHA256SUMS")); !os.IsNotExist(err) {
					t.Fatal("failed verification produced final SHA256SUMS")
				}
				return
			}
			if err != nil {
				t.Fatalf("release assembly failed: %v\n%s", err, output)
			}
			manifest, err := os.ReadFile(filepath.Join(root, "dist", "SHA256SUMS"))
			must(t, err)
			want := append(slices.Concat(archives, packages), macAssets...)
			var got []string
			for _, line := range strings.Split(strings.TrimSpace(string(manifest)), "\n") {
				_, name, ok := strings.Cut(line, "  ")
				if !ok {
					t.Fatalf("malformed final checksum record %q", line)
				}
				got = append(got, name)
			}
			if !slices.Equal(got, want) {
				t.Errorf("final checksum assets = %v, want %v", got, want)
			}

			// Stub gh so the publish block can prove the exact arguments without contacting GitHub.
			sbom := "abacus_" + version + "_sbom.spdx.json"
			write("dist/"+sbom, "synthetic SBOM")
			write("dist/EMBEDDED_TOOLS.md", "synthetic tool report")
			write("CHANGELOG.md", "# Changelog\n")
			publishCmd := exec.Command("bash", "-e", "-c", `gh() { printf '%s\n' "$@"; }`+"\n"+runBlock(publish))
			publishCmd.Dir = root
			publishCmd.Env = append(cmd.Env, "GITHUB_SHA=test-sha")
			publishOutput, err := publishCmd.CombinedOutput()
			if err != nil {
				t.Fatalf("release command failed: %v\n%s", err, publishOutput)
			}
			var attachments []string
			for _, arg := range strings.Split(string(publishOutput), "\n") {
				if arg == "--title" {
					break
				}
				if name, ok := strings.CutPrefix(arg, "dist/"); ok {
					attachments = append(attachments, name)
				}
			}
			want = append(want, "SHA256SUMS", "EMBEDDED_TOOLS.md", sbom)
			if tc.signed {
				want = append(want, "appcast.xml")
			}
			slices.Sort(attachments)
			slices.Sort(want)
			if !slices.Equal(attachments, want) {
				t.Errorf("release attachments = %v, want %v", attachments, want)
			}
		})
	}
}
