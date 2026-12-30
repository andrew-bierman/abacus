package probes

import (
	"context"
	"strings"
)

// Probe commands and probes.d scripts are the user's own programs: they keep the environment they need
// (PATH, HOME, the tokens of the tools they call). They do not get the variables abacus itself reads
// bearer tokens from, which would let any probe script answer as the host or call the other hosts,
// nor the variables that make a child load code nobody chose.

type withoutEnvKey struct{}

// WithoutEnv names variables to keep from the commands run under ctx, on top of what CommandEnv
// always drops. Empty names are ignored.
func WithoutEnv(ctx context.Context, names ...string) context.Context {
	prev, _ := ctx.Value(withoutEnvKey{}).(map[string]bool)
	drop := make(map[string]bool, len(prev)+len(names))
	for n := range prev {
		drop[n] = true
	}
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			drop[n] = true
		}
	}
	return context.WithValue(ctx, withoutEnvKey{}, drop)
}

// LoaderEnv reports whether name is one of the variables that make a process load code or run a
// startup file: the dynamic loader's (DYLD_*, LD_*) and the shell's (BASH_ENV, ENV).
func LoaderEnv(name string) bool {
	return strings.HasPrefix(name, "DYLD_") || strings.HasPrefix(name, "LD_") || name == "BASH_ENV" || name == "ENV"
}

// CommandEnv is the environment a probe command or drop-in runs in: env without the loader
// variables and without the names WithoutEnv put on ctx. It never returns nil, so an empty
// result is an empty environment, not the parent's.
func CommandEnv(ctx context.Context, env []string) []string {
	drop, _ := ctx.Value(withoutEnvKey{}).(map[string]bool)
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if LoaderEnv(name) || drop[name] {
			continue
		}
		out = append(out, kv)
	}
	return out
}
