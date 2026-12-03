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
		"spctl":  `echo "spctl $*" >>"$FAKE_LOG"; if [ -n "$FAKE_SPCTL_REJECT" ]; then echo "$2: rejected"; exit 3; fi; echo "${@: -1}: accepted"`,
		"xcrun":  `echo "xcrun $*" >>"$FAKE_LOG"; echo '{}'`,
		"ditto":  `echo "ditto $*" >>"$FAKE_LOG"; : >"${@: -1}"`,
		"plutil": `case "$2" in status) echo "${FAKE_STATUS:-Accepted}" ;; id) echo sub-1 ;; esac`,
	}
	for name, body := range fake {
		must(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/usr/bin/env bash\n"+body+"\n"), 0o755))
	}
	r.env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "FAKE_LOG="+r.log,
		"CI=", "CODESIGN_IDENTITY=", "CODESIGN_KEYCHAIN=", "NOTARY_KEYCHAIN_PROFILE=", "NOTARY_KEY_ID=", "NOTARY_ISSUER=",
		"NOTARY_KEY_PATH=", "ABACUS_SKIP_NOTARIZE=", "FAKE_STATUS=", "FAKE_SPCTL_REJECT=")
	return r
}

func (r *signRig) run(env []string, args ...string) (string, error) {
	cmd := exec.Command("bash", append([]string{filepath.Join(scriptsDir(r.t), "sign-macos.sh"), r.stage}, args...)...)
	cmd.Env = append(r.env, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (r *signRig) calls() string { b, _ := os.ReadFile(r.log); return string(b) }

var machoOnly = map[string]string{"abacus": "MACHO", "LICENSE": "text"}

func TestSignMacosSignsEveryMachOWithTheHardenedRuntimeAndSkipsOtherFiles(t *testing.T) {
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
	r := newSignRig(t, machoOnly)
	key := filepath.Join(t.TempDir(), "k.p8")
	must(t, os.WriteFile(key, []byte("x"), 0o600))
	out, err := r.run([]string{"CODESIGN_IDENTITY=ID", "NOTARY_KEY_ID=K", "NOTARY_KEY_PATH=" + key})
	if err == nil || !strings.Contains(out, "must all be set") {
		t.Fatalf("want a refusal, got %v\n%s", err, out)
	}
}

func TestSignMacosInCIRequiresAnExplicitIdentity(t *testing.T) {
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

func TestSignMacosFailsWhenNotarizationIsNotAcceptedOrGatekeeperRejects(t *testing.T) {
	for name, c := range map[string][2]string{"invalid": {"FAKE_STATUS=Invalid", "was not accepted"}, "gatekeeper": {"FAKE_SPCTL_REJECT=1", "Gatekeeper does not accept"}} {
		env, want := c[0], c[1]
		t.Run(name, func(t *testing.T) {
			r := newSignRig(t, machoOnly)
			out, err := r.run([]string{"CODESIGN_IDENTITY=ID", "NOTARY_KEYCHAIN_PROFILE=abacus", env})
			if err == nil || !strings.Contains(out, want) {
				t.Fatalf("want failure %q, got %v\n%s", want, err, out)
			}
		})
	}
}

func TestSignMacosFailsWhenThereIsNothingToSign(t *testing.T) {
	r := newSignRig(t, map[string]string{"LICENSE": "text"})
	out, err := r.run([]string{"CODESIGN_IDENTITY=ID"}, "--skip-notarize")
	if err == nil || !strings.Contains(out, "no Mach-O file") {
		t.Fatalf("want a refusal, got %v\n%s", err, out)
	}
}
