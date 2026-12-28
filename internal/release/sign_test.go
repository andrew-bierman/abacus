package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// signRig runs scripts/sign-macos.sh against fake macOS tools (uname, file, codesign, spctl, xcrun,
// ditto, plutil) put first on PATH, so the script's contract is tested on any host: which commands it
// runs, with which flags, and that it fails closed. Real signing is checked by `make sign-macos-local`.
type signRig struct {
	t          *testing.T
	stage, log string
	env        []string
}

func newSignRig(t *testing.T, files map[string]string) *signRig {
	t.Helper()
	for _, tool := range []string{"bash", "find", "grep", "mktemp"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	root := t.TempDir()
	r := &signRig{t: t, stage: filepath.Join(root, "abacus_0.0.1_darwin_arm64"), log: filepath.Join(root, "calls.log")}
	bin := filepath.Join(root, "bin")
	must(t, os.MkdirAll(bin, 0o755))
	must(t, os.MkdirAll(r.stage, 0o755))
	for name, body := range files {
		must(t, os.WriteFile(filepath.Join(r.stage, name), []byte(body), 0o755))
	}
	fake := map[string]string{
		"uname": `echo Darwin`,
		// A file is "Mach-O" when its content says so.
		"file": `if grep -q MACHO "${@: -1}"; then echo "Mach-O 64-bit executable arm64"; else echo "ASCII text"; fi`,
		"codesign": `echo "codesign $*" >>"$FAKE_LOG"
case "$*" in *-dvv*) printf 'CodeDirectory v=20500 flags=0x10000(runtime)\nAuthority=Developer ID Application: Test (TEAM)\nTimestamp=now\n' >&2 ;; esac`,
		"spctl": `echo "spctl $*" >>"$FAKE_LOG"; if [ -n "$FAKE_SPCTL_NOTAPP" ]; then echo "${@: -1}: rejected (the code is valid but does not seem to be an app)"; echo "origin=Developer ID Application: Test (TEAM)"; exit 3; fi; if [ -n "$FAKE_SPCTL_REJECT" ]; then echo "$2: rejected"; exit 3; fi; echo "${@: -1}: accepted"`,
		"xcrun": `echo "xcrun $*" >>"$FAKE_LOG"; echo '{}'`,
		"ditto": `echo "ditto $*" >>"$FAKE_LOG"; : >"${@: -1}"`,
		"du":    `printf '100000\t%s\n' "${@: -1}"`,
		"hdiutil": `echo "hdiutil $*" >>"$FAKE_LOG"
case "$FAKE_HDIUTIL" in
  busy-once)
    if [ "$(grep -c '^hdiutil create ' "$FAKE_LOG")" -eq 1 ]; then
      echo "hdiutil: create failed - Resource busy" >&2
      exit 1
    fi ;;
  busy) echo "hdiutil: create failed - Resource busy" >&2; exit 1 ;;
  denied) echo "hdiutil: create failed - Permission denied" >&2; exit 1 ;;
esac
: >"${@: -1}"`,
		"plutil": `case "$2" in status) echo "${FAKE_STATUS:-Accepted}" ;; id) echo sub-1 ;; CFBundleIdentifier) echo local.abacus.mac ;; esac`,
	}
	for name, body := range fake {
		must(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/usr/bin/env bash\n"+body+"\n"), 0o755))
	}
	r.env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "FAKE_LOG="+r.log,
		"CI=", "CODESIGN_IDENTITY=", "CODESIGN_KEYCHAIN=", "NOTARY_KEYCHAIN_PROFILE=", "NOTARY_KEY_ID=", "NOTARY_ISSUER=",
		"NOTARY_KEY_PATH=", "APPLE_ID=", "APPLE_APP_PASSWORD=", "APPLE_TEAM_ID=", "ABACUS_SKIP_NOTARIZE=", "FAKE_STATUS=", "FAKE_SPCTL_REJECT=", "FAKE_SPCTL_NOTAPP=", "FAKE_HDIUTIL=")
	return r
}

func (r *signRig) run(env []string, args ...string) (string, error) {
	return r.runPath(r.stage, env, args...)
}

func (r *signRig) runPath(path string, env []string, args ...string) (string, error) {
	cmd := exec.Command("bash", append([]string{filepath.Join(scriptsDir(r.t), "sign-macos.sh"), path}, args...)...)
	cmd.Env = append(r.env, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (r *signRig) calls() string { b, _ := os.ReadFile(r.log); return string(b) }

var machoOnly = map[string]string{"abacus": "MACHO", "LICENSE": "text"}

func TestSignMacosSignsEveryMachOWithTheHardenedRuntimeAndSkipsOtherFiles(t *testing.T) {
	t.Parallel()
	r := newSignRig(t, map[string]string{"abacus": "MACHO", "third_party-tool": "MACHO", "LICENSE": "text"})
	out, err := r.run([]string{"CODESIGN_IDENTITY=ID123"}, "--skip-notarize")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	calls := r.calls()
	for _, f := range []string{"abacus", "third_party-tool"} {
		want := "codesign --force --options runtime --timestamp --sign ID123 " + filepath.Join(r.stage, f)
		if !strings.Contains(calls, want) {
			t.Fatalf("missing %q in:\n%s", want, calls)
		}
		if !strings.Contains(calls, "codesign --verify --strict --verbose=2 "+filepath.Join(r.stage, f)) {
			t.Fatalf("%s is not verified:\n%s", f, calls)
		}
	}
	if strings.Contains(calls, "LICENSE") || strings.Contains(calls, "xcrun") {
		t.Fatalf("signed a text file or called the notary service:\n%s", calls)
	}
	if !strings.Contains(out, "NOT NOTARIZED") {
		t.Fatalf("a skipped notarization must say so:\n%s", out)
	}
}

func TestSignMacosFailsClosedWithoutNotaryCredentialsUnlessToldToSkip(t *testing.T) {
	t.Parallel()
	r := newSignRig(t, machoOnly)
	out, err := r.run([]string{"CODESIGN_IDENTITY=ID"})
	if err == nil || !strings.Contains(out, "no notary credentials") {
		t.Fatalf("want a refusal, got %v\n%s", err, out)
	}
	if strings.Contains(r.calls(), "codesign") {
		t.Fatal("signed before it knew it could notarize")
	}
}

func TestSignMacosRefusesAHalfConfiguredApiKey(t *testing.T) {
	t.Parallel()
	r := newSignRig(t, machoOnly)
	key := filepath.Join(t.TempDir(), "k.p8")
	must(t, os.WriteFile(key, []byte("x"), 0o600))
	out, err := r.run([]string{"CODESIGN_IDENTITY=ID", "NOTARY_KEY_ID=K", "NOTARY_KEY_PATH=" + key})
	if err == nil || !strings.Contains(out, "must all be set") {
		t.Fatalf("want a refusal, got %v\n%s", err, out)
	}
}

func TestSignMacosInCIRequiresAnExplicitIdentity(t *testing.T) {
	t.Parallel()
	r := newSignRig(t, machoOnly)
	out, err := r.run([]string{"CI=true"}, "--skip-notarize")
	if err == nil || !strings.Contains(out, "CODESIGN_IDENTITY is not set") {
		t.Fatalf("want a refusal, got %v\n%s", err, out)
	}
	// Locally the maintainer's Developer ID is the default.
	r = newSignRig(t, machoOnly)
	if out, err = r.run(nil, "--skip-notarize"); err != nil || !strings.Contains(r.calls(), "--sign Developer ID Application: Bierman Collective LLC (666HGMV2LU)") {
		t.Fatalf("default identity: %v\n%s\n%s", err, out, r.calls())
	}
}

func TestSignMacosNotarizesWithAKeyAndNeverPrintsIt(t *testing.T) {
	t.Parallel()
	r := newSignRig(t, machoOnly)
	key := filepath.Join(t.TempDir(), "k.p8")
	must(t, os.WriteFile(key, []byte("SECRET-KEY-MATERIAL"), 0o600))
	out, err := r.run([]string{"CODESIGN_IDENTITY=ID", "NOTARY_KEY_ID=KEYID1", "NOTARY_ISSUER=ISSUER1", "NOTARY_KEY_PATH=" + key})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(r.calls(), "xcrun notarytool submit") || !strings.Contains(r.calls(), "--wait") || !strings.Contains(r.calls(), "ditto -c -k --keepParent "+r.stage) {
		t.Fatalf("notarization not requested:\n%s", r.calls())
	}
	if strings.Contains(out, "SECRET-KEY-MATERIAL") {
		t.Fatalf("the key leaked into the output:\n%s", out)
	}
	if !strings.Contains(out, "notarization accepted") {
		t.Fatalf("no verdict:\n%s", out)
	}
}

// spctl reports a notarized bare command-line binary as "valid but does not seem to be an app" (seen against the
// real notary service); that must not fail the release, while a plain rejection still does (test below).
func TestSignMacosAcceptsSpctlNotAnAppVerdictForABareBinary(t *testing.T) {
	t.Parallel()
	r := newSignRig(t, machoOnly)
	out, err := r.run([]string{"CODESIGN_IDENTITY=ID", "NOTARY_KEYCHAIN_PROFILE=abacus", "FAKE_SPCTL_NOTAPP=1"})
	if err != nil || !strings.Contains(out, "notarization accepted") {
		t.Fatalf("want success, got %v\n%s", err, out)
	}
}

func TestSignMacosFailsWhenNotarizationIsNotAcceptedOrGatekeeperRejects(t *testing.T) {
	t.Parallel()
	for name, c := range map[string][2]string{"invalid": {"FAKE_STATUS=Invalid", "was not accepted"}, "gatekeeper": {"FAKE_SPCTL_REJECT=1", "Gatekeeper does not accept"}} {
		env, want := c[0], c[1]
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newSignRig(t, machoOnly)
			out, err := r.run([]string{"CODESIGN_IDENTITY=ID", "NOTARY_KEYCHAIN_PROFILE=abacus", env})
			if err == nil || !strings.Contains(out, want) {
				t.Fatalf("want failure %q, got %v\n%s", want, err, out)
			}
		})
	}
}

func TestSignMacosFailsWhenThereIsNothingToSign(t *testing.T) {
	t.Parallel()
	r := newSignRig(t, map[string]string{"LICENSE": "text"})
	out, err := r.run([]string{"CODESIGN_IDENTITY=ID"}, "--skip-notarize")
	if err == nil || !strings.Contains(out, "no Mach-O file") {
		t.Fatalf("want a refusal, got %v\n%s", err, out)
	}
}

var appleIDEnv = []string{"CODESIGN_IDENTITY=ID", "APPLE_ID=me@example.com", "APPLE_APP_PASSWORD=app-secret-pw", "APPLE_TEAM_ID=TEAM1"}

func TestSignMacosAppleIDModePassesThePasswordByEnvironmentOnly(t *testing.T) {
	t.Parallel()
	r := newSignRig(t, machoOnly)
	out, err := r.run(appleIDEnv)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if want := "--apple-id me@example.com --password @env:APPLE_APP_PASSWORD --team-id TEAM1"; !strings.Contains(r.calls(), want) {
		t.Fatalf("missing %q in:\n%s", want, r.calls())
	}
	if strings.Contains(out+r.calls(), "app-secret-pw") {
		t.Fatalf("the password leaked:\n%s\n%s", out, r.calls())
	}
}

func TestSignMacosRefusesAHalfConfiguredAppleID(t *testing.T) {
	t.Parallel()
	for _, drop := range []string{"APPLE_ID", "APPLE_APP_PASSWORD", "APPLE_TEAM_ID"} {
		r := newSignRig(t, machoOnly)
		var env []string
		for _, e := range appleIDEnv {
			if !strings.HasPrefix(e, drop+"=") {
				env = append(env, e)
			}
		}
		out, err := r.run(env)
		if err == nil || !strings.Contains(out, "APPLE_ID, APPLE_APP_PASSWORD and APPLE_TEAM_ID must all be set") {
			t.Fatalf("without %s: want a refusal, got %v\n%s", drop, err, out)
		}
		if strings.Contains(r.calls(), "codesign") {
			t.Fatal("signed before the credentials were validated")
		}
	}
}

func TestSignMacosCredentialPrecedenceIsProfileThenKeyThenAppleID(t *testing.T) {
	t.Parallel()
	key := filepath.Join(t.TempDir(), "k.p8")
	must(t, os.WriteFile(key, []byte("x"), 0o600))
	keyEnv := []string{"NOTARY_KEY_ID=K", "NOTARY_ISSUER=I", "NOTARY_KEY_PATH=" + key}
	cases := []struct {
		name string
		env  []string
		want string
	}{
		{"profile", append([]string{"NOTARY_KEYCHAIN_PROFILE=prof"}, append(keyEnv, appleIDEnv...)...), "--keychain-profile prof"},
		{"key", append(keyEnv, appleIDEnv...), "--key " + key + " --key-id K --issuer I"},
		{"appleid", appleIDEnv, "--apple-id me@example.com"},
	}
	for _, c := range cases {
		r := newSignRig(t, machoOnly)
		out, err := r.run(append([]string{"CODESIGN_IDENTITY=ID"}, c.env...))
		if err != nil || !strings.Contains(r.calls(), c.want) {
			t.Fatalf("%s: want %q, got %v\n%s\n%s", c.name, c.want, err, out, r.calls())
		}
		for _, other := range []string{"--keychain-profile", "--key ", "--apple-id"} {
			if !strings.Contains(c.want, other) && strings.Contains(r.calls(), "notarytool submit") && strings.Contains(strings.SplitN(r.calls(), "notarytool submit", 2)[1], other) {
				t.Fatalf("%s: also used %s:\n%s", c.name, other, r.calls())
			}
		}
	}
}

func TestSignMacosStaplesOnlyAppsPkgsAndDmgs(t *testing.T) {
	t.Parallel()
	r := newSignRig(t, machoOnly)
	root := filepath.Dir(r.stage)
	must(t, os.MkdirAll(filepath.Join(root, "Demo.app", "Contents"), 0o755))
	for _, name := range []string{"Demo.dmg", "Demo.pkg", "tool"} {
		must(t, os.WriteFile(filepath.Join(root, name), []byte("MACHO"), 0o755))
	}
	cases := []struct {
		path        string
		staple, zip bool
	}{
		{filepath.Join(root, "Demo.app"), true, true},
		{filepath.Join(root, "Demo.dmg"), true, false},
		{filepath.Join(root, "Demo.pkg"), true, false},
		{filepath.Join(root, "tool"), false, true},
		{r.stage, false, true},
	}
	for _, c := range cases {
		_ = os.Remove(r.log)
		out, err := r.runPath(c.path, appleIDEnv)
		if err != nil {
			t.Fatalf("%s: %v\n%s", c.path, err, out)
		}
		calls := r.calls()
		if got := strings.Contains(calls, "stapler staple "+c.path); got != c.staple {
			t.Fatalf("%s: staple=%v, want %v:\n%s", c.path, got, c.staple, calls)
		}
		if c.staple != strings.Contains(calls, "stapler validate "+c.path) {
			t.Fatalf("%s: staple and validate disagree:\n%s", c.path, calls)
		}
		if got := strings.Contains(calls, "ditto -c -k --keepParent "+c.path); got != c.zip {
			t.Fatalf("%s: zipped=%v, want %v:\n%s", c.path, got, c.zip, calls)
		}
		if !strings.Contains(calls, "codesign --force") || !strings.Contains(calls, c.path) {
			t.Fatalf("%s: not signed:\n%s", c.path, calls)
		}
	}
	// An .app is signed as a bundle with its nested code.
	_ = os.Remove(r.log)
	if _, err := r.runPath(filepath.Join(root, "Demo.app"), appleIDEnv, "--skip-notarize"); err != nil || !strings.Contains(r.calls(), "codesign --force --deep --options runtime") {
		t.Fatalf("app not deep-signed: %v\n%s", err, r.calls())
	}
}

func TestSignNativeDiskImageSignsInsideOutAndNotarizesOnlyTheImage(t *testing.T) {
	t.Parallel()
	r := newSignRig(t, nil)
	app := filepath.Join(r.stage, "Abacus.app")
	helper := filepath.Join(app, "Contents", "Helpers", "abacus")
	must(t, os.MkdirAll(filepath.Dir(helper), 0o755))
	must(t, os.WriteFile(helper, []byte("MACHO"), 0o755))
	dmg := filepath.Join(r.stage, "Abacus.dmg")

	if out, err := r.runPath(app, []string{"CODESIGN_IDENTITY=ID"}, "--dmg-output", dmg); err == nil {
		t.Fatalf("expected missing notarization credentials to fail: %s", out)
	}
	if calls := r.calls(); calls != "" {
		t.Fatalf("signing began before credential validation: %s", calls)
	}
	out, err := r.runPath(app, []string{"CODESIGN_IDENTITY=ID", "NOTARY_KEYCHAIN_PROFILE=test"}, "--dmg-output", dmg)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	calls := r.calls()
	helperSign := strings.Index(calls, "codesign --force --options runtime --timestamp --sign ID "+helper+"\n")
	appSign := strings.Index(calls, "codesign --force --options runtime --timestamp --sign ID "+app+"\n")
	imageBuild := strings.Index(calls, "hdiutil create ")
	if !strings.Contains(calls, "-size 190536k ") {
		t.Fatalf("expected explicit disk image capacity:\n%s", calls)
	}
	imageSign := strings.Index(calls, "codesign --force --identifier local.abacus.mac.dmg --timestamp --sign ID "+dmg+"\n")
	submit := strings.Index(calls, "xcrun notarytool submit "+dmg+" ")
	staple := strings.Index(calls, "xcrun stapler staple "+dmg)
	if !(helperSign >= 0 && helperSign < appSign && appSign < imageBuild && imageBuild < imageSign && imageSign < submit && submit < staple) {
		t.Fatalf("expected helper, app, image and outer notarization in order:\n%s", calls)
	}
	if strings.Count(calls, "notarytool submit") != 1 || !strings.Contains(calls, "xcrun stapler validate "+dmg) {
		t.Fatalf("expected exactly one submission and a validated staple:\n%s", calls)
	}
}

func TestSignNativeDiskImageRetriesOnlyResourceBusy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		mode     string
		attempts int
		signed   bool
	}{
		{mode: "busy-once", attempts: 2, signed: true},
		{mode: "busy", attempts: 3},
		{mode: "denied", attempts: 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()
			r := newSignRig(t, nil)
			app := filepath.Join(r.stage, "Abacus.app")
			helper := filepath.Join(app, "Contents", "Helpers", "abacus")
			must(t, os.MkdirAll(filepath.Dir(helper), 0o755))
			must(t, os.WriteFile(helper, []byte("MACHO"), 0o755))
			dmg := filepath.Join(r.stage, "Abacus.dmg")
			out, err := r.runPath(app, []string{
				"CODESIGN_IDENTITY=ID", "NOTARY_KEYCHAIN_PROFILE=test", "FAKE_HDIUTIL=" + tc.mode,
			}, "--dmg-output", dmg)
			if (err == nil) != tc.signed || !strings.Contains(out, "hdiutil: create failed") {
				t.Fatalf("unexpected result: %v\n%s", err, out)
			}
			calls := r.calls()
			if strings.Count(calls, "hdiutil create ") != tc.attempts ||
				strings.Contains(calls, "notarytool submit "+dmg+" ") != tc.signed {
				t.Fatalf("unexpected image creation or submission:\n%s", calls)
			}
		})
	}
}
