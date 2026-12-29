package cli

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

func hasModuleID(entries []core.Entry, id string) bool {
	for _, e := range entries {
		if e.Module != nil && e.Module.ID() == id {
			return true
		}
	}
	return false
}

// buildProbesDoctorModule inspects declarative config.toml, installed quota/spend
// companions, and probes.d/ drop-ins for `abacus doctor`.
func buildProbesDoctorModule(cfgPath string, getenv func(string) string, lookPath func(string) (string, error)) core.ModuleReport {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if getenv == nil {
		getenv = os.Getenv
	}

	cfgCheck, cfg := checkDeclarativeConfig(cfgPath, getenv)
	checks := []core.Check{
		cfgCheck,
		checkProbeCompanions(lookPath),
		checkDropinsDir(),
	}
	if cfg != nil {
		if envCheck, ok := checkConfigEnvVars(*cfg, getenv); ok {
			checks = append(checks, envCheck)
		}
	}

	return core.ModuleReport{
		ID:        "probes",
		Name:      "Probes & Host Config",
		Detection: core.Detection{State: core.Ready},
		Checks:    checks,
	}
}

func checkDeclarativeConfig(explicit string, getenv func(string) string) (core.Check, *core.DeclarativeConfig) {
	path := strings.TrimSpace(explicit)
	if path == "" {
		path = strings.TrimSpace(getenv("ABACUS_CONFIG"))
	}
	if path == "" {
		p, err := core.DefaultDeclarativeConfigPath()
		if err == nil {
			path = p
		}
	}
	if path == "" {
		return core.Check{Name: "config.toml", Status: core.StatusSkip, Detail: "no config.toml path resolved (run `abacus init`)"}, nil
	}
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return core.Check{Name: "config.toml", Status: core.StatusSkip, Detail: fmt.Sprintf("not present at %s (run `abacus init`)", core.Sanitize(path))}, nil
		}
		return core.Check{Name: "config.toml", Status: core.StatusFail, Detail: fmt.Sprintf("%s: %v", core.Sanitize(path), err)}, nil
	}
	cfg, err := core.LoadDeclarativeConfig(path)
	if err != nil {
		return core.Check{Name: "config.toml", Status: core.StatusFail, Detail: fmt.Sprintf("%s: %v", core.Sanitize(path), err)}, nil
	}
	for _, p := range cfg.Probes {
		if _, perr := probes.ResolveProbePreset(p); perr != nil {
			return core.Check{Name: "config.toml", Status: core.StatusFail, Detail: fmt.Sprintf("%s: probe %q: %v", core.Sanitize(path), core.Sanitize(p.Name), perr)}, nil
		}
	}
	return core.Check{
		Name:   "config.toml",
		Status: core.StatusOK,
		Detail: fmt.Sprintf("version=%d (%s): %d localtasks, %d github, %d hub.hosts, %d probes",
			cfg.Version, core.Sanitize(path), len(cfg.Tasks.LocalTasks), len(cfg.Tasks.GitHub), len(cfg.Hub.Hosts), len(cfg.Probes)),
	}, &cfg
}

func checkConfigEnvVars(cfg core.DeclarativeConfig, getenv func(string) string) (core.Check, bool) {
	seen := make(map[string]struct{})
	var refs []string
	addRef := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		if _, ok := seen[name]; !ok {
			seen[name] = struct{}{}
			refs = append(refs, name)
		}
	}
	for _, g := range cfg.Tasks.GitHub {
		addRef(g.TokenEnv)
	}
	addRef(cfg.Hub.TokenEnv)
	for _, h := range cfg.Hub.Hosts {
		addRef(h.BearerTokenEnv)
	}
	for _, p := range cfg.Probes {
		addRef(p.BearerTokenEnv)
	}
	if len(refs) == 0 {
		return core.Check{}, false
	}
	var setVars, missingVars []string
	for _, name := range refs {
		if strings.TrimSpace(getenv(name)) != "" {
			setVars = append(setVars, name)
		} else {
			missingVars = append(missingVars, name)
		}
	}
	if len(missingVars) > 0 {
		return core.Check{
			Name:   "config env",
			Status: core.StatusWarn,
			Detail: "unset env var(s) referenced in config.toml: " + strings.Join(missingVars, ", "),
		}, true
	}
	return core.Check{
		Name:   "config env",
		Status: core.StatusOK,
		Detail: fmt.Sprintf("%d referenced env var(s) set: %s", len(setVars), strings.Join(setVars, ", ")),
	}, true
}

func checkProbeCompanions(lookPath func(string) (string, error)) core.Check {
	// ccswap is preferred over cswap; both are reported clearly.
	candidates := []string{"ccswap", "cswap", "ccusage", "codexbar"}
	var found, missing []string
	for _, name := range candidates {
		if _, err := lookPath(name); err == nil {
			if name == "ccswap" {
				found = append(found, "ccswap (preferred)")
			} else {
				found = append(found, name)
			}
		} else {
			missing = append(missing, name)
		}
	}
	if len(found) == 0 {
		return core.Check{
			Name:   "companions",
			Status: core.StatusSkip,
			Detail: "none installed (ccswap, cswap, ccusage, codexbar)",
		}
	}
	detail := "found: " + strings.Join(found, ", ")
	if len(missing) > 0 {
		detail += " | missing: " + strings.Join(missing, ", ")
	}
	return core.Check{Name: "companions", Status: core.StatusOK, Detail: detail}
}

func checkDropinsDir() core.Check {
	dir, err := probes.DefaultDropinsDir()
	if err != nil {
		return core.Check{Name: "probes.d", Status: core.StatusSkip, Detail: err.Error()}
	}
	dropins, err := probes.DiscoverDropins(dir)
	if err != nil {
		return core.Check{Name: "probes.d", Status: core.StatusWarn, Detail: fmt.Sprintf("%s: %v", core.Sanitize(dir), err)}
	}
	if len(dropins) == 0 {
		return core.Check{Name: "probes.d", Status: core.StatusSkip, Detail: fmt.Sprintf("0 drop-ins in %s", core.Sanitize(dir))}
	}
	return core.Check{
		Name:   "probes.d",
		Status: core.StatusOK,
		Detail: fmt.Sprintf("%d executable drop-in(s) in %s", len(dropins), core.Sanitize(dir)),
	}
}
