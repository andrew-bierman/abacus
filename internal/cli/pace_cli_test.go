package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func paceCLIJSON(t *testing.T, out string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	return m
}

func TestPaceCLIJSONAndHuman(t *testing.T) {
	repo := paceRepo(t)
	limitsPath := filepath.Join(t.TempDir(), "limits.json")
	limits := `{"shipped-floor":{"title":"Changes shipped","from":"shipped","min":99,"why":"Too little ships"}}`
	if err := os.WriteFile(limitsPath, []byte(limits), 0o644); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := run(t, nil, "pace", "--repo", repo, "--limits", limitsPath, "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("pace --json exit %d, stderr %q, stdout %s", code, errOut, out)
	}
	m := paceCLIJSON(t, out)
	if m["schema_version"] != float64(1) || m["repo"] != repo || m["available"] != true {
		t.Fatalf("unexpected pace report header: %s", out)
	}
	if len(m["days"].([]any)) != 14 || m["sparkline"] == "" {
		t.Fatalf("missing 14-day sparkline: %s", out)
	}
	if m["now"] == nil || m["before"] == nil || m["alerts"] == nil {
		t.Fatalf("missing window metrics or alerts: %s", out)
	}
	limitsOut, ok := m["limits"].([]any)
	if !ok || len(limitsOut) != 1 {
		t.Fatalf("want one evaluated limit, got %s", out)
	}
	first := limitsOut[0].(map[string]any)
	if first["id"] != "shipped-floor" || first["state"] != "over" {
		t.Fatalf("limit was not breached: %s", out)
	}
	if m["status"] != "alert" {
		t.Fatalf("limits breach should set status alert: %s", out)
	}

	code, out, errOut = run(t, nil, "pace", "--repo", repo, "--limits", limitsPath)
	if code != 0 || errOut != "" {
		t.Fatalf("pace human exit %d, stderr %q", code, errOut)
	}
	for _, want := range []string{"Changes shipped", "First commit to landed", "Share that were repairs", "Taken back", "past its limit"} {
		if !strings.Contains(out, want) {
			t.Errorf("human output missing %q:\n%s", want, out)
		}
	}
	if strings.ContainsRune(out, '\x1b') {
		t.Errorf("human output contains escape codes: %q", out)
	}
}

func TestPaceCLIDefaultRepoIsCurrentFolder(t *testing.T) {
	repo := paceRepo(t)
	t.Chdir(repo)
	code, out, errOut := run(t, nil, "pace", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("pace --json exit %d, stderr %q", code, errOut)
	}
	m := paceCLIJSON(t, out)
	if m["repo"] != repo || m["available"] != true {
		t.Fatalf("default repo not current folder: %s", out)
	}
}

func TestPaceCLIHostileAndUnreadableInputs(t *testing.T) {
	repo := paceRepo(t)

	t.Run("not a git repository", func(t *testing.T) {
		empty := t.TempDir()
		code, out, _ := run(t, nil, "pace", "--repo", empty, "--json")
		if code != 1 {
			t.Fatalf("exit %d, want 1", code)
		}
		m := paceCLIJSON(t, out)
		if m["schema_version"] != float64(1) || m["available"] != false || m["error"] == "" {
			t.Fatalf("unexpected unavailable report: %s", out)
		}
	})

	t.Run("hostile folder name is sanitized", func(t *testing.T) {
		// A directory whose name carries a terminal escape: output must stay plain.
		dir := filepath.Join(t.TempDir(), "evil\x1b[31m")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		code, out, _ := run(t, nil, "pace", "--repo", dir, "--json")
		if code != 1 || strings.ContainsRune(out, '\x1b') {
			t.Fatalf("exit %d, output has raw escape or succeeded: %q", code, out)
		}
		m := paceCLIJSON(t, out)
		if m["available"] != false {
			t.Fatalf("hostile folder should be unavailable: %s", out)
		}
	})

	t.Run("malformed explicit limits keeps metrics and exits nonzero", func(t *testing.T) {
		bad := filepath.Join(t.TempDir(), "limits.json")
		if err := os.WriteFile(bad, []byte(`{"shipped":{"title":"X","why":"W","from":"shipped","min":"nope"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		code, out, _ := run(t, nil, "pace", "--repo", repo, "--limits", bad, "--json")
		if code != 1 {
			t.Fatalf("exit %d, want 1", code)
		}
		m := paceCLIJSON(t, out)
		if m["available"] != true || m["limits_error"] == "" || m["status"] != "alert" {
			t.Fatalf("malformed limits should keep metrics and report limits_error: %s", out)
		}
		code, out, errOut := run(t, nil, "pace", "--repo", repo, "--limits", bad)
		if code != 1 || errOut != "" || !strings.Contains(out, "limits could not be read") {
			t.Fatalf("human malformed limits: exit %d stdout %q stderr %q", code, out, errOut)
		}
	})

	t.Run("limits path is a directory", func(t *testing.T) {
		dir := t.TempDir()
		code, out, _ := run(t, nil, "pace", "--repo", repo, "--limits", dir, "--json")
		if code != 1 {
			t.Fatalf("exit %d, want 1", code)
		}
		m := paceCLIJSON(t, out)
		if m["limits_error"] == "" {
			t.Fatalf("directory limits should report limits_error: %s", out)
		}
	})

	t.Run("empty flag values are usage errors", func(t *testing.T) {
		for _, args := range [][]string{
			{"pace", "--repo", ""},
			{"pace", "--limits", ""},
			{"pace", "extra"},
		} {
			code, _, errOut := run(t, nil, args...)
			if code != 2 || errOut == "" {
				t.Errorf("%v: exit %d stderr %q", args, code, errOut)
			}
		}
	})
}
