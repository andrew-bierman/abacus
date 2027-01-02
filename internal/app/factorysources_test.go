package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

func sourceNames(srcs []core.FactorySource) string {
	var n []string
	for _, s := range srcs {
		n = append(n, s.Name)
	}
	return strings.Join(n, ",")
}

// What runs with each setting: the Queues adapter, and the sources beside it.
func TestFactorySources(t *testing.T) {
	const server = "https://sessions.example"
	for name, c := range map[string]struct {
		adapter, server string
		installed, demo bool
		queues, sources string // the Queues adapter's name, then the sources
	}{
		"nothing set, omnigent installed":    {server: server, installed: true, queues: "lambe", sources: "omnigent"},
		"omnigent installed without server":  {installed: true, queues: "lambe"},
		"server but omnigent not installed":  {server: server, queues: "lambe"},
		"demo":                               {server: server, installed: true, demo: true},
		"omnigent configured keeps lambe":    {adapter: `["/x/abacus","adapter","omnigent"]`, server: server, installed: true, queues: "lambe", sources: "omnigent"},
		"gc configured keeps both":           {adapter: `["/x/abacus","adapter","gc"]`, server: server, installed: true, queues: "lambe", sources: "gc,omnigent"},
		"another supervisor leads, as set":   {adapter: `["/opt/adapter.sh"]`, server: server, installed: true, queues: "adapter.sh", sources: "lambe,omnigent"},
		"lambe configured is not read twice": {adapter: `["/opt/lambe"]`, server: server, installed: true, queues: "lambe", sources: "omnigent"},
	} {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{"ABACUS_LAMBE_BIN": fakeLambe(t, t.TempDir()), "ABACUS_FACTORY_ADAPTER": c.adapter}
			e, dir := lambeTestEnv(t, env)
			bin := filepath.Join(dir, "omnibin")
			if err := os.MkdirAll(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			if c.installed {
				if err := os.WriteFile(filepath.Join(bin, "omnigent"), []byte("#!/bin/sh\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin)
			o := cli.Options{Demo: c.demo}
			if got := core.NewFactorySource(LambeAdapterArgv(e, o)).Name; got != c.queues {
				t.Errorf("queues adapter = %q, want %q", got, c.queues)
			}
			if got := sourceNames(FactorySources(e, o, c.server)); got != c.sources {
				t.Errorf("sources = %q, want %q", got, c.sources)
			}
		})
	}
}
