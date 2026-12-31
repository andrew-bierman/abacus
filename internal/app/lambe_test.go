package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	lambeadapter "github.com/andrew-bierman/abacus/adapters/lambe/adapter"
	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

// lambeTestEnv builds an Env over a temp config file and tools root, with
// PATH emptied so only the source under test can find lambe.
func lambeTestEnv(t *testing.T, env map[string]string) (Env, string) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	tools := filepath.Join(dir, "tools")
	if err := os.MkdirAll(tools, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(dir, "empty-path"))
	t.Setenv(core.ToolsDirEnv, tools)
	e := Env{
		Getenv: func(k string) string { return env[k] },
		Cwd:    dir,
		Config: core.ConfigStore{Path: cfgPath},
	}
	return e, dir
}

func writeLambeConfig(t *testing.T, cfgPath string, cfg core.Config) {
	t.Helper()
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func fakeLambe(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "lambe")
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho fake lambe\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func flagValue(argv []string, flag string) string {
	for i, a := range argv {
		if a == flag && i+1 < len(argv) {
			return argv[i+1]
		}
		if strings.HasPrefix(a, flag+"=") {
			return strings.TrimPrefix(a, flag+"=")
		}
	}
	return ""
}

func TestLambeAdapterArgvSources(t *testing.T) {
	// ABACUS_LAMBE_BIN beats lambe_path and PATH.
	t.Run("env bin", func(t *testing.T) {
		binDir := t.TempDir()
		bin := fakeLambe(t, binDir)
		e, _ := lambeTestEnv(t, map[string]string{"ABACUS_LAMBE_BIN": bin})
		argv := LambeAdapterArgv(e, cli.Options{})
		if len(argv) < 3 || argv[1] != "adapter" || argv[2] != "lambe" {
			t.Fatalf("argv = %v", argv)
		}
		if got := flagValue(argv, "--lambe-bin"); got != bin {
			t.Fatalf("--lambe-bin = %q, want %s", got, bin)
		}
		if flagValue(argv, "--lambe-config") != "" {
			t.Fatalf("unexpected --lambe-config in %v", argv)
		}
	})

	// Config lambe_path, lambe absent from PATH.
	t.Run("config lambe_path", func(t *testing.T) {
		e, dir := lambeTestEnv(t, nil)
		writeLambeConfig(t, e.Config.Path, core.Config{LambePath: fakeLambe(t, dir)})
		argv := LambeAdapterArgv(e, cli.Options{})
		if got := flagValue(argv, "--lambe-bin"); got != filepath.Join(dir, "lambe") {
			t.Fatalf("--lambe-bin = %q, want %s (argv %v)", got, filepath.Join(dir, "lambe"), argv)
		}
	})

	// PATH, lambe absent from every other source.
	t.Run("PATH", func(t *testing.T) {
		e, dir := lambeTestEnv(t, nil)
		binDir := filepath.Join(dir, "bin")
		if err := os.MkdirAll(binDir, 0o700); err != nil {
			t.Fatal(err)
		}
		fakeLambe(t, binDir)
		t.Setenv("PATH", binDir)
		argv := LambeAdapterArgv(e, cli.Options{})
		if got := flagValue(argv, "--lambe-bin"); got != filepath.Join(binDir, "lambe") {
			t.Fatalf("--lambe-bin = %q, want %s (argv %v)", got, filepath.Join(binDir, "lambe"), argv)
		}
	})

	// An installed add-on, lambe absent from PATH.
	t.Run("add-on", func(t *testing.T) {
		e, dir := lambeTestEnv(t, nil)
		tools := filepath.Join(dir, "tools")
		addonDir := filepath.Join(tools, "addons", "lambe")
		if err := os.MkdirAll(addonDir, 0o700); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(addonDir, "lambe")
		if err := os.WriteFile(p, []byte("#!/bin/sh\necho addon lambe\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte("#!/bin/sh\necho addon lambe\n"))
		marker := fmt.Sprintf("v1 %s %d %d", hex.EncodeToString(sum[:]), fi.Size(), fi.ModTime().UnixNano())
		if err := os.WriteFile(p+".ok", []byte(marker), 0o600); err != nil {
			t.Fatal(err)
		}
		argv := LambeAdapterArgv(e, cli.Options{})
		if got := flagValue(argv, "--lambe-bin"); got != p {
			t.Fatalf("--lambe-bin = %q, want add-on %s (argv %v)", got, p, argv)
		}
	})

	// No lambe anywhere: no adapter, not a PATH-only guess.
	t.Run("absent", func(t *testing.T) {
		e, _ := lambeTestEnv(t, nil)
		if argv := LambeAdapterArgv(e, cli.Options{}); argv != nil {
			t.Fatalf("argv = %v, want nil", argv)
		}
	})

	// Demo never uses an adapter.
	t.Run("demo", func(t *testing.T) {
		bin := fakeLambe(t, t.TempDir())
		e, _ := lambeTestEnv(t, map[string]string{"ABACUS_LAMBE_BIN": bin})
		if argv := LambeAdapterArgv(e, cli.Options{Demo: true}); argv != nil {
			t.Fatalf("argv = %v, want nil", argv)
		}
	})
}

func TestLambeAdapterArgvConfig(t *testing.T) {
	// Config lambe_config (file exists) is passed through.
	t.Run("config lambe_config", func(t *testing.T) {
		e, dir := lambeTestEnv(t, nil)
		cfgFile := filepath.Join(dir, "queues.yaml")
		if err := os.WriteFile(cfgFile, []byte("queues: []\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		writeLambeConfig(t, e.Config.Path, core.Config{LambePath: fakeLambe(t, dir), LambeConfig: cfgFile})
		argv := LambeAdapterArgv(e, cli.Options{})
		if got := flagValue(argv, "--lambe-config"); got != cfgFile {
			t.Fatalf("--lambe-config = %q, want %s (argv %v)", got, cfgFile, argv)
		}
	})

	// ABACUS_LAMBE_CONFIG beats the saved lambe_config.
	t.Run("env config beats saved", func(t *testing.T) {
		binDir := t.TempDir()
		e, dir := lambeTestEnv(t, map[string]string{"ABACUS_LAMBE_CONFIG": filepath.Join(binDir, "env.yaml")})
		saved := filepath.Join(dir, "saved.yaml")
		if err := os.WriteFile(saved, []byte("queues: []\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		writeLambeConfig(t, e.Config.Path, core.Config{LambePath: fakeLambe(t, dir), LambeConfig: saved})
		argv := LambeAdapterArgv(e, cli.Options{})
		if got := flagValue(argv, "--lambe-config"); got != filepath.Join(binDir, "env.yaml") {
			t.Fatalf("--lambe-config = %q, want env.yaml (argv %v)", got, argv)
		}
	})

	// The --lambe-config flag beats both.
	t.Run("flag beats env", func(t *testing.T) {
		binDir := t.TempDir()
		e, dir := lambeTestEnv(t, map[string]string{"ABACUS_LAMBE_CONFIG": filepath.Join(binDir, "env.yaml")})
		writeLambeConfig(t, e.Config.Path, core.Config{LambePath: fakeLambe(t, dir)})
		argv := LambeAdapterArgv(e, cli.Options{LambeConfig: filepath.Join(binDir, "flag.yaml")})
		if got := flagValue(argv, "--lambe-config"); got != filepath.Join(binDir, "flag.yaml") {
			t.Fatalf("--lambe-config = %q, want flag.yaml (argv %v)", got, argv)
		}
	})

	// ABACUS_LAMBE_STATE_DIR is passed through so the adapter reads the same state.
	t.Run("state dir", func(t *testing.T) {
		binDir := t.TempDir()
		bin := fakeLambe(t, binDir)
		e, _ := lambeTestEnv(t, map[string]string{
			"ABACUS_LAMBE_BIN":       bin,
			"ABACUS_LAMBE_STATE_DIR": filepath.Join(binDir, "state"),
		})
		argv := LambeAdapterArgv(e, cli.Options{})
		if got := flagValue(argv, "--lambe-state-dir"); got != filepath.Join(binDir, "state") {
			t.Fatalf("--lambe-state-dir = %q, want %s (argv %v)", got, filepath.Join(binDir, "state"), argv)
		}
	})
}

func TestLambeAdapterArgvExplicitAdapterWins(t *testing.T) {
	// ABACUS_FACTORY_ADAPTER beats the built-in lambe adapter.
	t.Run("env", func(t *testing.T) {
		bin := fakeLambe(t, t.TempDir())
		e, _ := lambeTestEnv(t, map[string]string{
			"ABACUS_LAMBE_BIN":       bin,
			"ABACUS_FACTORY_ADAPTER": `["/opt/adapter.sh","--flag"]`,
		})
		argv := LambeAdapterArgv(e, cli.Options{})
		if len(argv) != 2 || argv[0] != "/opt/adapter.sh" || argv[1] != "--flag" {
			t.Fatalf("argv = %v, want the configured adapter", argv)
		}
	})
	// Config factory_adapter beats the built-in lambe adapter.
	t.Run("config", func(t *testing.T) {
		e, dir := lambeTestEnv(t, nil)
		writeLambeConfig(t, e.Config.Path, core.Config{
			LambePath:      fakeLambe(t, dir),
			FactoryAdapter: []string{"/opt/adapter.sh"},
		})
		argv := LambeAdapterArgv(e, cli.Options{})
		if len(argv) != 1 || argv[0] != "/opt/adapter.sh" {
			t.Fatalf("argv = %v, want the configured adapter", argv)
		}
	})
}

// End to end, lambe absent from PATH: each source resolves to an adapter
// argv, and the adapter subprocess runs that same fake lambe for a read
// (lanes) and a write (act), passing the resolved config on the write.
func TestLambeAdapterArgvRunsFakeLambeReadAndWrite(t *testing.T) {
	writeFake := func(t *testing.T, dir string) string {
		t.Helper()
		p := filepath.Join(dir, "lambe")
		script := "#!/bin/sh\nprintf '%s\\n' \"$0 $*\" >> \"$LAMBE_LOG\"\ncase \"$1\" in\nstatus) printf '%s\\n' '{\"schema_version\":1,\"runs\":[],\"needs_human\":[]}' ;;\nact) printf '%s\\n' '{\"schema\":\"abacus.action.v1\",\"action\":\"stop\",\"issue\":\"ISS-1\",\"dry_run\":true,\"applied\":false}' ;;\nesac\n"
		if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	setup := func(t *testing.T, source string) (Env, string, string) {
		t.Helper()
		cfgFile := filepath.Join(t.TempDir(), "queues.yaml")
		if err := os.WriteFile(cfgFile, []byte("queues: []\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		switch source {
		case "env bin":
			bin := writeFake(t, t.TempDir())
			e, _ := lambeTestEnv(t, map[string]string{"ABACUS_LAMBE_BIN": bin, "ABACUS_LAMBE_CONFIG": cfgFile})
			return e, bin, cfgFile
		case "config lambe_path":
			e, dir := lambeTestEnv(t, nil)
			writeLambeConfig(t, e.Config.Path, core.Config{LambePath: writeFake(t, dir), LambeConfig: cfgFile})
			return e, filepath.Join(dir, "lambe"), cfgFile
		case "add-on":
			e, dir := lambeTestEnv(t, nil)
			addonDir := filepath.Join(dir, "tools", "addons", "lambe")
			if err := os.MkdirAll(addonDir, 0o700); err != nil {
				t.Fatal(err)
			}
			bin := writeFake(t, addonDir)
			writeLambeConfig(t, e.Config.Path, core.Config{LambeConfig: cfgFile})
			return e, bin, cfgFile
		case "PATH":
			e, dir := lambeTestEnv(t, nil)
			binDir := filepath.Join(dir, "bin")
			if err := os.MkdirAll(binDir, 0o700); err != nil {
				t.Fatal(err)
			}
			bin := writeFake(t, binDir)
			t.Setenv("PATH", binDir)
			writeLambeConfig(t, e.Config.Path, core.Config{LambeConfig: cfgFile})
			return e, bin, cfgFile
		}
		t.Fatalf("unknown source %q", source)
		return Env{}, "", ""
	}
	for _, source := range []string{"env bin", "config lambe_path", "add-on", "PATH"} {
		t.Run(source, func(t *testing.T) {
			e, wantBin, cfgFile := setup(t, source)
			log := filepath.Join(t.TempDir(), "argv.log")
			t.Setenv("LAMBE_LOG", log)
			t.Setenv("LAMBE_STATE_DIR", t.TempDir())
			argv := LambeAdapterArgv(e, cli.Options{})
			if len(argv) < 4 || argv[1] != "adapter" || argv[2] != "lambe" {
				t.Fatalf("argv = %v, want abacus adapter lambe ...", argv)
			}
			if got := flagValue(argv, "--lambe-bin"); got != wantBin {
				t.Fatalf("--lambe-bin = %q, want %s (argv %v)", got, wantBin, argv)
			}
			if got := flagValue(argv, "--lambe-config"); got != cfgFile {
				t.Fatalf("--lambe-config = %q, want %s (argv %v)", got, cfgFile, argv)
			}
			if code := lambeadapter.Run(append(append([]string{}, argv[3:]...), "lanes", "--json")); code != 0 {
				t.Fatalf("lanes exit = %d", code)
			}
			if code := lambeadapter.Run(append(append([]string{}, argv[3:]...), "act", "stop", "ISS-1", "--json")); code != 0 {
				t.Fatalf("act exit = %d", code)
			}
			raw, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) != 2 {
				t.Fatalf("fake lambe log = %q, want one status and one act line", raw)
			}
			if !strings.HasPrefix(lines[0], wantBin+" status -json") {
				t.Fatalf("read ran %q, want %s status -json", lines[0], wantBin)
			}
			if !strings.HasPrefix(lines[1], wantBin+" act stop ISS-1 --json") || !strings.Contains(lines[1], "--config "+cfgFile) {
				t.Fatalf("write ran %q, want %s act stop ISS-1 --json ... --config %s", lines[1], wantBin, cfgFile)
			}
		})
	}
}
