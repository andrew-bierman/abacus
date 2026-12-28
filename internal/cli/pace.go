package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/andrew-bierman/abacus/internal/core"
)

// runPace is `abacus pace [--json] [--repo DIR] [--limits FILE]`: offline, read-only git
// metrics across a repository, checked against the plain-file limits thresholds.
// The metrics engine (internal/pace) is being built in parallel; this stub wires the CLI
// surface and reports a failure until that package lands.
func runPace(rest []string, d Deps) int {
	fs := newFlagSet("pace")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	var repo, limits string
	fs.StringVar(&repo, "repo", "", "repository folder to measure (default: the current folder)")
	fs.StringVar(&limits, "limits", "", "plain-file limits.json thresholds (default: the repository's limits.json)")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "pace: unexpected argument %q\n", core.Sanitize(fs.Arg(0)))
		return core.ExitUsage
	}
	if flagGiven(fs, "repo") && repo == "" {
		fmt.Fprintln(d.Err, "pace: --repo needs a folder")
		return core.ExitUsage
	}
	if flagGiven(fs, "limits") && limits == "" {
		fmt.Fprintln(d.Err, "pace: --limits needs a file")
		return core.ExitUsage
	}
	if repo == "" {
		if cwd, err := os.Getwd(); err == nil {
			repo = cwd
		}
	} else if abs, err := filepath.Abs(repo); err == nil {
		repo = abs
	}
	_ = limits
	if *asJSON {
		return failf(d, core.CodeNotConnected, "pace: metrics engine not available yet (repo %s)\n", core.Sanitize(repo))
	}
	fmt.Fprintln(d.Err, "pace: metrics engine not available yet")
	return core.ExitFail
}

func flagGiven(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}
