package ssh

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeSSH(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "ssh")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$SSH_ARGS_FILE\"\nprintf 'remote-out\\n'\nprintf 'remote-err\\n' >&2\nexit 3\n"
	if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSH_BIN", p)
	t.Setenv("SSH_ARGS_FILE", filepath.Join(dir, "args"))
	return p
}

func capture(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	fn()
	w.Close()
	os.Stdout = old
	buf := make([]byte, 1<<16)
	n, _ := r.Read(buf)
	return string(buf[:n])
}

func TestVersionClaimsExecOnly(t *testing.T) {
	out := capture(t, func() {
		if code := Run([]string{"version", "--json"}); code != 0 {
			t.Fatalf("version exit = %d", code)
		}
	})
	var v struct {
		APIVersion   int `json:"api_version"`
		Capabilities struct {
			Exec     bool `json:"exec"`
			Machines bool `json:"machines"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatal(err)
	}
	if v.APIVersion != 1 || !v.Capabilities.Exec || v.Capabilities.Machines {
		t.Fatalf("version = %s", out)
	}
}

func TestExecRunsArgvWithoutShell(t *testing.T) {
	fakeSSH(t)
	out := capture(t, func() {
		if code := Run([]string{"exec", "--json", "macmini.tailnet.ts.net", "--", "echo", "a;b", "$(x)"}); code != 0 {
			t.Fatalf("exec exit = %d", code)
		}
	})
	var doc struct {
		SchemaVersion int      `json:"schema_version"`
		Host           string  `json:"host"`
		Argv           []string `json:"argv"`
		Exit           int     `json:"exit"`
		Stdout         string   `json:"stdout"`
		Stderr         string  `json:"stderr"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != 1 || doc.Host != "macmini.tailnet.ts.net" || doc.Exit != 3 ||
		!strings.Contains(doc.Stdout, "remote-out") || !strings.Contains(doc.Stderr, "remote-err") {
		t.Fatalf("exec doc = %s", out)
	}
	if len(doc.Argv) != 3 || doc.Argv[0] != "echo" || doc.Argv[1] != "a;b" || doc.Argv[2] != "$(x)" {
		t.Fatalf("argv = %v", doc.Argv)
	}
	// The fake saw the host after `--` and the argv verbatim: no shell.
	raw, _ := os.ReadFile(os.Getenv("SSH_ARGS_FILE"))
	if !strings.Contains(string(raw), "-o\nBatchMode=yes") || !strings.Contains(string(raw), "--\nmacmini.tailnet.ts.net\necho\na;b\n$(x)") {
		t.Fatalf("ssh args = %q", raw)
	}
}

func TestExecRejectsOptionLikeAndShellHosts(t *testing.T) {
	fakeSSH(t)
	for _, host := range []string{"-oProxyCommand=x", "-h", "a b", "a;b", "$(x)", "ssh://h", "", "h:0", "h:65536"} {
		if code := Run([]string{"exec", "--json", host, "--", "true"}); code != 2 {
			t.Errorf("host %q exit = %d, want 2", host, code)
		}
	}
	if code := Run([]string{"exec", "--json", "mbp", "true"}); code != 2 {
		t.Errorf("missing -- exit = %d, want 2", code)
	}
	if code := Run([]string{"exec", "--json", "mbp", "--"}); code != 2 {
		t.Errorf("empty argv exit = %d, want 2", code)
	}
}

func TestDoctorReportsMissingSSH(t *testing.T) {
	t.Setenv("SSH_BIN", filepath.Join(t.TempDir(), "no-ssh"))
	out := capture(t, func() {
		if code := Run([]string{"doctor", "-json"}); code != 1 {
			t.Fatalf("doctor exit = %d", code)
		}
	})
	if !strings.Contains(out, `"status":"fail"`) {
		t.Fatalf("doctor = %s", out)
	}
}
