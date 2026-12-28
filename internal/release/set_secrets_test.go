package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// setSecretsRig runs scripts/set-secrets.sh with a fake gh that records its arguments and stdin.
func setSecretsRig(t *testing.T, creds string, mode os.FileMode) (run func(args ...string) (string, error), log string) {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	must(t, os.MkdirAll(bin, 0o755))
	log = filepath.Join(root, "gh.log")
	must(t, os.WriteFile(filepath.Join(bin, "gh"), []byte(`#!/usr/bin/env bash
echo "gh $* <<< $(cat)" >>"$FAKE_LOG"
`), 0o755))
	p12 := filepath.Join(root, "id.p12")
	must(t, os.WriteFile(p12, []byte("P12-BYTES"), 0o600))
	file := filepath.Join(root, "credentials.env")
	creds = strings.ReplaceAll(creds, "@P12@", p12)
	must(t, os.WriteFile(file, []byte(creds), 0o600))
	must(t, os.Chmod(file, mode))
	return func(args ...string) (string, error) {
		cmd := exec.Command("bash", append([]string{filepath.Join(scriptsDir(t), "set-secrets.sh")}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "FAKE_LOG="+log, "APPLE_RELEASE_CREDENTIALS="+file)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}, log
}

const appleIDCreds = "# comment\nP12_PATH=@P12@\nP12_PASSWORD=\"p12-pw\"\nAPPLE_ID=me@example.com\nAPPLE_APP_PASSWORD=app-secret-pw\nAPPLE_TEAM_ID=TEAM1\n"

func TestSetSecretsSendsValuesOnStdinAndNeverPrintsThem(t *testing.T) {
	t.Parallel()
	run, log := setSecretsRig(t, appleIDCreds, 0o600)
	out, err := run("o/r1", "o/r2")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, _ := os.ReadFile(log)
	calls := string(b)
	for _, want := range []string{
		"gh secret set DEVELOPER_ID_P12_BASE64 --repo o/r1 <<< UDEyLUJZVEVT",
		"gh secret set DEVELOPER_ID_P12_PASSWORD --repo o/r2 <<< p12-pw",
		"gh secret set APPLE_NOTARY_PASSWORD --repo o/r1 <<< app-secret-pw",
		"gh secret set APPLE_NOTARY_APPLE_ID --repo o/r1 <<< me@example.com",
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("missing %q in:\n%s", want, calls)
		}
	}
	for _, secret := range []string{"p12-pw", "app-secret-pw", "UDEyLUJZVEVT"} {
		if strings.Contains(out, secret) {
			t.Fatalf("%s printed:\n%s", secret, out)
		}
	}
}

func TestSetSecretsDryRunListsNamesOnly(t *testing.T) {
	t.Parallel()
	run, log := setSecretsRig(t, appleIDCreds, 0o600)
	out, err := run("--dry-run", "o/r")
	if err != nil || !strings.Contains(out, "o/r: would set APPLE_NOTARY_PASSWORD") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(log); err == nil {
		t.Fatal("dry run called gh")
	}
	for _, secret := range []string{"p12-pw", "app-secret-pw", "me@example.com"} {
		if strings.Contains(out, secret) {
			t.Fatalf("%s printed:\n%s", secret, out)
		}
	}
}

func TestSetSecretsRefusesLooseModeAndPartialGroups(t *testing.T) {
	t.Parallel()
	run, _ := setSecretsRig(t, appleIDCreds, 0o644)
	if out, err := run("o/r"); err == nil || !strings.Contains(out, "mode 0600") {
		t.Fatalf("want a mode refusal, got %v\n%s", err, out)
	}
	run, _ = setSecretsRig(t, "P12_PATH=@P12@\nP12_PASSWORD=x\nAPPLE_ID=a\n", 0o600)
	if out, err := run("o/r"); err == nil || !strings.Contains(out, "must all be set") {
		t.Fatalf("want a partial refusal, got %v\n%s", err, out)
	}
	run, _ = setSecretsRig(t, appleIDCreds, 0o600)
	if out, err := run("not-a-repo"); err == nil || !strings.Contains(out, "OWNER/REPO") {
		t.Fatalf("want a repo refusal, got %v\n%s", err, out)
	}
}
