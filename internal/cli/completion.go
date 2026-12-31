package cli

import (
	"flag"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// `abacus completion SHELL` prints a script that offers the commands, their verbs, their flags and the values of
// the flags that take one of a fixed set. Nothing here is a second list of flags: each command is asked for its
// own (parserFlags), so a flag added to a command is completed without a change here.

// completionShells are the shells there is a script for.
var completionShells = []string{"bash", "zsh", "fish"}

// pathFlags take a file or a folder, so the shell completes file names after them.
var pathFlags = []string{"config", "lambe-config", "limits", "out", "root", "tasks-dir", "tracker"}

// flagValues are the values of the flags that take one of a fixed set, from the lists the commands check.
func flagValues() map[string][]string {
	presets := make([]string, 0, len(taskview.Presets))
	for _, p := range taskview.Presets {
		presets = append(presets, string(p))
	}
	return map[string][]string{
		"format": sorted(strings.Split(exportFormats, "|")),
		"preset": sorted(presets),
		"group":  sorted(taskview.Groups),
		"op":     slices.Sorted(maps.Keys(bulkOps)),
		"theme":  sorted(core.MonitorThemes),
	}
}

// compFlag is one flag as completion needs it: its name, and whether the next word is its value.
type compFlag struct {
	name  string
	value bool
}

// compNode is a place on the command line: a command ("tasks") or a command and its verb ("tasks list").
type compNode struct {
	path  string
	words []string // what can come right after it
	flags []compFlag
	// leading flags come right after the path only: what follows `tool NAME` belongs to the tool
	leading bool
}

func sorted(list []string) []string { return slices.Sorted(slices.Values(list)) }

// completionVerbs are the verbs of a command, or the tools `tool` runs.
func completionVerbs(cmd string) []string {
	switch cmd {
	case "tasks":
		return taskVerbs
	case "board":
		return boardVerbs
	case "queues":
		return queueVerbs
	case "config":
		return configVerbs
	case "rex":
		return rexVerbs
	case "skill":
		return skillVerbs
	case "probe":
		return probeVerbs
	case "addon":
		return []string{"list", "install", "remove"}
	case "pack":
		return []string{"list", "show", "install", "remove"}
	case "tracker":
		return []string{"serve"}
	case "tool":
		names := []string{"list"}
		for _, t := range core.BridgeTools {
			names = append(names, t.Name)
		}
		return names
	}
	return nil
}

// completionNodes is everything the scripts know, in a fixed order.
func completionNodes() []compNode {
	var out []compNode
	for _, cmd := range sorted(topCommands) {
		verbs := sorted(completionVerbs(cmd))
		n := compNode{path: cmd, words: verbs, flags: completionFlags(cmd, "")}
		switch cmd {
		case "completion":
			n.words = sorted(completionShells)
		case "help":
			n.words = sorted(topCommands)
		}
		out = append(out, n)
		for _, v := range verbs {
			n := compNode{path: cmd + " " + v, flags: completionFlags(cmd, v), leading: cmd == "tool" && v != "list"}
			if cmd == "config" && (v == "get" || v == "set" || v == "unset") {
				n.words = sorted(core.ConfigKeys)
			}
			out = append(out, n)
		}
	}
	return out
}

// completionFlags are the flags of a command or verb, sorted: the ones its parser takes, and any its usage
// names that the parser did not report (a command that reads its flags by hand).
func completionFlags(cmd, verb string) []compFlag {
	found := map[string]bool{"help": false} // name -> takes a value
	usage := usageFlags(cmd, verb)
	if cmd == "tool" && verb != "list" {
		usage = nil // `abacus tool --project X` is not a command line: the flags come after the tool's name
		if verb != "" {
			usage = usageFlags("tool", "")
		}
	}
	if fs := parserFlags(cmd, verb); fs != nil {
		fs.VisitAll(func(f *flag.Flag) {
			if len(f.Name) == 1 { // -q is short for --query
				return
			}
			b, ok := f.Value.(interface{ IsBoolFlag() bool })
			found[f.Name] = !ok || !b.IsBoolFlag()
		})
	}
	for name, value := range usage {
		if _, ok := found[name]; !ok {
			found[name] = value
		}
	}
	out := make([]compFlag, 0, len(found))
	for _, name := range slices.Sorted(maps.Keys(found)) {
		out = append(out, compFlag{name, found[name]})
	}
	return out
}

// flagCapture is the stderr of a command that is run with --help only to learn its flags: newFlagSet's usage
// hands it the flag set instead of printing. built says that the command went on to its providers, which help
// never does (a test holds every command to that).
type flagCapture struct {
	fs    *flag.FlagSet
	built bool
}

func (c *flagCapture) Write(p []byte) (int, error) { return len(p), nil }

// captureFlags runs one command line that ends in --help. Like runHelp, it relies on parsing to stop there,
// before the command does any work; a command that did not stop would find no providers.
func captureFlags(args ...string) *flagCapture {
	c := &flagCapture{}
	dispatch(args, Deps{
		Out: io.Discard, Err: c,
		Build:  func(Options) *core.Registry { c.built = true; return core.NewRegistry() },
		Getenv: func(string) string { return "" },
	})
	return c
}

// parserFlags is the flag set a command or verb parses its line with, or nil when it has none.
func parserFlags(cmd, verb string) *flag.FlagSet {
	switch cmd {
	case "completion", "help", "licenses":
		return nil // no flags
	case "rex", "probe":
		if verb == "" {
			return nil // nothing without a verb
		}
	case "tool":
		if verb != "list" {
			return nil // the tool gets the flags
		}
	case "skill":
		if verb != "install" {
			return nil
		}
	}
	if verb == "" {
		return captureFlags(cmd, "--help").fs
	}
	if fs := captureFlags(cmd, verb, "--help").fs; fs != nil {
		return fs
	}
	// show, update, post and others want an id or a channel before their flags
	return captureFlags(cmd, verb, "x", "--help").fs
}

// usageFlagRE is a flag in a usage line, and the value after it when it takes one.
var usageFlagRE = regexp.MustCompile(`--([a-z][a-z-]*)( [A-Za-z0-9<][^\s\]]*)?`)

// usageFlags are the flags the usage lines of a command or verb name, and whether each takes a value. A line
// about a verb (`abacus board post ...`) is not about the command alone, and prose is not read: it may name a
// flag only to say there is none.
func usageFlags(cmd, verb string) map[string]bool {
	text, own := subHelp[strings.TrimSpace(cmd+" "+verb)]
	if !own {
		text = subHelp[cmd]
	}
	out := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		_, rest, ok := strings.Cut(line, "abacus "+cmd+" ")
		if !ok {
			continue
		}
		word, _, _ := strings.Cut(rest, " ")
		named := strings.Split(word, "|")
		if verb == "" && slices.Contains(completionVerbs(cmd), named[0]) || verb != "" && !slices.Contains(named, verb) {
			continue
		}
		for _, m := range usageFlagRE.FindAllStringSubmatch(rest, -1) {
			out[m[1]] = m[2] != ""
		}
	}
	return out
}

// dashed is the flags as they are typed; valuesOnly keeps the ones that take a value.
func dashed(flags []compFlag, valuesOnly bool) []string {
	var out []string
	for _, f := range flags {
		if f.value || !valuesOnly {
			out = append(out, "--"+f.name)
		}
	}
	return out
}

func completionScript(shell string) (string, bool) {
	switch shell {
	case "bash":
		return bashCompletion(completionNodes()), true
	case "zsh":
		return zshCompletion(completionNodes()), true
	case "fish":
		return fishCompletion(completionNodes()), true
	}
	return "", false
}

// verbPaths are the two-word paths, each in the given quotes.
func verbPaths(nodes []compNode, quote, sep string) string {
	var out []string
	for _, n := range nodes {
		if strings.Contains(n.path, " ") {
			out = append(out, quote+n.path+quote)
		}
	}
	return strings.Join(out, sep)
}

// nodeCases is the body of the `case "$node"` bash and zsh share: the words that can come next (cands), the
// flags, and which of them take a value (takes).
func nodeCases(nodes []compNode) string {
	var b strings.Builder
	for _, n := range nodes {
		cands, flags := n.words, dashed(n.flags, false)
		if n.leading {
			cands, flags = append(slices.Clone(cands), flags...), nil
		}
		fmt.Fprintf(&b, "    \"%s\") cands=\"%s\" flags=\"%s\" takes=\"%s\" ;;\n", n.path,
			strings.Join(cands, " "), strings.Join(flags, " "), strings.Join(dashed(n.flags, true), " "))
	}
	return b.String()
}

// valueCases is the body of the `case "$prev"` bash and zsh share: what to offer as the value of a flag. words
// is the shell's way to offer a list (%s) and files its way to offer file names.
func valueCases(words, files string) string {
	var b strings.Builder
	values := flagValues()
	for _, name := range slices.Sorted(maps.Keys(values)) {
		fmt.Fprintf(&b, "        --%s) "+words+" ;;\n", name, strings.Join(values[name], " "))
	}
	fmt.Fprintf(&b, "        --%s) %s ;;\n", strings.Join(pathFlags, "|--"), files)
	return b.String()
}

// topWords is what can be the first word.
func topWords() string { return strings.Join(sorted(topCommands), " ") }

// bashCompletion keeps to what bash 3.2 (macOS) has: no associative arrays, and compopt only when it exists.
func bashCompletion(nodes []compNode) string {
	return `# bash completion for abacus
_abacus() {
  local cur prev node pos offer='' cands='' flags='' takes=''
  COMPREPLY=()
  cur=${COMP_WORDS[COMP_CWORD]}
  if [ "$COMP_CWORD" -eq 1 ]; then
    COMPREPLY=($(compgen -W "` + topWords() + ` --help --version" -- "$cur"))
    return
  fi
  prev=${COMP_WORDS[COMP_CWORD-1]}
  node=${COMP_WORDS[1]} pos=2
  if [ "$COMP_CWORD" -gt 2 ]; then
    case "${COMP_WORDS[1]} ${COMP_WORDS[2]}" in
      ` + verbPaths(nodes, `"`, "|") + `) node="${COMP_WORDS[1]} ${COMP_WORDS[2]}" pos=3 ;;
    esac
  fi
  case "$node" in
` + nodeCases(nodes) + `  esac
  case " $takes " in
    *" $prev "*)
      case "$prev" in
` + valueCases(`COMPREPLY=($(compgen -W "%s" -- "$cur"))`,
		`local IFS=$'\n'; compopt -o filenames 2>/dev/null; COMPREPLY=($(compgen -f -- "$cur"))`) + `      esac
      return ;;
  esac
  if [ "$COMP_CWORD" -eq "$pos" ]; then offer=$cands; fi
  case "$cur" in
    -*) offer="$offer $flags" ;;
  esac
  COMPREPLY=($(compgen -W "$offer" -- "$cur"))
}
complete -F _abacus abacus
`
}

// zshCompletion works both sourced and as a file named _abacus on fpath, where the first tab runs the file.
// (Its variables stay clear of path and words, which zsh reserves.)
func zshCompletion(nodes []compNode) string {
	return `#compdef abacus
_abacus() {
  local cur=$words[CURRENT] prev=$words[CURRENT-1]
  local node pos offer cands flags takes
  if (( CURRENT == 2 )); then
    if [[ $cur == -* ]]; then
      compadd -- --help --version
    else
      compadd -- ` + topWords() + `
    fi
    return
  fi
  node=$words[2] pos=3
  if (( CURRENT > 3 )); then
    case "$words[2] $words[3]" in
      ` + verbPaths(nodes, `"`, "|") + `) node="$words[2] $words[3]" pos=4 ;;
    esac
  fi
  case "$node" in
` + nodeCases(nodes) + `  esac
  case " $takes " in
    *" $prev "*)
      case "$prev" in
` + valueCases("compadd -- %s", "_files") + `      esac
      return ;;
  esac
  if (( CURRENT == pos )); then offer=$cands; fi
  if [[ $cur == -* ]]; then offer="$offer $flags"; fi
  compadd -- ${=offer}
}
if [[ $funcstack[1] == _abacus ]]; then
  _abacus "$@"
else
  compdef _abacus abacus
fi
`
}

func fishCompletion(nodes []compNode) string {
	var b strings.Builder
	b.WriteString(`# fish completion for abacus
function __abacus_node
    set -l w (commandline -opc)
    if not set -q w[2]
        return 0
    end
    if set -q w[3]; and contains -- "$w[2] $w[3]" ` + verbPaths(nodes, "'", " ") + `
        echo "$w[2] $w[3]"
    else
        echo $w[2]
    end
end
# __abacus_is NODE [COUNT...]: the line is at NODE, with one of these counts of words before the cursor
function __abacus_is
    set -l node (__abacus_node)
    test "$node" = "$argv[1]"; or return 1
    set -q argv[2]; or return 0
    contains -- (count (commandline -opc)) $argv[2..-1]
end
complete -c abacus -f
`)
	fmt.Fprintf(&b, "complete -c abacus -n '__abacus_is \"\" 1' -a '%s'\n", topWords())
	b.WriteString("complete -c abacus -n '__abacus_is \"\" 1' -l help\ncomplete -c abacus -n '__abacus_is \"\" 1' -l version\n")
	values := flagValues()
	for _, n := range nodes {
		cond := fmt.Sprintf(`__abacus_is "%s"`, n.path)
		after := strings.Count(n.path, " ") + 2 // abacus and the path's words
		if len(n.words) > 0 {
			fmt.Fprintf(&b, "complete -c abacus -n '%s %d' -a '%s'\n", cond, after, strings.Join(n.words, " "))
		}
		if n.leading { // right after the tool's name, and then the flag's own value
			cond += fmt.Sprintf(" %d %d", after, after+1)
		}
		for _, f := range n.flags {
			value := ""
			switch {
			case !f.value:
			case values[f.name] != nil:
				value = fmt.Sprintf(" -x -a '%s'", strings.Join(values[f.name], " "))
			case slices.Contains(pathFlags, f.name):
				value = " -r -F"
			default:
				value = " -x"
			}
			fmt.Fprintf(&b, "complete -c abacus -n '%s' -l %s%s\n", cond, f.name, value)
		}
	}
	return b.String()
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
