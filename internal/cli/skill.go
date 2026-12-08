package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/skills"
)

const skillUsage = `usage: abacus skill show
       abacus skill path
       abacus skill install [--yes] [--dry-run]

show prints the agent skill (the guide that teaches a coding agent to use abacus); it is built into this
program, so it always matches this version. path prints where install puts it. install writes it as
SKILL.md into ~/.claude/skills/abacus and ~/.agents/skills/abacus, after you confirm (--yes skips the
question, --dry-run only shows the plan). It replaces only a SKILL.md that is already abacus's own.`

// skillTargets are the files install writes.
func skillTargets() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return []string{
		filepath.Join(home, ".claude", "skills", brand.Name, "SKILL.md"),
		filepath.Join(home, ".agents", "skills", brand.Name, "SKILL.md"),
	}, nil
}

func runSkill(rest []string, d Deps) int {
	if len(rest) == 0 {
		fmt.Fprintln(d.Err, skillUsage)
		return core.ExitUsage
	}
	switch rest[0] {
	case "show":
		if len(rest) > 1 {
			fmt.Fprintf(d.Err, "skill show: unexpected argument %q\n", rest[1])
			return core.ExitUsage
		}
		fmt.Fprint(d.Out, skills.Abacus)
		return core.ExitOK
	case "path":
		ts, err := skillTargets()
		if err != nil {
			return failf(d, core.CodeFailed, "skill path: %v\n", err)
		}
		fmt.Fprintln(d.Out, strings.Join(ts, "\n"))
		return core.ExitOK
	case "install":
		return runSkillInstall(rest[1:], d)
	}
	fmt.Fprintln(d.Err, skillUsage)
	return core.ExitUsage
}

func runSkillInstall(rest []string, d Deps) int {
	fs := newFlagSet("skill install")
	fs.SetOutput(d.Err)
	var yes, dry bool
	fs.BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	fs.BoolVar(&dry, "dry-run", false, "show what would be written; write nothing")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "skill install: unexpected argument %q\n", fs.Arg(0))
		return core.ExitUsage
	}
	ts, err := skillTargets()
	if err != nil {
		return failf(d, core.CodeFailed, "skill install: %v\n", err)
	}
	for _, t := range ts {
		if why := skillRefusal(t); why != "" {
			return failf(d, core.CodeRefused, "skill install: %s: %s; nothing was written\n", t, why)
		}
		fmt.Fprintf(d.Out, "write %s\n", t)
	}
	if dry {
		return core.ExitOK
	}
	if !yes {
		fmt.Fprint(d.Err, "Install the skill? [y/N] ")
		if !confirmed(d.In) {
			fmt.Fprintln(d.Err)
			return failf(d, core.CodeRefused, "not installed: not confirmed\n")
		}
	}
	for _, t := range ts {
		if err := os.MkdirAll(filepath.Dir(t), 0o755); err != nil {
			return failf(d, core.CodeFailed, "skill install: %v\n", err)
		}
		if err := writeAtomic(t, []byte(skills.Abacus)); err != nil {
			return failf(d, core.CodeFailed, "skill install: %v\n", err)
		}
	}
	fmt.Fprintf(d.Out, "installed %d files\n", len(ts))
	return core.ExitOK
}

// skillRefusal is why path may not be written: a link or odd file, or a SKILL.md that is not abacus's.
func skillRefusal(path string) string {
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		return err.Error()
	}
	if !fi.Mode().IsRegular() {
		return "it is a link or not a regular file"
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "\nname: abacus\n") {
		return "a SKILL.md that is not abacus's is already there"
	}
	return ""
}
