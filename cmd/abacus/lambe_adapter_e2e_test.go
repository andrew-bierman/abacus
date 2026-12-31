package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// With lambe absent from PATH, every source abacus resolves lambe from
// (ABACUS_LAMBE_BIN, config lambe_path, an installed add-on, PATH) must
// drive both a factory read and a queues write through the adapter, and
// the adapter must run that same binary with the resolved config.
func TestFactoryReadAndWriteUseResolvedLambe(t *testing.T) {
	bin := buildAbacusTestBinary(t, "")
	fakeLambe := func(t *testing.T, dir string) string {
		t.Helper()
		p := filepath.Join(dir, "lambe")
		script := "#!/bin/sh\nprintf '%s\\n' \"$0 $*\" >> \"$LAMBE_LOG\"\ncase \"$1\" in\nstatus) printf '%s\\n' '{\"schema_version\":1,\"runs\":[],\"needs_human\":[]}' ;;\nact)\n  apply=0; for a in \"$@\"; do [ \"$a\" = --apply ] && apply=1; done\n  if [ \"$apply\" = 1 ]; then printf '%s\\n' '{\"schema\":\"abacus.action.v1\",\"action\":\"stop\",\"issue\":\"ISS-1\",\"dry_run\":false,\"applied\":true,\"state_before\":\"running\",\"state_after\":\"needs-human\",\"receipt_id\":\"r1\",\"at\":\"2026-12-31T00:00:00Z\"}'\n  else printf '%s\\n' '{\"schema\":\"abacus.action.v1\",\"action\":\"stop\",\"issue\":\"ISS-1\",\"dry_run\":true,\"applied\":false,\"state_before\":\"running\",\"state_after\":\"needs-human\"}'\n  fi ;;\nesac\n"
		if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	writeConfig := func(t *testing.T, path string, cfg map[string]any) {
		t.Helper()
		b, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, source := range []string{"env bin", "config lambe_path", "add-on", "PATH"} {
		t.Run(source, func(t *testing.T) {
			home := t.TempDir()
			work := filepath.Join(home, "work")
			if err := os.MkdirAll(work, 0o700); err != nil {
				t.Fatal(err)
			}
			cfgFile := filepath.Join(home, "queues.yaml")
			if err := os.WriteFile(cfgFile, []byte("queues: []\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			cfgPath := filepath.Join(home, ".config", "abacus", "config.json")
			if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
				t.Fatal(err)
			}
			tools := filepath.Join(home, "tools")
			if err := os.MkdirAll(tools, 0o700); err != nil {
				t.Fatal(err)
			}
			log := filepath.Join(home, "argv.log")
			env := []string{
				"HOME=" + home,
				"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
				"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
				"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
				"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
				"ABACUS_TOOLS_DIR=" + tools,
				"ABACUS_LAMBE_STATE_DIR=" + filepath.Join(home, "lambe-state"),
				"LAMBE_LOG=" + log,
				"PATH=/usr/bin:/bin",
			}
			var wantBin string
			switch source {
			case "env bin":
				wantBin = fakeLambe(t, t.TempDir())
				env = append(env, "ABACUS_LAMBE_BIN="+wantBin, "ABACUS_LAMBE_CONFIG="+cfgFile)
			case "config lambe_path":
				wantBin = fakeLambe(t, work)
				writeConfig(t, cfgPath, map[string]any{"lambe_path": wantBin, "lambe_config": cfgFile})
			case "add-on":
				addonDir := filepath.Join(tools, "addons", "lambe")
				if err := os.MkdirAll(addonDir, 0o700); err != nil {
					t.Fatal(err)
				}
				wantBin = fakeLambe(t, addonDir)
				writeConfig(t, cfgPath, map[string]any{"lambe_config": cfgFile})
			case "PATH":
				binDir := filepath.Join(home, "bin")
				if err := os.MkdirAll(binDir, 0o700); err != nil {
					t.Fatal(err)
				}
				wantBin = fakeLambe(t, binDir)
				env = append(env, "PATH="+binDir+":/usr/bin:/bin")
				writeConfig(t, cfgPath, map[string]any{"lambe_config": cfgFile})
			}
			run := func(args ...string) (int, string) {
				cmd := exec.Command(bin, args...)
				cmd.Dir = work
				cmd.Env = env
				out, err := cmd.CombinedOutput()
				code := 0
				if err != nil {
					if ee, ok := err.(*exec.ExitError); ok {
						code = ee.ExitCode()
					} else {
						t.Fatalf("%v: %v", args, err)
					}
				}
				return code, string(out)
			}
			if code, out := run("factory", "--json"); code != 0 {
				t.Fatalf("factory = %d: %s", code, out)
			}
			if code, out := run("queues", "stop", "ISS-1", "--reason", "done", "--yes", "--json"); code != 0 {
				t.Fatalf("queues stop = %d: %s", code, out)
			}
			raw, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			var sawStatus, sawAct bool
			for _, line := range lines {
				if strings.HasPrefix(line, wantBin+" status -json") {
					sawStatus = true
				}
				if strings.HasPrefix(line, wantBin+" act stop ISS-1 --json") && strings.Contains(line, "--config "+cfgFile) {
					sawAct = true
				}
			}
			if !sawStatus {
				t.Fatalf("no %s status -json in log:\n%s", wantBin, raw)
			}
			if !sawAct {
				t.Fatalf("no %s act stop ISS-1 --json ... --config %s in log:\n%s", wantBin, cfgFile, raw)
			}
		})
	}
}
