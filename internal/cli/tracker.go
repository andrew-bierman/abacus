package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/trackerstore"
)

const trackerUsage = `usage: abacus tracker serve [--dir DIR]

Serve the default files tracker over task-store protocol v1: one JSON
request on stdin, one JSON response on stdout. This is the executable a
lambe command tracker (or taskstore's command adapter) points at, so the
default .tasks/ store is consumable without bd. DIR defaults to the
current directory.`

func runTracker(rest []string, d Deps) int {
	if len(rest) == 1 && (rest[0] == "--help" || rest[0] == "-h") {
		// Parse through a flag set so completion capture sees the flags.
		fs := newFlagSet("tracker serve")
		fs.SetOutput(d.Err)
		fs.StringVar(new(string), "dir", "", "")
		_ = fs.Parse(rest)
		fmt.Fprint(d.Out, trackerUsage)
		return core.ExitOK
	}
	if len(rest) == 0 || rest[0] != "serve" {
		fmt.Fprint(d.Err, trackerUsage)
		return core.ExitUsage
	}
	fs := newFlagSet("tracker serve")
	fs.SetOutput(d.Err)
	dir := ""
	fs.StringVar(&dir, "dir", "", "project directory holding .tasks/ (default: current directory)")
	if err := fs.Parse(rest[1:]); err != nil {
		if err == flag.ErrHelp {
			fmt.Fprint(d.Out, trackerUsage)
			return core.ExitOK
		}
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "tracker serve: unexpected argument %q\n", fs.Arg(0))
		return core.ExitUsage
	}
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			fmt.Fprintf(d.Err, "tracker serve: %s\n", core.Sanitize(err.Error()))
			return core.ExitFail
		}
	} else if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := trackerstore.Serve(ctx, dir, d.In, d.Out); err != nil {
		fmt.Fprintf(d.Err, "tracker serve: %s\n", core.Sanitize(err.Error()))
		return core.ExitFail
	}
	return core.ExitOK
}
