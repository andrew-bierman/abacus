package app

import (
	"os"
	"os/exec"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

// LambeAdapterArgv resolves the factory.v1 adapter for Queues, the one writes
// go through: an explicit ABACUS_FACTORY_ADAPTER or factory_adapter setting wins
// (unless it names a built-in read-only adapter, which has no queue and cannot
// act: FactorySources shows that one beside lambe), else the built-in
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
	argv, set := configuredAdapter(e)
	if set && !readOnlyBuiltin(argv) {
		return argv
	}
	return builtinLambe(e, o)
}

// configuredAdapter is the ABACUS_FACTORY_ADAPTER or factory_adapter command. set with no
// command is an unreadable ABACUS_FACTORY_ADAPTER: nothing runs in its place.
func configuredAdapter(e Env) (argv []string, set bool) {
	if v := e.Getenv("ABACUS_FACTORY_ADAPTER"); v != "" {
		argv, _ := core.ParseFactoryAdapter(v)
		return argv, true
	}
	if e.Config.Path != "" {
		if c, err := e.Config.Load(); err == nil && len(c.FactoryAdapter) > 0 {
			return c.FactoryAdapter, true
		}
	}
	return nil, false
}

// readOnlyBuiltin: abacus's own adapters that claim neither a queue nor actions.
func readOnlyBuiltin(argv []string) bool {
	b := core.BuiltinAdapter(argv)
	return b == "omnigent" || b == "gc"
}

// FactorySources is the adapters the factory view reads beside LambeAdapterArgv's, with no
// setting needed: lambe, when a configured adapter has taken its place, and omnigent, when it is
// installed and omnigentServer (omnigent.ServerURL) names a server to read.
func FactorySources(e Env, o cli.Options, omnigentServer string) []core.FactorySource {
	if o.Demo {
		return nil
	}
	var out []core.FactorySource
	argv, _ := configuredAdapter(e)
	name := core.NewFactorySource(argv).Name
	if readOnlyBuiltin(argv) {
		out = append(out, core.NewFactorySource(argv))
	} else if len(argv) > 0 && name != "lambe" {
		if l := builtinLambe(e, o); l != nil {
			out = append(out, core.NewFactorySource(l))
		}
	}
	if name == "omnigent" || omnigentServer == "" {
		return out
	}
	bin := e.Getenv("OMNIGENT_BIN")
	if bin == "" {
		bin, _ = exec.LookPath("omnigent")
	}
	self, err := os.Executable()
	if bin == "" || err != nil {
		return out
	}
	return append(out, core.NewFactorySource([]string{self, "adapter", "omnigent", "--omnigent-bin", bin}))
}

// builtinLambe is `abacus adapter lambe` with the lambe abacus resolved, or nil without one.
func builtinLambe(e Env, o cli.Options) []string {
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
