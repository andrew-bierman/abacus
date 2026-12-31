package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/andrew-bierman/abacus/internal/brand"
)

// Config is abacus's own small settings file. It holds only choices the user (or a confirmed
// setup step) made: which actor to lease as, which tracker directory Tasks reads, and which
// Lambe config Queues reads.
type Config struct {
	Actor       string `json:"actor,omitempty"`
	TrackerDir  string `json:"tracker_dir,omitempty"`
	LambeConfig string `json:"lambe_config,omitempty"`
	BoardURL    string `json:"board_url,omitempty"`
	// The *Path settings use your own copy of a tool instead of the add-on one (global level only).
	BdPath         string `json:"bd_path,omitempty"`
	BeadsLeasePath string `json:"beads_lease_path,omitempty"`
	LambePath      string `json:"lambe_path,omitempty"`
	BoardPath      string `json:"board_path,omitempty"`
	AbtopPath      string `json:"abtop_path,omitempty"`
	RexPath        string `json:"rex_path,omitempty"`
	// SearchHistory is "off" to keep no search history (queries are stored in plain text).
	SearchHistory string `json:"search_history,omitempty"`
	// UpdateCheck is "off" to turn off the one-line "update available" hint in the terminal cockpit.
	UpdateCheck string `json:"update_check,omitempty"`
	// AgentCommand is the argv "work on this" runs in a new terminal: the program and its
	// arguments, with {task_id} and {title} filled in as separate arguments (see agentcmd.go).
	AgentCommand []string `json:"agent_command,omitempty"`
	// FactoryAdapter is the argv of one factory/supervisor adapter (factory.v1), e.g. ["lambe"].
	FactoryAdapter []string `json:"factory_adapter,omitempty"`
	// Roots are the folders the global view scans for trackers (global level only, see configlevels.go).
	Roots []string `json:"roots,omitempty"`
	// Exclude and Include are the user's say over which trackers the all-workspaces view lists (global level
	// only; see scanrules.go).
	Exclude []string `json:"exclude,omitempty"`
	Include []string `json:"include,omitempty"`
	// Home is reserved for the app home (global level only); nothing reads it yet.
	Home string `json:"home,omitempty"`
	// UI is what to leave out of the front ends (global or project level, see configui.go).
	UI UIConfig `json:"ui,omitzero"`
}

var actorRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{0,63}$`)

// ConfigKeys are the settable keys, in display order.
var ConfigKeys = schemaKeys(false)

// Set validates and sets one key; on error the config is unchanged.
func (c *Config) Set(key, val string) error {
	if ok, err := c.setUI(key, val); ok {
		return err
	}
	switch key {
	case "actor":
		if !actorRE.MatchString(val) {
			return errors.New("actor must be 1-64 characters: letters, digits, . _ @ - (no spaces)")
		}
		c.Actor = val
	case "home":
		if val != "" && (!filepath.IsAbs(val) || Sanitize(val) != val) {
			return errors.New("home must be an absolute path")
		}
		if val != "" {
			val = filepath.Clean(val)
		}
		c.Home = val
	case "tracker_dir", "lambe_config":
		if val == "" { // clearing is how a saved path is dropped on purpose
			if key == "tracker_dir" {
				c.TrackerDir = ""
			} else {
				c.LambeConfig = ""
			}
			return nil
		}
		if !filepath.IsAbs(val) || Sanitize(val) != val {
			return fmt.Errorf("%s must be an absolute path", key)
		}
		if key == "tracker_dir" {
			c.TrackerDir = filepath.Clean(val)
		} else {
			c.LambeConfig = filepath.Clean(val)
		}
	case "bd_path", "beads_lease_path", "lambe_path", "board_path", "abtop_path", "rex_path":
		if val != "" {
			if !filepath.IsAbs(val) || Sanitize(val) != val {
				return fmt.Errorf("%s must be an absolute path to the program", key)
			}
			val = filepath.Clean(val)
		}
		*c.toolPathPtr(key) = val
	case "board_url":
		if val != "" {
			if err := ValidateBoardURL(val); err != nil {
				return err
			}
		}
		c.BoardURL = val
	case "search_history":
		switch val {
		case "on", "":
			c.SearchHistory = ""
		case "off":
			c.SearchHistory = "off"
		default:
			return errors.New("search_history must be on or off")
		}
	case "update_check":
		switch val {
		case "on", "":
			c.UpdateCheck = ""
		case "off":
			c.UpdateCheck = "off"
		default:
			return errors.New("update_check must be on or off")
		}
	case "roots":
		var roots []string
		if val != "" {
			for _, r := range filepath.SplitList(val) {
				r, err := cleanRoot(r)
				if err != nil {
					return err
				}
				roots = append(roots, r)
			}
			if len(roots) > MaxRoots {
				return fmt.Errorf("at most %d roots", MaxRoots)
			}
		}
		c.Roots = roots
	case "exclude", "include":
		var rules []string
		if val != "" {
			rules = filepath.SplitList(val)
			if len(rules) > MaxScanRules {
				return fmt.Errorf("at most %d patterns", MaxScanRules)
			}
			for _, r := range rules {
				if err := ValidScanRule(r); err != nil {
					return err
				}
			}
		}
		*c.scanRulePtr(key) = rules
	case "agent_command":
		argv, err := ParseAgentCommand(val)
		if err != nil {
			return err
		}
		c.AgentCommand = argv
	case "factory_adapter":
		argv, err := ParseFactoryAdapter(val)
		if err != nil {
			return err
		}
		c.FactoryAdapter = argv
	default:
		return fmt.Errorf("unknown setting %q (known: %s)", key, strings.Join(ConfigKeys, ", "))
	}
	return nil
}

// ConfigListKeys are the keys whose value is an argv: they may be given as a list of words as well as text.
var ConfigListKeys = []string{"agent_command", "factory_adapter"}

// ConfigListValue is the text form of a list value for an argv key, checked by the parser of that key (so a list
// and the same JSON text are one value).
func ConfigListValue(key string, words []string) (string, error) {
	if !slices.Contains(ConfigListKeys, key) {
		return "", fmt.Errorf("%s takes a text value, not a list", key)
	}
	if len(words) == 0 {
		return "", errors.New(`agent_command is an empty list: only "" clears it`)
	}
	val := agentCommandJSON(words)
	if key == "factory_adapter" {
		if _, err := ParseFactoryAdapter(val); err != nil {
			return "", err
		}
	} else if _, err := ParseAgentCommand(val); err != nil {
		return "", err
	}
	return val, nil
}

// agentCommandJSON is the one text form of an agent command: compact JSON, no HTML escaping, "" for none.
func agentCommandJSON(words []string) string {
	if len(words) == 0 {
		return ""
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(words)
	return strings.TrimSuffix(b.String(), "\n")
}

// Get returns one key's value.
func (c Config) Get(key string) (string, error) {
	if v, ok := c.getUI(key); ok {
		return v, nil
	}
	switch key {
	case "actor":
		return c.Actor, nil
	case "tracker_dir":
		return c.TrackerDir, nil
	case "lambe_config":
		return c.LambeConfig, nil
	case "board_url":
		return c.BoardURL, nil
	case "bd_path", "beads_lease_path", "lambe_path", "board_path", "abtop_path", "rex_path":
		return *c.toolPathPtr(key), nil
	case "search_history":
		if c.SearchHistory == "off" {
			return "off", nil
		}
		return "on", nil
	case "home":
		return c.Home, nil
	case "update_check":
		if c.UpdateCheck == "off" {
			return "off", nil
		}
		return "on", nil
	case "roots":
		return strings.Join(c.Roots, string(os.PathListSeparator)), nil
	case "exclude", "include":
		return strings.Join(*c.scanRulePtr(key), string(os.PathListSeparator)), nil
	case "agent_command":
		if len(c.AgentCommand) == 0 {
			return "", nil
		}
		return agentCommandJSON(c.AgentCommand), nil
	case "factory_adapter":
		if len(c.FactoryAdapter) == 0 {
			return "", nil
		}
		return agentCommandJSON(c.FactoryAdapter), nil
	}
	return "", fmt.Errorf("unknown setting %q (known: %s)", key, strings.Join(ConfigKeys, ", "))
}

// ConfigStore reads and writes the config file at Path.
type ConfigStore struct{ Path string }

// errCorrupt is a config file that exists but is not valid JSON.
type errCorrupt struct {
	path string
	err  error
}

func (e *errCorrupt) Error() string {
	var te *json.UnmarshalTypeError
	if errors.As(e.err, &te) && te.Field != "" {
		want := "text"
		switch {
		case te.Type != nil && (te.Type.Kind() == reflect.Slice || te.Type.Kind() == reflect.Map):
			want = "a list of text"
		case te.Type != nil && te.Type.Kind() == reflect.Bool:
			want = "true or false"
		case te.Type != nil && te.Type.Kind() == reflect.Struct:
			want = "an object"
		}
		return fmt.Sprintf("config %s: %q must be %s (see: abacus config schema)", e.path, te.Field, want)
	}
	return fmt.Sprintf("config %s is not valid JSON: %v", e.path, e.err)
}
func (e *errCorrupt) Unwrap() error { return e.err }

// Load reads the config; a missing file is an empty config and an unreadable one an error.
func (s ConfigStore) Load() (Config, error) {
	c, _, err := s.load()
	return c, err
}

// load is Load that also says whether the file held // comment lines (a rewrite drops them).
func (s ConfigStore) load() (c Config, hadComments bool, err error) {
	c, _, hadComments, err = s.read()
	return c, hadComments, err
}

// read is load that also returns the file's JSON (comment lines stripped), for the keys a rewrite
// carries over.
func (s ConfigStore) read() (c Config, raw []byte, hadComments bool, err error) {
	if s.Path == "" {
		return c, nil, false, nil
	}
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil, false, nil
	}
	if err != nil {
		return c, nil, false, fmt.Errorf("config: %w", err)
	}
	b, hadComments = stripLineComments(b)
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, nil, false, &errCorrupt{s.Path, err}
	}
	return c, b, hadComments, nil
}

// jsonFieldName is the JSON key of a struct field ("" for one that has none).
func jsonFieldName(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	if name == "-" || !f.IsExported() {
		return ""
	}
	return name
}

// carryUnknown is typed (the compact JSON object of a value of struct type t, or nil for one that
// was left out) with the keys of old that t has no field for added after it, sorted; the same is
// done inside each object-valued field. Those are keys another build of abacus wrote: a rewrite
// by this build must not lose them. A key t does know is never taken from old, so a setting this
// change removed stays removed. carried is false, and typed is returned as it was, when old holds
// nothing to add.
func carryUnknown(typed, old json.RawMessage, t reflect.Type) (out json.RawMessage, carried bool) {
	var have, was map[string]json.RawMessage
	if json.Unmarshal(old, &was) != nil || was == nil {
		return typed, false
	}
	if len(typed) > 0 && json.Unmarshal(typed, &have) != nil {
		return typed, false
	}
	var b bytes.Buffer
	put := func(k string, v []byte) {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		b.Write(kb)
		b.WriteByte(':')
		b.Write(v)
	}
	var known []string
	for i := range t.NumField() {
		f := t.Field(i)
		name := jsonFieldName(f)
		if name == "" {
			continue
		}
		known = append(known, name)
		v, ok := have[name]
		if f.Type.Kind() == reflect.Struct {
			for k, o := range was { // the decoder matches keys without regard to case
				if strings.EqualFold(k, name) {
					if sub, c := carryUnknown(v, o, f.Type); c {
						v, ok, carried = sub, true, true
					}
				}
			}
		}
		if ok {
			put(name, v)
		}
	}
	var extra []string
	for k := range was {
		if !slices.ContainsFunc(known, func(n string) bool { return strings.EqualFold(n, k) }) {
			extra = append(extra, k)
		}
	}
	if len(extra) == 0 && !carried {
		return typed, false
	}
	slices.Sort(extra)
	for _, k := range extra {
		var v bytes.Buffer
		if json.Compact(&v, was[k]) != nil {
			continue
		}
		put(k, v.Bytes())
	}
	return json.RawMessage("{" + b.String() + "}"), true
}

// configJSON is the file content for c: its indented JSON, plus the keys of the file being
// replaced (old) that this build does not know. If adding them would change what this build reads
// back, they are left out.
func configJSON(c Config, old []byte) []byte {
	plain, _ := json.MarshalIndent(c, "", "  ")
	compact, err := json.Marshal(c)
	if err != nil || len(old) == 0 {
		return plain
	}
	merged, carried := carryUnknown(compact, old, reflect.TypeOf(c))
	if !carried {
		return plain
	}
	var back Config
	if json.Unmarshal(merged, &back) != nil {
		return plain
	}
	if again, err := json.Marshal(back); err != nil || !bytes.Equal(again, compact) {
		return plain
	}
	var out bytes.Buffer
	if json.Indent(&out, merged, "", "  ") != nil {
		return plain
	}
	return out.Bytes()
}

// Update is UpdateNote without the note.
func (s ConfigStore) Update(fn func(*Config) error) error {
	_, err := s.UpdateNote(fn)
	return err
}

// UpdateNote loads the config under a lock, applies fn and writes it back atomically (temp file in
// the same directory, fsynced, then renamed, then the directory is fsynced). If fn fails nothing
// is written. A file that is not valid JSON is kept as config.json.corrupt (mode 0600) and the
// change starts from an empty config; the note says so, for the step result. Keys in the file that
// this build does not know (written by a newer abacus) are kept as they were. When the file is a
// symlink (into a dotfiles repository, say) the file it points at is locked and replaced, so the
// link stays; a project file is untrusted, so its link is never followed and is replaced instead.
func (s ConfigStore) UpdateNote(fn func(*Config) error) (note string, err error) {
	if !filepath.IsAbs(s.Path) {
		return "", errors.New("config: no usable path (no home directory?)")
	}
	if !UnixSafeguardsAvailable {
		return "", fmt.Errorf("config: %w", errConfigLockUnsupported)
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return "", fmt.Errorf("config: %w", err)
	}
	if filepath.Base(filepath.Dir(s.Path)) != ProjectConfigDir {
		target, err := writeTarget(s.Path)
		if err != nil {
			return "", fmt.Errorf("config: %w", err)
		}
		if target != s.Path {
			if underTrackerDir(target) {
				return "", errors.New("config: abacus does not write into a tracker directory")
			}
			s.Path = target
		}
	}
	dir := filepath.Dir(s.Path)
	unlock, err := lockConfig(s.Path)
	if errors.Is(err, errLockBusy) {
		return "", errors.New("config: another process is holding the settings file; nothing was written, try again")
	}
	if err != nil {
		return "", fmt.Errorf("config: %w", err)
	}
	defer unlock()
	c, raw, hadComments, err := s.read()
	var corrupt *errCorrupt
	isCorrupt := errors.As(err, &corrupt)
	switch {
	case isCorrupt:
		c = Config{}
	case err != nil:
		return "", err
	}
	if err := fn(&c); err != nil {
		return "", err
	}
	if hadComments {
		note = "the // comment lines in the file were dropped by this change"
	}
	if isCorrupt {
		kept := corruptBackup(s.Path)
		if err := os.Rename(s.Path, kept); err != nil {
			return "", fmt.Errorf("config: could not set the unreadable file aside: %w", err)
		}
		_ = os.Chmod(kept, 0o600)
		note = "the old config file was not valid JSON; kept as " + kept + " and started from empty"
	}
	tmp, err := os.CreateTemp(dir, "config.json.tmp*")
	if err != nil {
		return note, fmt.Errorf("config: %w", err)
	}
	defer os.Remove(tmp.Name())
	if isCorrupt {
		raw = nil
	}
	if _, err := tmp.Write(append(configJSON(c, raw), '\n')); err != nil {
		tmp.Close()
		return note, fmt.Errorf("config: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return note, fmt.Errorf("config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return note, fmt.Errorf("config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return note, fmt.Errorf("config: %w", err)
	}
	if err := os.Rename(tmp.Name(), s.Path); err != nil {
		return note, fmt.Errorf("config: %w", err)
	}
	if d, err := os.Open(dir); err == nil { // make the rename itself durable
		_ = d.Sync()
		d.Close()
	}
	return note, nil
}

// ConfigCheck reports settings health and build capabilities in Doctor.
type ConfigCheck struct{ store ConfigStore }

// NewConfigCheck returns the module for Abacus settings and build capabilities.
func NewConfigCheck(s ConfigStore) *ConfigCheck { return &ConfigCheck{store: s} }

// ID implements Module.
func (*ConfigCheck) ID() string { return "config" }

// Name implements Module.
func (*ConfigCheck) Name() string { return brand.Name + " config" }

// Detect implements Module; the settings file needs nothing installed, so it is always ready.
func (*ConfigCheck) Detect(context.Context) Detection { return Detection{State: Ready} }

// Status implements Module; the settings file has no live status.
func (*ConfigCheck) Status(context.Context) Status { return Status{} }

// Quiet marks a module the overview and `version` leave out of the tool list.
func (*ConfigCheck) Quiet() bool { return true }

// Doctor reports whether the settings file can be read and which safeguards are unavailable.
func (m *ConfigCheck) Doctor(context.Context) []Check {
	checks := m.settingsChecks()
	if LoginPathApplied() {
		checks = append(checks, Check{Name: "PATH", Status: StatusOK, Detail: "using your login shell's PATH"})
	}
	if !UnixSafeguardsAvailable {
		const fix = "use an Abacus build with Unix safeguards, such as Linux or macOS"
		checks = append(checks,
			Check{
				Name: "locked state writes", Status: StatusWarn, Fix: fix,
				Detail: "guarded settings, history, filter, tracker, and tree state writes require unavailable file locks",
			},
			Check{
				Name: "workspace repair", Status: StatusWarn, Fix: fix,
				Detail: "workspace repair is refused because the workspace lock is unavailable",
			},
			Check{
				Name: "add-on cache coordination", Status: StatusWarn, Fix: fix,
				Detail: "add-on install and cache cleanup require unavailable cache locks",
			},
			Check{
				Name: "ownership and tracker trust", Status: StatusWarn, Fix: fix,
				Detail: "tracker selection and sidecar tool lookup require unavailable ownership and permission checks",
			},
			Check{
				Name: "live Beads fingerprints", Status: StatusWarn, Fix: fix,
				Detail: "live Beads fingerprints require unavailable nonblocking reads that do not follow symbolic links",
			},
			Check{
				Name: "guarded subprocesses", Status: StatusWarn, Fix: fix,
				Detail: "guarded subprocesses are refused because process-group control is unavailable",
			},
		)
	}
	if !lambeProcessProbesAvailable {
		checks = append(checks, Check{
			Name: "Lambe process probes", Status: StatusWarn,
			Detail: "Lambe discovery excludes processes whose liveness and identity cannot be verified on this build",
			Fix:    "use an Abacus build for Linux or macOS to discover Lambe processes",
		})
	}
	return checks
}

func (m *ConfigCheck) settingsChecks() []Check {
	if _, err := m.store.Load(); err != nil {
		fix := "fix or delete " + m.store.Path
		var c *errCorrupt
		if errors.As(err, &c) {
			fix += " (the next setup step keeps a copy as " + filepath.Base(m.store.Path) + ".corrupt and starts clean)"
		}
		return []Check{{Name: "settings", Status: StatusWarn, Detail: Sanitize(err.Error()), Fix: Sanitize(fix)}}
	}
	if raw, err := ReadConfigRaw(m.store.Path); err == nil {
		if issues := ConfigIssues(raw, LevelGlobal); len(issues) > 0 {
			return []Check{{Name: "settings", Status: StatusWarn, Detail: Sanitize(strings.Join(issues, "; ")), Fix: "fix or remove it in " + Sanitize(m.store.Path) + " (abacus config edit)"}}
		}
	}
	return []Check{{Name: "settings", Status: StatusOK, Detail: m.store.Path}}
}

// xdgDir is the abacus folder for one XDG kind (env names it): the app home's folder for it
// (see ResolveHome). fallback is kept for the callers' sake; the home decides the default.
func xdgDir(env, _ string) (string, error) { return appDir(env) }

// DefaultConfigPath is $XDG_CONFIG_HOME/abacus/config.json or ~/.config/abacus/config.json.
func DefaultConfigPath() (string, error) {
	d, err := xdgDir("XDG_CONFIG_HOME", ".config")
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "config.json"), nil
}

// DefaultDataDir is $XDG_DATA_HOME/abacus or ~/.local/share/abacus.
func DefaultDataDir() (string, error) {
	return xdgDir("XDG_DATA_HOME", filepath.Join(".local", "share"))
}

// DefaultWorkspaceDir is the managed fleet workspace abacus offers to create.
func DefaultWorkspaceDir() (string, error) {
	d, err := DefaultDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "workspace"), nil
}

// DefaultLambeConfigPath is the abacus-owned Lambe config that setup writes.
func DefaultLambeConfigPath() (string, error) {
	d, err := xdgDir("XDG_CONFIG_HOME", ".config")
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "lambe.yaml"), nil
}

// ToolPathKey is the setting that points at your own copy of a tool.
func ToolPathKey(tool string) string { return strings.ReplaceAll(tool, "-", "_") + "_path" }

func (c *Config) toolPathPtr(key string) *string {
	switch key {
	case "bd_path":
		return &c.BdPath
	case "beads_lease_path":
		return &c.BeadsLeasePath
	case "lambe_path":
		return &c.LambePath
	case "board_path":
		return &c.BoardPath
	case "abtop_path":
		return &c.AbtopPath
	}
	return &c.RexPath
}

// ToolPath is the program the settings choose for tool ("" means the add-on one).
func (c Config) ToolPath(tool string) string { return *c.toolPathPtr(ToolPathKey(tool)) }

func (c *Config) scanRulePtr(key string) *[]string {
	if key == "exclude" {
		return &c.Exclude
	}
	return &c.Include
}

// ScanRules is the exclude and include settings as the rules discovery applies.
func (c Config) ScanRules() ScanRules { return ScanRules{Exclude: c.Exclude, Include: c.Include} }

// corruptBackup is where the unreadable file at path is set aside: path.corrupt, or the first free path.corrupt.N,
// since an earlier backup may be the only copy of someone's settings.
func corruptBackup(path string) string {
	kept := path + ".corrupt"
	for n := 1; n < 1000; n++ {
		if _, err := os.Lstat(kept); err != nil {
			break
		}
		kept = fmt.Sprintf("%s.corrupt.%d", path, n)
	}
	return kept
}
