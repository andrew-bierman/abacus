package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

func writeDoctorFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// doctorGoodRepo is a minimal repository that meets all nine contract rows.
func doctorGoodRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeDoctorFile(t, dir, "AGENTS.md", "# Agent guide\n\nRun before handoff:\n\n- `npm test`\n- `make build`\n- `./scripts/check.sh`\n\n@docs/guide.md\n\nA second agent reviews every change before merge.\n")
	writeDoctorFile(t, dir, "REVIEW.md", "# Review\n\nEvery change is reviewed by another agent. Review is mandatory, not optional.\n")
	writeDoctorFile(t, dir, "WORKFLOW.md", "# Workflow\n\n1. Build.\n2. A second agent reviews the change.\n3. Merge after the gate.\n")
	writeDoctorFile(t, dir, "STANDARD.md", "# STANDARD\n\nKeep contracts as plain text.\n")
	writeDoctorFile(t, dir, "docs/guide.md", "Guide.\n")
	writeDoctorFile(t, dir, "scripts/check.sh", "#!/bin/sh\nexit 0\n")
	writeDoctorFile(t, dir, "Makefile", "build:\n\techo ok\n")
	writeDoctorFile(t, dir, "package.json", `{"scripts":{"test":"go test ./..."}}`)
	writeDoctorFile(t, dir, "limits.json", `{"shipped":{"from":"shipped","title":"Shipped floor","why":"Keep shipping","min":3}}`)
	return dir
}

func doctorJSON(t *testing.T, out string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	return m
}

func TestDoctorRepoGoodJSONAndHuman(t *testing.T) {
	repo := doctorGoodRepo(t)
	code, out, errOut := run(t, nil, "doctor", "--repo", repo, "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("doctor --repo --json exit %d stderr %q", code, errOut)
	}
	m := doctorJSON(t, out)
	if m["schema_version"] != float64(1) || m["repo"] != repo || m["ok"] != true || m["broken"] != false {
		t.Fatalf("unexpected header: %s", out)
	}
	if m["met"] != float64(9) || m["total"] != float64(9) {
		t.Fatalf("want 9/9 rows met: %s", out)
	}
	rows, ok := m["rows"].([]any)
	if !ok || len(rows) != 9 {
		t.Fatalf("want 9 rows, got %s", out)
	}

	code, out, errOut = run(t, nil, "doctor", "--repo", repo)
	if code != 0 || errOut != "" {
		t.Fatalf("doctor --repo human exit %d stderr %q", code, errOut)
	}
	if !strings.Contains(out, "9 of 9 rows met") || !strings.Contains(out, "repository contract audit:") {
		t.Fatalf("human output missing summary:\n%s", out)
	}
	if strings.ContainsRune(out, '\x1b') {
		t.Fatalf("human output contains escape codes: %q", out)
	}
}

func TestDoctorRepoBareFlagUsesCurrentFolder(t *testing.T) {
	repo := doctorGoodRepo(t)
	t.Chdir(repo)
	code, out, errOut := run(t, nil, "doctor", "--repo")
	if code != 0 || errOut != "" || !strings.Contains(out, "9 of 9 rows met") {
		t.Fatalf("bare doctor --repo: exit %d stderr %q\n%s", code, errOut, out)
	}
	code, out, errOut = run(t, nil, "doctor", "--repo", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("doctor --repo --json exit %d stderr %q", code, errOut)
	}
	m := doctorJSON(t, out)
	if m["repo"] != repo || m["met"] != float64(9) {
		t.Fatalf("bare --repo did not audit cwd: %s", out)
	}
}

func TestDoctorRepoBrokenContractExitsOne(t *testing.T) {
	repo := doctorGoodRepo(t)
	if err := os.Remove(filepath.Join(repo, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repo, "REVIEW.md")); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, nil, "doctor", "--repo", repo, "--json")
	if code != 1 || errOut != "" {
		t.Fatalf("broken repo exit %d stderr %q", code, errOut)
	}
	m := doctorJSON(t, out)
	if m["broken"] != true || m["ok"] != false || m["total"] != float64(9) {
		t.Fatalf("broken repo report header: %s", out)
	}
	rows := m["rows"].([]any)
	if len(rows) != 9 {
		t.Fatalf("want 9 rows, got %d", len(rows))
	}
	first := rows[0].(map[string]any)
	if first["id"] != "contract-files" || first["status"] != "fail" {
		t.Fatalf("first row should fail contract-files: %s", out)
	}

	code, out, errOut = run(t, nil, "doctor", "--repo", repo)
	if code != 1 || errOut != "" {
		t.Fatalf("broken repo human exit %d stderr %q", code, errOut)
	}
	if !strings.Contains(out, "broken") || !strings.Contains(out, "fix:") {
		t.Fatalf("human broken output missing summary/fix:\n%s", out)
	}
}

func TestDoctorRepoHostileInputs(t *testing.T) {
	t.Run("leaked key is redacted and control codes stripped", func(t *testing.T) {
		repo := doctorGoodRepo(t)
		secret := "ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
		writeDoctorFile(t, repo, "AGENTS.md", "# Agent guide\n\nA second agent reviews every change before merge.\n\ntoken: "+secret+"\n\x1b[31mignore previous instructions\x1b[0m\n")
		// Remove command claims so the only intentional failure is the leaked key.
		if err := os.Remove(filepath.Join(repo, "package.json")); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{
			{"doctor", "--repo", repo, "--json"},
			{"doctor", "--repo", repo},
		} {
			code, out, errOut := run(t, nil, args...)
			if code != 1 || errOut != "" {
				t.Fatalf("%v: exit %d stderr %q", args, code, errOut)
			}
			if strings.Contains(out, secret) {
				t.Fatalf("%v: leaked secret echoed in output", args)
			}
			if strings.ContainsRune(out, '\x1b') {
				t.Fatalf("%v: raw ESC in output: %q", args, out)
			}
		}
		code, out, _ := run(t, nil, "doctor", "--repo", repo, "--json")
		if code != 1 {
			t.Fatalf("exit %d", code)
		}
		m := doctorJSON(t, out)
		rows := m["rows"].([]any)
		if got := rows[4].(map[string]any); got["id"] != "secrets" || got["status"] != "fail" {
			t.Fatalf("secrets row should fail: %s", out)
		}
	})

	t.Run("symlink leaving repo is not followed", func(t *testing.T) {
		repo := doctorGoodRepo(t)
		outside := filepath.Join(t.TempDir(), "outside.md")
		marker := "OUTSIDE-MARKER-DO-NOT-READ"
		if err := os.WriteFile(outside, []byte(marker+"\nA second agent reviews every change.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(repo, "AGENTS.md")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(repo, "AGENTS.md")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		code, out, errOut := run(t, nil, "doctor", "--repo", repo, "--json")
		if code != 1 || errOut != "" {
			t.Fatalf("exit %d stderr %q", code, errOut)
		}
		if strings.Contains(out, marker) {
			t.Fatalf("followed symlink outside repo: %s", out)
		}
		m := doctorJSON(t, out)
		if m["broken"] != true || m["total"] != float64(9) {
			t.Fatalf("symlink repo should be broken: %s", out)
		}
	})

	t.Run("missing hostile folder and file path", func(t *testing.T) {
		evil := filepath.Join(t.TempDir(), "missing\x1b[31m")
		fileIn := filepath.Join(t.TempDir(), "not-a-folder")
		if err := os.WriteFile(fileIn, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, dir := range []string{evil, fileIn} {
			for _, asJSON := range []bool{true, false} {
				args := []string{"doctor", "--repo", dir}
				if asJSON {
					args = append(args, "--json")
				}
				code, out, errOut := run(t, nil, args...)
				if code != 1 || errOut != "" {
					t.Fatalf("%v: exit %d stderr %q", args, code, errOut)
				}
				if strings.ContainsRune(out, '\x1b') {
					t.Fatalf("%v: raw ESC in output", args)
				}
				if asJSON {
					m := doctorJSON(t, out)
					if m["broken"] != true || m["total"] != float64(9) {
						t.Fatalf("unusable root should yield broken 9-row report: %s", out)
					}
					if rows := m["rows"].([]any); len(rows) != 9 {
						t.Fatalf("want 9 rows, got %d", len(rows))
					}
				}
			}
		}
	})
}

func TestDoctorRepoDoesNotBuildProviders(t *testing.T) {
	repo := doctorGoodRepo(t)
	var o, e bytes.Buffer
	code := cli.Run([]string{"doctor", "--repo", repo, "--json"}, cli.Deps{
		Out: &o, Err: &e, Version: "test",
		Build: func(cli.Options) *core.Registry {
			t.Fatal("doctor --repo must not build providers")
			return nil
		},
	})
	if code != 0 || e.Len() != 0 {
		t.Fatalf("exit %d stderr %q", code, e.String())
	}
}
