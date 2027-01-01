package cli_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/adapters/lambe/module"
	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/demo"
	"github.com/andrew-bierman/abacus/internal/tui"
)

func TestDemoModeLabelsAreNeverConnectedLive(t *testing.T) {
	mods := []core.Module{
		lambe.NewDemo(),
		demo.NewLeases(),
		demo.NewTasks(),
		demo.NewBoard(),
		demo.NewAgents(),
	}
	commands := [][]string{
		{"tasks"},
		{"leases"},
		{"board"},
		{"queues"},
		{"agents"},
		{"workspaces"},
		{"status"},
		{"monitor", "--once"},
	}
	for _, via := range []string{"flag", "env"} {
		for _, base := range commands {
			name := via + "/" + strings.Join(base, " ")
			t.Run(name, func(t *testing.T) {
				args := append([]string{}, base...)
				var getenv func(string) string
				if via == "flag" {
					t.Setenv("ABACUS_DEMO", "")
					args = append(args, "--demo")
				} else {
					t.Setenv("ABACUS_DEMO", "1")
					getenv = func(k string) string {
						if k == "ABACUS_DEMO" {
							return "1"
						}
						return ""
					}
				}
				var out, errOut bytes.Buffer
				code := cli.Run(args, cli.Deps{
					Out:             &out,
					Err:             &errOut,
					Version:         "test",
					Now:             func() time.Time { return contractNow },
					Getenv:          getenv,
					MonitorSnapshot: tui.MonitorSnapshot,
					Build:           func(cli.Options) *core.Registry { return core.NewRegistry(mods...) },
				})
				got := out.String()
				if code != 0 {
					t.Fatalf("exit=%d out=%q err=%q", code, got, errOut.String())
				}
				if !strings.Contains(strings.ToLower(got), "demo") {
					t.Errorf("stdout does not mention demo:\n%s", got)
				}
				if strings.Contains(got, "(live)") {
					t.Errorf("stdout contains (live):\n%s", got)
				}
			})
		}
	}
}
