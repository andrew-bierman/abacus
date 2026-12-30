package cli

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"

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

	checks := make([]core.Check, 3)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		checks[0] = checkDeclarativeConfig(cfgPath, getenv)
	}()
	go func() {
		defer wg.Done()
		checks[1] = checkProbeCompanions(lookPath)
	}()
	go func() {
		defer wg.Done()
		checks[2] = checkDropinsDir()
	}()
	wg.Wait()

	return core.ModuleReport{
		ID:        "probes",
		Name:      "Probes & Host Config",
		Detection: core.Detection{State: core.Ready},
		Checks:    checks,
	}
}

func checkDeclarativeConfig(explicit string, getenv func(string) string) core.Check {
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
		return core.Check{Name: "config.toml", Status: core.StatusSkip, Detail: "no config.toml path resolved (run `abacus init`)"}
	}
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return core.Check{Name: "config.toml", Status: core.StatusSkip, Detail: fmt.Sprintf("not present at %s (run `abacus init`)", core.Sanitize(path))}
		}
		return core.Check{Name: "config.toml", Status: core.StatusFail, Detail: fmt.Sprintf("%s: %v", core.Sanitize(path), err)}
	}
	cfg, err := core.LoadDeclarativeConfig(path)
	if err != nil {
		return core.Check{Name: "config.toml", Status: core.StatusFail, Detail: fmt.Sprintf("%s: %v", core.Sanitize(path), err)}
	}

	detail := fmt.Sprintf("version=%d (%s): %d localtasks, %d github, %d hub.hosts, %d probes",
		cfg.Version, core.Sanitize(path), len(cfg.Tasks.LocalTasks), len(cfg.Tasks.GitHub), len(cfg.Hub.Hosts), len(cfg.Probes))

	var warnings []string
	var missingEnvs []string
	seenEnv := make(map[string]bool)
	checkEnv := func(envName string) {
		envName = strings.TrimSpace(envName)
		if envName == "" || seenEnv[envName] {
			return
		}
		seenEnv[envName] = true
		if getenv(envName) == "" {
			missingEnvs = append(missingEnvs, "$"+core.Sanitize(envName))
		}
	}
	checkEnv(cfg.Hub.TokenEnv)
	for _, h := range cfg.Hub.Hosts {
		checkEnv(h.BearerTokenEnv)
	}
	var badProbes []string
	for _, p := range cfg.Probes {
		checkEnv(p.BearerTokenEnv)
		if _, perr := probes.ResolveProbePreset(p); perr != nil {
			badProbes = append(badProbes, fmt.Sprintf("%s (%v)", core.Sanitize(p.Name), perr))
		}
	}
	if len(missingEnvs) > 0 {
		warnings = append(warnings, "unset token env(s): "+strings.Join(missingEnvs, ", "))
	}
	if len(badProbes) > 0 {
		warnings = append(warnings, "invalid probe preset(s): "+strings.Join(badProbes, "; "))
	}
	if len(warnings) > 0 {
		return core.Check{
			Name:   "config.toml",
			Status: core.StatusWarn,
			Detail: detail + " | " + strings.Join(warnings, " | "),
		}
	}
	return core.Check{
		Name:   "config.toml",
		Status: core.StatusOK,
		Detail: detail,
	}
}

func checkProbeCompanions(lookPath func(string) (string, error)) core.Check {
	// ccswap is preferred over cswap; both are reported clearly.
	candidates := []string{"ccswap", "cswap", "ccusage", "codexbar"}
	ok := make([]bool, len(candidates))
	var wg sync.WaitGroup
	wg.Add(len(candidates))
	for i, name := range candidates {
		go func(idx int, bin string) {
			defer wg.Done()
			_, err := lookPath(bin)
			ok[idx] = err == nil
		}(i, name)
	}
	wg.Wait()

	var found, missing []string
	for i, name := range candidates {
		if ok[i] {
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
