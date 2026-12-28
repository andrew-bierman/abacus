package cli

import (
	"path/filepath"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// normalizeOptionalRepo lets `doctor --repo` take an optional folder: a bare --repo (at the end or
// followed by another flag) becomes --repo=., while `--repo DIR` and `--repo=DIR` pass through.
func normalizeOptionalRepo(args []string) []string {
	out := make([]string, 0, len(args)+1)
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			out = append(out, args[i:]...)
			break
		}
		if a == "-repo" || a == "--repo" {
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				out = append(out, a+"=.")
				continue
			}
			out = append(out, a, args[i+1])
			i++
			continue
		}
		out = append(out, a)
	}
	return out
}

// runDoctorRepo is `abacus doctor --repo [DIR] [--json]`: the strictly read-only, offline audit of
// a repository's plain-file contracts. It never builds providers or runs external tools.
// The audit engine (internal/core/repoaudit) is being built in parallel; this stub wires the CLI
// surface and reports a failure until that package lands.
func runDoctorRepo(d Deps, dir string, asJSON bool) int {
	if dir == "" {
		dir = "."
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	_ = asJSON
	return failf(d, core.CodeFailed, "doctor --repo: repo audit engine not available yet (repo %s)\n", core.Sanitize(dir))
}
