package cli

import (
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// topCommands are the commands completion offers, in the order usage lists them.
var topCommands = []string{"board", "tasks", "leases", "queues", "agents", "factory", "sessions", "workspaces", "where", "monitor", "tui", "search", "rex", "tool", "skill", "setup", "init", "up", "probe", "config", "schema", "serve", "version", "doctor", "pace", "status", "licenses", "completion", "update", "help"}

// taskVerbs are the `tasks` subcommands, in the order the help lists them.
var taskVerbs = []string{"summary", "list", "show", "board", "graph", "history", "export", "create", "update", "close", "reopen", "label", "assign", "priority", "dep", "comment", "bulk"}

const writeFlags = "[--yes] [--dry-run] [--expect-digest DIGEST] [--json]"

// subHelp is the usage of each subcommand that has its own words; --help prints it (stdout, exit 0).
var subHelp = map[string]string{
	"tasks":          "usage: abacus tasks [summary] [--all [--root DIR]] [--json]\n       abacus tasks " + strings.Join(taskVerbs, "|") + " ...\n\nWith no verb, print the task summary. Run `abacus tasks VERB --help` for a verb.",
	"tasks summary":  "usage: abacus tasks summary [--all [--root DIR]] [--json]   (the same as abacus tasks)",
	"tasks list":     "usage: abacus tasks list [--all [--root DIR]] [--query Q] [--sort KEY] [--reverse] [--preset open|ready|blocked|closed|all] [--limit N] [--offset N] [--tree] [--json]",
	"tasks show":     "usage: abacus tasks show ID [--json]",
	"tasks board":    "usage: abacus tasks board [--all [--root DIR]] [--query Q] [--group status|priority|type] [--closed] [--json]",
	"tasks graph":    "usage: abacus tasks graph [ID | --whole] [--depth 1-6] [--json]",
	"tasks history":  "usage: abacus tasks history ID [--limit N] [--json]",
	"tasks export":   "usage: abacus tasks export --format " + exportFormats + " [--demo | --tracker DIR]\n\nExport all statuses from one tracker to stdout.",
	"tasks create":   "usage: abacus tasks create --title TITLE [--description TEXT] [--type TYPE] [--priority 0-4] " + writeFlags,
	"tasks update":   "usage: abacus tasks update ID [--title TITLE] [--description TEXT] [--status STATUS] [--priority 0-4] " + writeFlags,
	"tasks close":    "usage: abacus tasks close ID [--reason TEXT] " + writeFlags,
	"tasks reopen":   "usage: abacus tasks reopen ID [--reason TEXT] " + writeFlags,
	"tasks label":    "usage: abacus " + editVerbs["label"] + " " + writeFlags,
	"tasks assign":   "usage: abacus " + editVerbs["assign"] + " " + writeFlags,
	"tasks priority": "usage: abacus " + editVerbs["priority"] + " " + writeFlags,
	"tasks dep":      "usage: abacus " + editVerbs["dep"] + " " + writeFlags,
	"tasks comment":  "usage: abacus " + editVerbs["comment"] + " " + writeFlags,
	"tasks bulk":     "usage: abacus " + bulkUsage + "\n\nChanges up to 25 tasks with one confirmation; a task that changed since it was read is skipped and reported.",
	"board":          "usage: abacus board [--json]\n       abacus board post CHANNEL TEXT " + writeFlags + "\n       abacus board reply ID TEXT " + writeFlags,
	"board post":     "usage: abacus board post CHANNEL TEXT [--text TEXT] " + writeFlags,
	"board reply":    "usage: abacus board reply ID TEXT [--text TEXT] " + writeFlags,
	"rex":            "usage: abacus rex layout [--new NAME] [--yes] [--dry-run] [--json]\n\nOpens the cockpit tabs in a terminal workspace; it only opens tabs.",
	"rex layout":     "usage: abacus rex layout [--new NAME] [--yes] [--dry-run] [--json]",
	"config":         "usage: abacus config [--json]\n       abacus config list|show [--json] | get KEY | set KEY VALUE | unset KEY | edit | path | schema | example\n\nWith no verb, print where the settings files are, what is set and what to run next. --global and --project pick the file.\nkeys: " + strings.Join(core.ConfigKeys, ", "),
	"schema":         "usage: abacus schema [NAME] [--out DIR [--force]] [--json]\n\nWith no NAME, list the schemas of the --json outputs (JSON Schema, draft 2020-12; every document carries schema_version 1).\nWith a NAME, print that schema. With --out DIR, write every schema to DIR as NAME.json. Writes only into DIR, and never over a symbolic link or a file that is not an abacus schema (--force replaces the latter).",
	"monitor":        monitorUsage,
	"serve":          serveUsage,
	"init":           programUsage(initUsage),
	"up":             programUsage(upUsage),
	"probe":          programUsage(probeUsage),
	"licenses":       "usage: abacus licenses\n\nPrints the third-party notices and license texts carried in this file.",
	"completion":     "usage: abacus completion bash|zsh|fish\n\nPrints a shell completion script, for example: source <(abacus completion bash)",
	"update":         "usage: abacus update [--check] [--version vX.Y.Z] [--checksum-only]\n\nDownloads the latest release (or the one named), checks its sha256 against the release's SHA256SUMS, verifies its build attestation (it must come from this project's release workflow at that tag) and replaces this binary. It runs only when you type it; abacus never checks for updates on its own.\n--check only reports whether a newer release exists. --checksum-only skips the attestation check, for a release that has none (before 0.14.0); a failed verification is always refused. A copy installed by Homebrew is not changed: run `brew upgrade abacus`.",
	"tool":           toolUsage,
	"tool list":      "usage: abacus tool list [--json]",
	"skill":          skillUsage,
	"help":           "usage: abacus help [command]",
}

// programUsage is a usage text that names only the command (`usage: init ...`), as help prints it: with the
// program name in front, like every other command's.
func programUsage(usage string) string {
	rest := strings.TrimPrefix(strings.TrimRight(usage, "\n"), "usage: ")
	return "usage: abacus " + strings.TrimPrefix(rest, "abacus ")
}

// purposes is the one-line description of each command whose help is generated from its flags.
var purposes = map[string]string{
	"leases":     "Held, stale and free leases.",
	"queues":     "Runs, queue, attention and history.",
	"agents":     "Every running coding agent.",
	"factory":    "Live host lanes, moving cards and needs-you attention.",
	"sessions":   "Rex triage sessions in needs-you, working and quiet buckets; --json.",
	"where":      "Everything abacus reads and writes, and where; --json for agents.",
	"workspaces": "Every workspace (tracker) under the roots, with counts and whether it could be read. --root DIR, or the roots setting.",
	"search":     "Find tasks, board threads, leases and runs. Words and flags may be mixed.",
	"setup":      "Report first-run setup and, with --yes, perform it.",
	"version":    "Print versions and which providers were detected.",
	"doctor":     "Health checks across providers; --repo audits plain-file repo contracts.",
	"pace":       "Repository metrics, limits and week-over-week alerts (read only).",
	"status":     "State summary across providers and fleet domains.",
	"tui":        "The interactive cockpit.",
}

// newFlagSet is a flag set whose help (on --help and after a bad flag) is the command's usage:
// the subHelp text when there is one, else a description and the flags with two dashes.
func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.Usage = func() {
		w := fs.Output()
		if t, ok := subHelp[name]; ok {
			fmt.Fprintln(w, t)
			return
		}
		fmt.Fprintf(w, "usage: abacus %s [flags]\n", name)
		if p := purposes[name]; p != "" {
			fmt.Fprintf(w, "\n%s\n", p)
		}
		fmt.Fprintln(w, "\nflags:")
		fs.VisitAll(func(f *flag.Flag) {
			v, u := flag.UnquoteUsage(f)
			if v != "" {
				v = " " + v
			}
			fmt.Fprintf(w, "  --%s%s  %s\n", f.Name, v, u)
		})
	}
	return fs
}

func wantsHelp(args []string) bool {
	if len(args) == 0 {
		return false
	}
	if args[0] == "help" {
		return true
	}
	last := args[len(args)-1]
	if last != "-h" && last != "--help" {
		return false
	}
	// a -h right after a free-text flag is that flag's value (--text "$MSG"), not a request for help
	if len(args) >= 2 {
		prev := args[len(args)-2]
		if strings.HasPrefix(prev, "-") && !strings.HasPrefix(prev, "---") && freeTextFlags[strings.TrimLeft(prev, "-")] {
			return false
		}
	}
	return true
}

// freeTextFlags take any text as their value, so a value of -h or --help is text (see wantsHelp).
var freeTextFlags = map[string]bool{"text": true, "title": true, "description": true, "reason": true, "value": true}

// runHelp answers `help [command...]`, `-h` and `--help` anywhere a command ends: usage on stdout, exit 0.
// Known commands without custom usage use their flag parser to print help.
func runHelp(args []string, d Deps) (int, bool) {
	words := args
	if len(words) > 0 && words[0] == "help" {
		words = words[1:]
	}
	for len(words) > 0 && (words[len(words)-1] == "-h" || words[len(words)-1] == "--help") {
		words = words[:len(words)-1]
	}
	if len(words) == 0 {
		fprintUsage(d.Out)
		return core.ExitOK, true
	}
	for n := len(words); n > 0; n-- {
		if t, ok := subHelp[strings.Join(words[:n], " ")]; ok {
			fmt.Fprintln(d.Out, t)
			return core.ExitOK, true
		}
	}
	if slices.Contains(topCommands, words[0]) {
		// Pass only --help so parsing stops before the command can do any work.
		d.Err = d.Out
		dispatch([]string{words[0], "--help"}, d)
		return core.ExitOK, true
	}
	return 0, false
}

func fprintUsage(w io.Writer) {
	fmt.Fprint(w, usageText())
}

// complete lists the words that can follow `abacus` and `abacus tasks`, for the completion scripts.
func completionScript(shell string) (string, bool) {
	top := strings.Join(topCommands, " ")
	tv := strings.Join(taskVerbs, " ")
	var names []string
	for _, t := range core.BridgeTools {
		names = append(names, t.Name)
	}
	tn := "list " + strings.Join(names, " ")
	sv := "show path install"
	switch shell {
	case "bash":
		return fmt.Sprintf("_abacus() {\n  local cur=${COMP_WORDS[COMP_CWORD]}\n  if [ \"$COMP_CWORD\" -eq 1 ]; then COMPREPLY=($(compgen -W \"%s\" -- \"$cur\"))\n  elif [ \"$COMP_CWORD\" -eq 2 ] && [ \"${COMP_WORDS[1]}\" = tasks ]; then COMPREPLY=($(compgen -W \"%s\" -- \"$cur\"))\n  elif [ \"$COMP_CWORD\" -eq 2 ] && [ \"${COMP_WORDS[1]}\" = tool ]; then COMPREPLY=($(compgen -W \"%s\" -- \"$cur\"))\n  elif [ \"$COMP_CWORD\" -eq 2 ] && [ \"${COMP_WORDS[1]}\" = skill ]; then COMPREPLY=($(compgen -W \"%s\" -- \"$cur\"))\n  fi\n}\ncomplete -F _abacus abacus\n", top, tv, tn, sv), true
	case "zsh":
		return fmt.Sprintf("#compdef abacus\n_abacus() {\n  if (( CURRENT == 2 )); then compadd %s\n  elif (( CURRENT == 3 )) && [[ $words[2] == tasks ]]; then compadd %s\n  elif (( CURRENT == 3 )) && [[ $words[2] == tool ]]; then compadd %s\n  elif (( CURRENT == 3 )) && [[ $words[2] == skill ]]; then compadd %s\n  fi\n}\ncompdef _abacus abacus\n", top, tv, tn, sv), true
	case "fish":
		var b strings.Builder
		fmt.Fprintf(&b, "complete -c abacus -f -n '__fish_use_subcommand' -a '%s'\n", top)
		fmt.Fprintf(&b, "complete -c abacus -f -n '__fish_seen_subcommand_from tasks' -a '%s'\n", tv)
		fmt.Fprintf(&b, "complete -c abacus -f -n '__fish_seen_subcommand_from tool' -a '%s'\n", tn)
		fmt.Fprintf(&b, "complete -c abacus -f -n '__fish_seen_subcommand_from skill' -a '%s'\n", sv)
		return b.String(), true
	}
	return "", false
}

func runCompletion(args []string, d Deps) int {
	if len(args) != 1 {
		fmt.Fprintln(d.Err, subHelp["completion"])
		return core.ExitUsage
	}
	s, ok := completionScript(args[0])
	if !ok {
		fmt.Fprintf(d.Err, "completion: unknown shell %q (bash, zsh or fish)\n", core.Sanitize(args[0]))
		return core.ExitUsage
	}
	fmt.Fprint(d.Out, s)
	return core.ExitOK
}
