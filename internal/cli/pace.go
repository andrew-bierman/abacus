package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/pace"
)

// runPace is `abacus pace [--json] [--repo DIR] [--limits FILE]`: offline, read-only git
// metrics across a repository, checked against the plain-file limits thresholds.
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
		cwd, err := os.Getwd()
		if err != nil {
			return failf(d, core.CodeFailed, "pace: cannot find the current folder: %v\n", err)
		}
		repo = cwd
	} else if abs, err := filepath.Abs(repo); err == nil {
		repo = abs
	}
	ctx, cancel := d.withTimeout(cliTimeout)
	defer cancel()
	rep, err := pace.Analyze(ctx, pace.Options{Repo: repo, LimitsPath: limits, Now: d.now()})
	if err != nil {
		if *asJSON {
			jsonOut(d.Out, rep) // the report carries available/error/limits_error
			return core.ExitFail
		}
		if rep.Available { // metrics were read but an explicit limits file failed
			_ = pace.RenderText(d.Out, rep)
			return core.ExitFail
		}
		return failf(d, core.CodeFailed, "pace: %v\n", err)
	}
	if *asJSON {
		jsonOut(d.Out, rep)
		return core.ExitOK
	}
	_ = pace.RenderText(d.Out, rep)
	return core.ExitOK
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
