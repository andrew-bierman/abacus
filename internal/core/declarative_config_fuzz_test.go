package core

import "testing"

func FuzzParseDeclarativeTOML(f *testing.F) {
	for _, s := range []string{
		"",
		DeclarativeConfigExample(),
		"version = 1\r\n[hub]\r\nlisten = '0.0.0.0:8443'\r\ntoken_env = \"ABACUS_HOST_TOKEN\"\r\n",
		"version = 99\n[hub]\nmode = \"local\"\n",
		"version = 1\n[bogus]\nkey = \"val\"\n",
		"version = 1\n[tasks]\nkey = \"val\"\n",
		"version = 1\n[[hosts]]\nname = \"box\"\nurl = \"ftp://box.local\"\nlabels = [\"a\", 'b,c', \"d\\\"e\"] # note\n",
		"version = 1\n[[tasks.github]]\nrepo = \"andrew-bierman/abacus\"\ntoken_env = \"ghp_secret123\"\ninclude_closed = true\n",
		"version = 1\n[[tasks.localtasks]]\npath = \"relative/tickets\"\n[[tasks.beads]]\npath = \"~/x\"\n",
		"version = 1\n[[probes]]\nname = \"dup\"\ncontract = \"abacus.quota.v1\"\ncmd = [\"probe\"]\nttl = -1\n[[probes]]\nname = \"dup\"\ncmd = []\n",
		"[", "]", "[]", "[[", "]]", "[[]]", "[[]", "[]]", "=", "= 1", "version =", "version", "name = \"x\"",
		"[hub]\nmode = \"", "[hub]\nmode = '", "[hub]\nmode = \"\\\"", "[[probes]]\ncmd = [", "[[probes]]\ncmd = ]", "[[probes]]\ncmd = [\"a", "[[probes]]\ncmd = [,,]",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg, err := ParseDeclarativeTOML(data)
		if err != nil || cfg.Validate() != nil {
			return
		}
		// What Validate accepts is used as is: names of environment variables, never values, and web addresses.
		names := []string{cfg.Hub.TokenEnv}
		for _, h := range cfg.Hub.Hosts {
			names = append(names, h.BearerTokenEnv)
			if h.Name == "" || validateHTTPURL(h.URL) != nil {
				t.Errorf("accepted an unusable host: %+v", h)
			}
		}
		for _, p := range cfg.Probes {
			names = append(names, p.BearerTokenEnv)
			if p.Name == "" || p.TTLSeconds < 0 || p.URL == "" && len(p.Cmd) == 0 && p.Preset == "" {
				t.Errorf("accepted an unusable probe: %+v", p)
			}
		}
		for _, gh := range cfg.Tasks.GitHub {
			names = append(names, gh.TokenEnv)
		}
		for _, n := range names {
			if n != "" && !envVarNameRE.MatchString(n) {
				t.Errorf("accepted %q as an environment variable name", n)
			}
		}
	})
}
