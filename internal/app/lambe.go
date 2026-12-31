package app

import (
	"os"
	"os/exec"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

// LambeAdapterArgv resolves the factory.v1 adapter for lambe: an explicit
// ABACUS_FACTORY_ADAPTER or factory_adapter setting wins, else the built-in
// `abacus adapter lambe` runs when lambe is found the way Build finds it —
// ABACUS_LAMBE_BIN, then the lambe_path setting, then an installed add-on, a
// legacy hash-dir copy, then PATH (core.LocateFound). The resolved binary,
// config and state dir are passed as flags so the adapter subprocess runs the
// same lambe abacus resolved, not whatever LAMBE_BIN/PATH happen to give it.
// Demo mode never uses an adapter.
func LambeAdapterArgv(e Env, o cli.Options) []string {
	if o.Demo {
		return nil
	}
	if v := e.Getenv("ABACUS_FACTORY_ADAPTER"); v != "" {
		if argv, err := core.ParseFactoryAdapter(v); err == nil {
			return argv
		}
		return nil
	}
	if e.Config.Path != "" {
		if c, err := e.Config.Load(); err == nil && len(c.FactoryAdapter) > 0 {
			return c.FactoryAdapter
		}
	}
	eff, cfgErr := core.LoadEffective(e.Config, e.Cwd)
	if cfgErr != nil {
		return nil
	}
	cfg := eff.Config
	explicit := toolBin(e, cfg, "lambe", "ABACUS_LAMBE_BIN")
	f, _ := core.LocateFound("lambe", explicit, exec.LookPath)
	if f.Bin == "" {
		return nil
	}
	self, err := os.Executable()
	if err != nil || self == "" {
		return nil
	}
	argv := []string{self, "adapter", "lambe", "--lambe-bin", f.Bin}
	if cfgPath := resolveLambeConfig(e, o, cfg); cfgPath != "" {
		argv = append(argv, "--lambe-config", cfgPath)
	}
	if d := e.Getenv("ABACUS_LAMBE_STATE_DIR"); d != "" {
		argv = append(argv, "--lambe-state-dir", d)
	}
	return argv
}

// resolveLambeConfig is the lambe config Build wires into the lambe module:
// the --lambe-config flag, then ABACUS_LAMBE_CONFIG, then the saved
// lambe_config when its file is still there.
func resolveLambeConfig(e Env, o cli.Options, cfg core.Config) string {
	if o.LambeConfig != "" {
		return o.LambeConfig
	}
	if v := e.Getenv("ABACUS_LAMBE_CONFIG"); v != "" {
		return v
	}
	if cfg.LambeConfig != "" {
		if fi, err := os.Stat(cfg.LambeConfig); err == nil && fi.Mode().IsRegular() {
			return cfg.LambeConfig
		}
	}
	return ""
}
