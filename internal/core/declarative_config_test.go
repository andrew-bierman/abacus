package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeclarativeConfig_ParseAndValidate(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(DeclarativeConfigExample()), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadDeclarativeConfig(path)
	if err != nil {
		t.Fatalf("LoadDeclarativeConfig(example): %v", err)
	}
	if cfg.Version != CurrentDeclarativeConfigVersion {
		t.Fatalf("Version = %d, want %d", cfg.Version, CurrentDeclarativeConfigVersion)
	}
	if cfg.Hub.Mode != "local" || len(cfg.Hub.Hosts) != 1 || cfg.Hub.Hosts[0].Name != "macmini" {
		t.Fatalf("unexpected hub config: %+v", cfg.Hub)
	}
	if len(cfg.Tasks.LocalTasks) != 1 || cfg.Tasks.LocalTasks[0].Kind != "tickets" {
		t.Fatalf("unexpected localtasks config: %+v", cfg.Tasks.LocalTasks)
	}
	if len(cfg.Tasks.GitHub) != 1 || cfg.Tasks.GitHub[0].Repo != "owner/repo" || cfg.Tasks.GitHub[0].TokenEnv != "GITHUB_TOKEN" {
		t.Fatalf("unexpected github config: %+v", cfg.Tasks.GitHub)
	}
	if len(cfg.Probes) != 1 || cfg.Probes[0].Contract != "abacus.quota.v1" || cfg.Probes[0].TTLSeconds != 60 {
		t.Fatalf("unexpected probes config: %+v", cfg.Probes)
	}
}

func TestDeclarativeConfig_RejectsInvalidAndRawSecrets(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		toml string
		want string
	}{
		{
			name: "missing version",
			toml: "[hub]\nmode = \"local\"\n",
			want: "version is required",
		},
		{
			name: "unsupported version",
			toml: "version = 99\n[hub]\nmode = \"local\"\n",
			want: "unsupported config version 99",
		},
		{
			name: "unknown section",
			toml: "version = 1\n[bogus]\nkey = \"val\"\n",
			want: "unknown section",
		},
		{
			name: "raw secret in github token_env",
			toml: "version = 1\n[[tasks.github]]\nrepo = \"andrew-bierman/abacus\"\ntoken_env = \"ghp_secret123\"\n",
			want: "environment variable name",
		},
		{
			name: "raw bearer secret in probe",
			toml: "version = 1\n[[probes]]\nname = \"p1\"\ncontract = \"abacus.quota.v1\"\nurl = \"https://example.com/q.json\"\nbearer_token_env = \"Bearer xyz\"\n",
			want: "environment variable name",
		},
		{
			name: "invalid probe contract",
			toml: "version = 1\n[[probes]]\nname = \"p1\"\ncontract = \"abacus.unknown.v1\"\nurl = \"https://example.com/q.json\"\n",
			want: "unsupported contract",
		},
		{
			name: "duplicate probe names",
			toml: "version = 1\n[[probes]]\nname = \"dup\"\ncontract = \"abacus.quota.v1\"\ncmd = [\"probe\"]\n[[probes]]\nname = \"dup\"\ncontract = \"abacus.spend.v1\"\ncmd = [\"probe\"]\n",
			want: "duplicate probe name",
		},
		{
			name: "relative localtasks path",
			toml: "version = 1\n[[tasks.localtasks]]\npath = \"relative/tickets\"\n",
			want: "must be absolute or start with ~/",
		},
		{
			name: "bad host URL",
			toml: "version = 1\n[[hub.hosts]]\nname = \"box\"\nurl = \"ftp://box.local\"\n",
			want: "unsupported url scheme",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := ParseDeclarativeTOML([]byte(tc.toml))
			if err == nil {
				err = cfg.Validate()
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestDefaultDeclarativeConfigPath_XDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg-test")
	p, err := DefaultDeclarativeConfigPath()
	if err != nil {
		t.Fatalf("DefaultDeclarativeConfigPath: %v", err)
	}
	if p != "/tmp/xdg-test/abacus/config.toml" {
		t.Fatalf("got %q, want /tmp/xdg-test/abacus/config.toml", p)
	}
}
