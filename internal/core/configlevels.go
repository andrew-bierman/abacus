package core

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Two levels of settings. The global file (DefaultConfigPath) is the user's; a project file
// (<project>/.abacus/config.json, the project being the folder that holds the tracker) may override a few
// keys for that project only. Per key the first level that sets it wins: flag, environment, project, global,
// default (flags and environment are applied by the callers that own them). A project file lives in a
// repository the user may have just cloned, so it is untrusted input: only ProjectConfigKeys are read from
// it, every value goes through the same validation as `config set`, and the rest is ignored with a note.

// ProjectConfigDir is the folder inside a project that holds its abacus settings.
const ProjectConfigDir = ".abacus"

// ProjectConfigKeys are the keys a project file may set. The others (board_url, search_history, agent_command
// and the scan roots) stay global: a cloned repository must not point the user's board credentials elsewhere,
// run a command for the user or widen what is read.
var ProjectConfigKeys = schemaKeys(true)

// Config levels, as named in `config show` and in a value's source.
const (
	LevelGlobal  = "global"
	LevelProject = "project"
	LevelDefault = "default"
)

const maxProjectConfig = 64 << 10

// ProjectConfigPath is the project settings file for the project at or above cwd ("" when cwd is in no
// project, or the "project" is the home directory, where a stray .beads must not stand in for one).
func ProjectConfigPath(cwd string) string {
	root := TrackerRoot(cwd)
	if home, err := os.UserHomeDir(); root == "" || (err == nil && filepath.Clean(home) == root) {
		return ""
	}
	return filepath.Join(root, ProjectConfigDir, "config.json")
}

// EffectiveConfig is the settings in force for the project at or above cwd: the global file with the
// project file's allowed keys on top. Sources maps each key that is set to the level it came from, Notes says
// what was ignored in the project file (never fatal), and ProjectPath is the file that was read ("" none).
type EffectiveConfig struct {
	Config
	Sources     map[string]string
	Notes       []string
	ProjectPath string
}

// LoadEffective reads the global store and, when cwd is in a project that has one, its project file. A
// damaged global file is an error (as Load); a damaged or unsafe project file is a note and is ignored.
func LoadEffective(global ConfigStore, cwd string) (EffectiveConfig, error) {
	g, err := global.Load()
	if err != nil {
		return EffectiveConfig{}, err
	}
	out := EffectiveConfig{Config: g, Sources: map[string]string{}}
	for _, k := range ConfigKeys {
		if v, _ := g.Get(k); v != "" && !((k == "search_history" || k == "update_check") && v == "on") {
			out.Sources[k] = LevelGlobal
		}
	}
	p := ProjectConfigPath(cwd)
	if p == "" {
		return out, nil
	}
	raw, note := readProjectConfig(p)
	if note != "" {
		out.Notes = append(out.Notes, note)
	}
	if raw == nil {
		return out, nil
	}
	out.ProjectPath = p
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if !slices.Contains(ProjectConfigKeys, k) {
			for _, n := range ConfigIssues(map[string]any{k: raw[k]}, LevelProject) {
				out.Notes = append(out.Notes, "project settings: "+n)
			}
			continue
		}
		info, _ := ConfigKeyFor(k)
		val, err := configValueText(info, raw[k])
		if err != nil {
			out.Notes = append(out.Notes, fmt.Sprintf("project settings: %s ignored: %s", k, Sanitize(err.Error())))
			continue
		}
		if val == "" && !info.Array { // an empty list is a choice (show everything here); empty text is "not set"
			continue
		}
		var c Config
		if err := c.Set(k, val); err != nil {
			out.Notes = append(out.Notes, fmt.Sprintf("project settings: %s ignored: %s", k, Sanitize(err.Error())))
			continue
		}
		_ = out.Config.Set(k, val)
		out.Sources[k] = LevelProject
	}
	return out, nil
}

// readProjectConfig reads the project file as a flat JSON object. A missing file is (nil, ""). Anything
// that is not a small regular file owned by the user, or not an object, is (nil, note).
func readProjectConfig(path string) (map[string]any, string) {
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, ""
	}
	switch {
	case err != nil:
		return nil, "project settings not read: " + Sanitize(err.Error())
	case !UnixSafeguardsAvailable:
		return nil, "project settings not read: " + directoryTrustUnavailable
	case !fi.Mode().IsRegular():
		return nil, "project settings not read: not a regular file"
	case fi.Size() > maxProjectConfig:
		return nil, "project settings not read: file too large"
	}
	if why := UntrustedDir(fi, os.Getuid()); why != "" {
		return nil, "project settings not read: the file " + why
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, "project settings not read: " + Sanitize(err.Error())
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxProjectConfig+1))
	if err != nil {
		return nil, "project settings not read: " + Sanitize(err.Error())
	}
	b, _ = stripLineComments(b)
	var m map[string]any
	if json.Unmarshal(b, &m) != nil || m == nil {
		return nil, "project settings not read: not a JSON object"
	}
	return FlattenUI(m), ""
}

// ProjectSetAllowed refuses a key a project file may not hold.
func ProjectSetAllowed(key string) error {
	if slices.Contains(ProjectConfigKeys, key) {
		return nil
	}
	if slices.Contains(ConfigKeys, key) {
		return fmt.Errorf("%s is a global setting: use --global (project settings: %s)", key, strings.Join(ProjectConfigKeys, ", "))
	}
	return nil // an unknown key is reported by Set
}
