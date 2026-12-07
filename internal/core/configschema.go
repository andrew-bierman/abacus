package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

// ConfigKeyInfo describes one setting: the single place its name, shape, default, meaning and allowed
// levels are written down. ConfigKeys, ProjectConfigKeys, `config schema|list|example` and docs/config.md
// all come from here, so they cannot disagree.
type ConfigKeyInfo struct {
	Key string
	// Array is true for a setting stored as a JSON list of strings (roots, agent_command); others are text.
	Array bool
	// Format is the short human name of the accepted value ("name", "absolute path", "on or off", ...).
	Format      string
	Enum        []string // the only accepted values, when closed
	Default     string   // the effective value when unset, as text ("" is none)
	Description string
	Project     bool   // a project file may set it; false is global-only
	Env         string // environment variable that overrides it, if any
	Example     string // an example value as JSON, for `config example`
}

// configSchema is every setting, in display order.
var configSchema = []ConfigKeyInfo{
	{Key: "actor", Format: "name", Project: true, Example: `"ada"`,
		Description: "Your name: the actor your leases and board posts are held under. 1-64 characters: letters, digits, . _ @ -."},
	{Key: "tracker_dir", Format: "absolute path", Project: true, Env: "ABACUS_BD_DIR", Example: `"/path/to/project"`,
		Description: "The folder whose tracker Tasks reads when the working folder is not in one."},
	{Key: "lambe_config", Format: "absolute path", Project: true, Env: "ABACUS_LAMBE_CONFIG", Example: `"/path/to/queues.yaml"`,
		Description: "The Queues config file to read."},
	{Key: "board_url", Format: "URL", Project: true, Env: "ABACUS_BOARD_URL", Example: `"http://localhost:8080"`,
		Description: "The team board to read and post to. A URL with credentials in it is refused."},
	{Key: "search_history", Format: "on or off", Enum: []string{"on", "off"}, Default: "on", Example: `"off"`,
		Description: "off keeps no search history (queries are stored in plain text on this machine)."},
	{Key: "home", Format: "absolute path", Env: "ABACUS_HOME", Example: `"/path/to/abacus-home"`,
		Description: "The one folder abacus keeps its own files in (state, audit log, tools). The settings file stays where it is. Existing files are not moved: `abacus where` lists any left behind. Default `~/.abacus`, or the folders an earlier version made. Global only."},
	{Key: "agent_command", Array: true, Format: "list of words", Example: `["claude", "Work on {task_id}: {title}"]`,
		Description: "What \"work on this\" runs in a new terminal: the program and its arguments, with {task_id} and {title} filled in. Global only, so a cloned repository cannot run a command for you."},
	{Key: "roots", Array: true, Format: "list of absolute paths", Env: "ABACUS_ROOTS", Example: `["/path/to/code"]`,
		Description: fmt.Sprintf("The folders the all-workspaces view scans for trackers (at most %d). Global only, so a cloned repository cannot widen what is read.", MaxRoots)},
}

// ConfigSchema returns the settings registry (a copy).
func ConfigSchema() []ConfigKeyInfo { return slices.Clone(configSchema) }

// ConfigKeyFor is the registry entry of key.
func ConfigKeyFor(key string) (ConfigKeyInfo, bool) {
	for _, k := range configSchema {
		if k.Key == key {
			return k, true
		}
	}
	return ConfigKeyInfo{}, false
}

// Levels is the files that may set the key: global and project, or global only.
func (k ConfigKeyInfo) Levels() []string {
	if k.Project {
		return []string{LevelGlobal, LevelProject}
	}
	return []string{LevelGlobal}
}

// DefaultValue is the typed default: text, or a list for a list setting.
func (k ConfigKeyInfo) DefaultValue() any {
	if k.Array {
		return []string{}
	}
	return k.Default
}

func schemaKeys(project bool) []string {
	var out []string
	for _, k := range configSchema {
		if !project || k.Project {
			out = append(out, k.Key)
		}
	}
	return out
}

// ConfigValue is the typed value of key in c: text, or a list for a list setting. Unknown keys are nil.
func ConfigValue(c Config, key string) any {
	switch key {
	case "roots":
		return append([]string{}, c.Roots...)
	case "agent_command":
		return append([]string{}, c.AgentCommand...)
	}
	v, err := c.Get(key)
	if err != nil {
		return nil
	}
	return v
}

// Unset clears one key to its default; an unknown key is an error and the config is unchanged.
func (c *Config) Unset(key string) error {
	switch key {
	case "actor":
		c.Actor = ""
	case "tracker_dir":
		c.TrackerDir = ""
	case "lambe_config":
		c.LambeConfig = ""
	case "board_url":
		c.BoardURL = ""
	case "search_history":
		c.SearchHistory = ""
	case "agent_command":
		c.AgentCommand = nil
	case "home":
		c.Home = ""
	case "roots":
		c.Roots = nil
	default:
		return fmt.Errorf("unknown setting %q (known: %s)", key, strings.Join(ConfigKeys, ", "))
	}
	return nil
}

// ConfigSchemaDoc is the JSON Schema (draft 2020-12) of a settings file. "x-levels" lists the files that may
// set a key ("project" files hold only the project-ok keys) and "x-env" the environment variable that wins
// over it.
func ConfigSchemaDoc() map[string]any {
	props := map[string]any{}
	for _, k := range configSchema {
		p := map[string]any{"description": k.Description, "x-levels": k.Levels()}
		if k.Array {
			p["type"] = "array"
			p["items"] = map[string]any{"type": "string"}
			p["default"] = []string{}
		} else {
			p["type"] = "string"
			if len(k.Enum) > 0 {
				p["enum"] = k.Enum
			}
			if k.Default != "" {
				p["default"] = k.Default
			}
		}
		if k.Env != "" {
			p["x-env"] = k.Env
		}
		props[k.Key] = p
	}
	return map[string]any{
		"$schema":              "https://json-schema.org/draft/2020-12/schema",
		"title":                "abacus settings file",
		"description":          "The global file (abacus config path) and a project file (.abacus/config.json beside the tracker). Per key the first of flag, environment, project file, global file, default wins. Lines starting with // are comments.",
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
}

// ConfigExample is a commented example settings file with every setting, valid as a file as it is: the
// comment lines are accepted, and the values are examples to change or delete.
func ConfigExample() string {
	var b strings.Builder
	b.WriteString("// abacus settings. Lines starting with // are comments. Delete the keys you do not need.\n")
	b.WriteString("// Global file: `abacus config path`. Project file: .abacus/config.json beside the tracker (only the\n")
	b.WriteString("// keys marked \"project\" below are read there; the others are ignored with a note).\n{\n")
	for i, k := range configSchema {
		lvl := "global only"
		if k.Project {
			lvl = "global or project"
		}
		fmt.Fprintf(&b, "  // %s (%s)\n", k.Description, lvl)
		if k.Env != "" {
			fmt.Fprintf(&b, "  // %s in the environment overrides it.\n", k.Env)
		}
		comma := ","
		if i == len(configSchema)-1 {
			comma = ""
		}
		fmt.Fprintf(&b, "  %q: %s%s\n", k.Key, k.Example, comma)
		if comma != "" {
			b.WriteString("\n")
		}
	}
	b.WriteString("}\n")
	return b.String()
}

// stripLineComments removes the lines whose first non-blank characters are //, and says whether any were.
// JSON strings cannot span lines, so a line-wise strip never touches a value.
func stripLineComments(b []byte) ([]byte, bool) {
	if !bytes.Contains(b, []byte("//")) {
		return b, false
	}
	var out [][]byte
	found := false
	for _, ln := range bytes.Split(b, []byte("\n")) {
		if bytes.HasPrefix(bytes.TrimSpace(ln), []byte("//")) {
			found = true
			out = append(out, nil) // keep line numbers in JSON error messages
			continue
		}
		out = append(out, ln)
	}
	if !found {
		return b, false
	}
	return bytes.Join(out, []byte("\n")), true
}

// ReadConfigRaw reads a settings file as a flat object, keeping what is in it as it is (no key is dropped).
// A missing file is (nil, nil).
func ReadConfigRaw(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b, _ = stripLineComments(b)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		if err == nil {
			err = fmt.Errorf("not a JSON object")
		}
		return nil, &errCorrupt{path, err}
	}
	return m, nil
}

// configValueText turns a value read from a file into the text `config set` takes, or says what is wrong
// with its type.
func configValueText(k ConfigKeyInfo, v any) (string, error) {
	if k.Array {
		list, ok := v.([]any)
		if !ok {
			return "", fmt.Errorf("%s must be a list of text", k.Key)
		}
		words := make([]string, len(list))
		for i, w := range list {
			if words[i], ok = w.(string); !ok {
				return "", fmt.Errorf("%s must be a list of text", k.Key)
			}
		}
		if k.Key == "roots" {
			return strings.Join(words, string(os.PathListSeparator)), nil
		}
		if len(words) == 0 {
			return "", nil
		}
		return ConfigListValue(k.Key, words)
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%s must be text", k.Key)
	}
	return s, nil
}

// ConfigIssues says what is wrong with the settings in a file read at level, one line each, in key order:
// an unknown key, a value of the wrong type, a value `config set` would refuse, and (project level) a
// global-only key. None is fatal: the offending key is ignored.
func ConfigIssues(raw map[string]any, level string) []string {
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var out []string
	for _, name := range keys {
		k, ok := ConfigKeyFor(name)
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("%q is not a setting and was ignored (known: %s)", Sanitize(name), strings.Join(ConfigKeys, ", ")))
			continue
		case level == LevelProject && !k.Project:
			out = append(out, fmt.Sprintf("%q is a global setting and was ignored", name))
			continue
		}
		text, err := configValueText(k, raw[name])
		if err == nil && text != "" {
			var c Config
			err = c.Set(name, text)
		}
		if err != nil {
			out = append(out, fmt.Sprintf("%s ignored: %s", name, Sanitize(err.Error())))
		}
	}
	return out
}

// ConfigDocTable is the Markdown table of settings that docs/config.md carries between its markers.
func ConfigDocTable() string {
	var b strings.Builder
	b.WriteString("| Key | Value | Default | Levels | Environment | What it does |\n|---|---|---|---|---|---|\n")
	for _, k := range configSchema {
		format, def, env := k.Format, "none", "-"
		if k.Default != "" {
			def = "`" + k.Default + "`"
		}
		if k.Key == "home" {
			def = "`~/.abacus`"
		}
		if k.Env != "" {
			env = "`" + k.Env + "`"
		}
		lvl := "global"
		if k.Project {
			lvl = "global, project"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s | %s | %s |\n", k.Key, format, def, lvl, env, k.Description)
	}
	return b.String()
}
