package rex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeRex(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "rex")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$REX_ARGS_FILE\"\nprintf 'rex-out\\n'\nexit 7\n"
	if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REX_BIN", p)
	t.Setenv("REX_ARGS_FILE", filepath.Join(dir, "args"))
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

func TestExecRunsThroughRexWait(t *testing.T) {
	fakeRex(t)
	out := capture(t, func() {
		if code := Run([]string{"exec", "--json", "mbp", "--", "echo", "hi"}); code != 0 {
			t.Fatalf("exec exit = %d", code)
		}
	})
	var doc struct {
		Host   string   `json:"host"`
		Argv   []string `json:"argv"`
		Exit   int      `json:"exit"`
		Stdout string   `json:"stdout"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Host != "mbp" || doc.Exit != 7 || !strings.Contains(doc.Stdout, "rex-out") {
		t.Fatalf("exec doc = %s", out)
	}
	raw, _ := os.ReadFile(os.Getenv("REX_ARGS_FILE"))
	want := "-S\nmbp\n--autostart=false\nrun\n--wait\n--\necho\nhi"
	if strings.TrimRight(string(raw), "\n") != want {
		t.Fatalf("rex args = %q, want %q", raw, want)
	}
}

func TestExecRejectsOptionLikeHosts(t *testing.T) {
	fakeRex(t)
	for _, host := range []string{"-S", "-oProxyCommand=x", "a b", "a;b", "$(x)", "ssh://h", ""} {
		if code := Run([]string{"exec", "--json", host, "--", "true"}); code != 2 {
			t.Errorf("host %q exit = %d, want 2", host, code)
		}
	}
}
