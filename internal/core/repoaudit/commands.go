package repoaudit

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

type cmdFinding struct {
	Code   string
	File   string
	Line   int
	Detail string
}

type scriptInfo struct {
	names   map[string]bool
	present bool
	err     string
}

func loadScripts(v *vault) scriptInfo {
	info := scriptInfo{names: map[string]bool{}}
	data, issue := v.read("package.json")
	if issue != nil {
		if issue.Code != "missing" {
			info.err = issue.Detail
		}
		return info
	}
	info.present = true
	var doc struct {
		Scripts map[string]any `json:"scripts"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		info.err = "package.json is not valid JSON"
		return info
	}
	for k := range doc.Scripts {
		info.names[k] = true
	}
	return info
}

func loadMakeTargets(v *vault) (map[string]bool, bool, string) {
	targets := map[string]bool{}
	found := false
	for _, name := range []string{"GNUmakefile", "Makefile", "makefile"} {
		data, issue := v.read(name)
		if issue != nil {
			if issue.Code == "missing" {
				continue
			}
			return targets, true, issue.Detail
		}
		found = true
		text := string(data)
		if strings.IndexByte(text, '\r') >= 0 {
			text = strings.ReplaceAll(text, "\r\n", "\n")
		}
		rest := text
		for {
			line, after, hasNL := strings.Cut(rest, "\n")
			if !strings.HasPrefix(line, "\t") {
				line = strings.TrimSpace(line)
				if line != "" && !strings.HasPrefix(line, "#") {
					if ci := strings.IndexByte(line, ':'); ci > 0 &&
						!(ci+1 < len(line) && line[ci+1] == '=') &&
						!(ci+2 < len(line) && line[ci+1] == ':' && line[ci+2] == '=') {
						left := strings.TrimSpace(line[:ci])
						right := strings.TrimSpace(line[ci+1:])
						if strings.HasPrefix(left, ".PHONY") {
							for _, t := range strings.Fields(right) {
								targets[strings.TrimSuffix(t, ":")] = true
							}
						} else {
							for _, t := range strings.Fields(left) {
								if t == "" || strings.HasPrefix(t, ".") || strings.Contains(t, "%") || strings.ContainsAny(t, "$()") {
									continue
								}
								targets[t] = true
							}
						}
					}
				}
			}
			if !hasNL {
				break
			}
			rest = after
		}
	}
	return targets, found, ""
}

var (
	justRecipeRe = regexp.MustCompile(`^@?([A-Za-z_][A-Za-z0-9_-]*)(?:\s+[^:]*)?:\s*(?:#.*)?$`)
	justAliasRe  = regexp.MustCompile(`^alias\s+([A-Za-z_][A-Za-z0-9_-]*)\s*:=`)
	importRe     = regexp.MustCompile(`(?:^|\s)@([A-Za-z0-9_][A-Za-z0-9_./-]*)`)
	inlineRe     = regexp.MustCompile("`([^`]+)`")
)

func loadJustRecipes(v *vault) (map[string]bool, bool, string) {
	recipes := map[string]bool{}
	found := false
	for _, name := range []string{"justfile", "Justfile", ".justfile"} {
		data, issue := v.read(name)
		if issue != nil {
			if issue.Code == "missing" {
				continue
			}
			return recipes, true, issue.Detail
		}
		found = true
		text := string(data)
		if strings.IndexByte(text, '\r') >= 0 {
			text = strings.ReplaceAll(text, "\r\n", "\n")
		}
		rest := text
		for {
			line, after, hasNL := strings.Cut(rest, "\n")
			t := strings.TrimSpace(line)
			if strings.IndexByte(t, ':') >= 0 {
				if m := justRecipeRe.FindStringSubmatch(t); len(m) == 2 {
					recipes[m[1]] = true
				}
				if strings.HasPrefix(t, "alias") {
					if m := justAliasRe.FindStringSubmatch(t); len(m) == 2 {
						recipes[m[1]] = true
					}
				}
			}
			if !hasNL {
				break
			}
			rest = after
		}
	}
	return recipes, found, ""
}

type findingKey struct {
	code   string
	file   string
	line   int
	detail string
}

// validateCommands statically checks commands and @imports in AGENTS.md against the scripts,
// build files and files that actually exist in the repository. It never runs a command.
func validateCommands(v *vault, agentsData []byte) []cmdFinding {
	var out []cmdFinding
	var seen map[findingKey]struct{}
	add := func(f cmdFinding) {
		f.Detail = cleanText(f.Detail)
		key := findingKey{code: f.Code, file: f.File, line: f.Line, detail: f.Detail}
		if seen == nil {
			seen = make(map[findingKey]struct{}, 4)
		} else if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, f)
	}
	var (
		scriptsLoaded bool
		scripts       scriptInfo
		makeLoaded    bool
		makeTargets   map[string]bool
		makePresent   bool
		makeErr       string
		justLoaded    bool
		justRecipes   map[string]bool
		justPresent   bool
		justErr       string
	)
	ensureScripts := func() {
		if !scriptsLoaded {
			scripts = loadScripts(v)
			scriptsLoaded = true
		}
	}
	ensureMake := func() {
		if !makeLoaded {
			makeTargets, makePresent, makeErr = loadMakeTargets(v)
			makeLoaded = true
		}
	}
	ensureJust := func() {
		if !justLoaded {
			justRecipes, justPresent, justErr = loadJustRecipes(v)
			justLoaded = true
		}
	}

	checkScript := func(line int, pm, script string) {
		if script == "" {
			return
		}
		ensureScripts()
		if scripts.err != "" || !scripts.present {
			detail := fmt.Sprintf("package manager command references script %q but package.json is not readable", script)
			if scripts.err != "" {
				detail = fmt.Sprintf("package manager command references script %q but %s", script, scripts.err)
			}
			add(cmdFinding{Code: "dead-command", File: "AGENTS.md", Line: line, Detail: detail})
			return
		}
		if !scripts.names[script] {
			add(cmdFinding{Code: "dead-command", File: "AGENTS.md", Line: line,
				Detail: fmt.Sprintf("%s references script %q, which is not in package.json scripts", pm, script)})
		}
	}

	checkCommand := func(line int, raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "#") {
			return
		}
		raw = strings.TrimPrefix(raw, "$ ")
		raw = strings.TrimPrefix(raw, "> ")
		if i := strings.Index(raw, " #"); i >= 0 {
			raw = raw[:i]
		}
		parts := splitCommandParts(raw)
		for _, part := range parts {
			fields := commandFields(part)
			if len(fields) == 0 {
				continue
			}
			// Strip leading env assignments and wrappers.
			for len(fields) > 0 {
				f := fields[0]
				if strings.Contains(f, "=") && !strings.HasPrefix(f, "=") && !strings.HasPrefix(f, "-") {
					fields = fields[1:]
					continue
				}
				if f == "sudo" || f == "env" || f == "time" || f == "exec" {
					fields = fields[1:]
					continue
				}
				break
			}
			if len(fields) == 0 {
				continue
			}
			cmd := filepath.Base(fields[0])
			args := fields[1:]
			switch cmd {
			case "npm", "pnpm", "yarn", "bun":
				if script, ok := scriptFromPM(cmd, args); ok {
					checkScript(line, cmd, script)
				}
				continue
			case "make", "gmake":
				ensureMake()
				if makeErr != "" {
					add(cmdFinding{Code: "dead-command", File: "AGENTS.md", Line: line, Detail: "make target cannot be checked: " + makeErr})
					continue
				}
				if !makePresent {
					add(cmdFinding{Code: "dead-command", File: "AGENTS.md", Line: line, Detail: "make command used but no Makefile is present"})
					continue
				}
				for _, t := range makeTargetsFromArgs(args) {
					if !makeTargets[t] {
						add(cmdFinding{Code: "dead-command", File: "AGENTS.md", Line: line,
							Detail: fmt.Sprintf("make target %q is not defined in the Makefile", t)})
					}
				}
				continue
			case "just":
				ensureJust()
				if justErr != "" {
					add(cmdFinding{Code: "dead-command", File: "AGENTS.md", Line: line, Detail: "just recipe cannot be checked: " + justErr})
					continue
				}
				if !justPresent {
					add(cmdFinding{Code: "dead-command", File: "AGENTS.md", Line: line, Detail: "just command used but no justfile is present"})
					continue
				}
				for _, t := range justRecipesFromArgs(args) {
					if !justRecipes[t] {
						add(cmdFinding{Code: "dead-command", File: "AGENTS.md", Line: line,
							Detail: fmt.Sprintf("just recipe %q is not defined in the justfile", t)})
					}
				}
				continue
			}
			// Direct script or repo-relative file paths in a command.
			for _, tok := range fields {
				if p, ok := commandPathToken(tok); ok && !v.exists(p) {
					add(cmdFinding{Code: "dead-command", File: "AGENTS.md", Line: line,
						Detail: fmt.Sprintf("command references %q, which is not a file in the repository", p)})
				}
			}
		}
	}

	lines := lineText(agentsData, 4000)
	inFence := false
	fenceMarker := ""
	fenceLang := ""
	for i, line := range lines {
		n := i + 1
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			marker := t[:3]
			if !inFence {
				inFence = true
				fenceMarker = marker
				fenceLang = strings.ToLower(strings.TrimSpace(t[3:]))
			} else if marker == fenceMarker {
				inFence = false
				fenceMarker = ""
				fenceLang = ""
			}
			continue
		}
		if inFence {
			if shellFence(fenceLang) {
				checkCommand(n, line)
			}
			continue
		}
		lineNoCode := line
		if strings.IndexByte(line, '`') >= 0 {
			for _, m := range inlineRe.FindAllStringSubmatch(line, -1) {
				if len(m) == 2 {
					checkCommand(n, m[1])
				}
			}
			lineNoCode = inlineRe.ReplaceAllString(line, " ")
		}
		if strings.IndexByte(lineNoCode, '@') >= 0 {
			for _, m := range importRe.FindAllStringSubmatch(lineNoCode, -1) {
				if len(m) != 2 {
					continue
				}
				ref := m[1]
				if !strings.ContainsAny(ref, "./") {
					continue
				}
				if _, ok := safeRel(ref); !ok {
					add(cmdFinding{Code: "dead-import", File: "AGENTS.md", Line: n,
						Detail: fmt.Sprintf("@import %q leaves the repository", cleanText(ref))})
					continue
				}
				if !v.exists(ref) {
					add(cmdFinding{Code: "dead-import", File: "AGENTS.md", Line: n,
						Detail: fmt.Sprintf("@import %q does not exist or is not readable", cleanText(ref))})
				}
			}
		}
	}
	return out
}

func splitCommandParts(s string) []string {
	if !strings.ContainsAny(s, ";|&\x00") {
		return []string{s}
	}
	var parts []string
	start := 0
	for i := 0; i < len(s); {
		switch s[i] {
		case ';', '\x00':
			parts = append(parts, s[start:i])
			i++
			start = i
		case '|':
			parts = append(parts, s[start:i])
			if i+1 < len(s) && s[i+1] == '|' {
				i += 2
			} else {
				i++
			}
			start = i
		case '&':
			if i+1 < len(s) && s[i+1] == '&' {
				parts = append(parts, s[start:i])
				i += 2
				start = i
			} else {
				i++
			}
		default:
			i++
		}
	}
	if len(parts) == 0 {
		return []string{s}
	}
	parts = append(parts, s[start:])
	return parts
}

func commandFields(s string) []string {
	var fields []string
	for _, f := range strings.Fields(s) {
		f = strings.Trim(f, `"'`)
		if f != "" {
			fields = append(fields, f)
		}
	}
	return fields
}

var pmValueFlags = map[string]bool{
	"--prefix": true, "-C": true, "--dir": true, "--workspace": true, "-w": true,
	"--filter": true, "--cwd": true,
}

func scriptFromPM(pm string, args []string) (string, bool) {
	skipNext := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if skipNext {
			skipNext = false
			continue
		}
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "-") {
			if pmValueFlags[a] {
				skipNext = true
			}
			continue
		}
		// Optional leading builtin words.
		switch a {
		case "run", "run-script":
			for j := i + 1; j < len(args); j++ {
				if strings.HasPrefix(args[j], "-") {
					if pmValueFlags[args[j]] {
						j++
					}
					continue
				}
				// Ignore flags that might precede the script name.
				return args[j], true
			}
			return "", false
		case "workspace":
			// yarn workspace NAME SCRIPT [args]
			if i+2 < len(args) {
				return args[i+2], true
			}
			return "", false
		}
		if pm == "npm" {
			switch a {
			case "test", "t", "tst":
				return "test", true
			case "start", "stop", "restart":
				return a, true
			case "install", "i", "ci", "init", "create", "ls", "list", "audit", "publish",
				"pack", "version", "exec", "x", "view", "outdated", "update", "help", "config", "cache":
				return "", false
			}
			return "", false
		}
		if pm == "pnpm" {
			switch a {
			case "test", "start", "build", "lint":
				return a, true
			case "install", "i", "add", "remove", "update", "up", "ls", "list", "audit", "publish",
				"pack", "exec", "dlx", "create", "init", "store", "why", "outdated", "prune", "deploy", "help", "config", "cache":
				return "", false
			}
			return a, true
		}
		if pm == "yarn" {
			switch a {
			case "test", "start", "build", "lint":
				return a, true
			case "install", "add", "remove", "upgrade", "init", "config", "cache", "dlx", "info", "why", "link", "unlink", "pack", "publish", "version", "help", "set":
				return "", false
			}
			return a, true
		}
		if pm == "bun" {
			switch a {
			case "test":
				// bun test is also a built-in test runner; only require a script if one exists.
				return "test", false
			case "install", "i", "add", "remove", "update", "pm", "x", "init", "create", "build", "run", "repl", "upgrade", "link", "unlink", "publish", "help", "fig", "completions":
				return "", false
			}
			return a, true
		}
	}
	return "", false
}

func makeTargetsFromArgs(args []string) []string {
	var out []string
	skipNext := false
	for _, a := range args {
		if skipNext {
			skipNext = false
			continue
		}
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "-") {
			if a == "-C" || a == "-f" || a == "-I" || a == "-j" || a == "-o" || a == "-W" {
				skipNext = true
			}
			continue
		}
		if strings.Contains(a, "=") {
			continue
		}
		out = append(out, a)
	}
	return out
}

func justRecipesFromArgs(args []string) []string {
	var out []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") || strings.Contains(a, "=") {
			continue
		}
		out = append(out, a)
	}
	return out
}

func commandPathToken(tok string) (string, bool) {
	tok = strings.Trim(tok, `"'`)
	tok = strings.TrimPrefix(tok, "./")
	if tok == "" || strings.Contains(tok, "://") || strings.HasPrefix(tok, "-") ||
		strings.ContainsAny(tok, "$*?{}<>[]") || strings.HasPrefix(tok, "@") {
		return "", false
	}
	if _, ok := safeRel(tok); !ok {
		return "", false
	}
	ext := strings.ToLower(filepath.Ext(tok))
	scriptExt := ext == ".sh" || ext == ".bash" || ext == ".zsh" || ext == ".py" ||
		ext == ".rb" || ext == ".pl" || ext == ".js" || ext == ".mjs" || ext == ".cjs" ||
		ext == ".ts" || ext == ".go"
	if scriptExt {
		return tok, true
	}
	if strings.HasPrefix(tok, "scripts/") || strings.HasPrefix(tok, "bin/") ||
		strings.HasPrefix(tok, "tools/") || strings.HasPrefix(tok, "hack/") {
		return tok, true
	}
	return "", false
}

func shellFence(lang string) bool {
	if lang == "" {
		return true
	}
	if i := strings.IndexAny(lang, " \t"); i >= 0 {
		lang = lang[:i]
	}
	switch lang {
	case "sh", "bash", "zsh", "shell", "console", "terminal", "fish", "pwsh", "powershell", "cmd", "bat":
		return true
	}
	return false
}
