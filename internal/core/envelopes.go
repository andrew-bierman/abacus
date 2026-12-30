package core

// The JSON envelopes the write commands and setup print, as named types, so the contract schema
// (`abacus schema`) is derived from the same Go types the CLI encodes. ReportJSON adds schema_version.

// WriteDryRun is `--dry-run --json` of a single write: what would run, nothing run.
type WriteDryRun struct {
	DryRun  bool     `json:"dry_run"`
	Lines   []string `json:"change"`
	Context []string `json:"context,omitempty"`
	Argv    []string `json:"argv"`
	// Steps are the later commands of a plan with several steps.
	Steps [][]string `json:"steps,omitempty"`
	// PlanDigest identifies this plan: pass it as --expect-digest to apply exactly it (see PlanDigest).
	PlanDigest string `json:"plan_digest"`
}

// WriteApplied is `--yes --json` of a single write that was applied; Result is the TaskResult of a
// Tasks write or the BoardResult of a Board write.
type WriteApplied struct {
	Applied    bool   `json:"applied"`
	Result     any    `json:"result"`
	PlanDigest string `json:"plan_digest"`
}

// TaskApplied and BoardApplied are WriteApplied with its Result named, for the schema.
type TaskApplied struct {
	Applied    bool       `json:"applied"`
	Result     TaskResult `json:"result"`
	PlanDigest string     `json:"plan_digest"`
}

// BoardApplied is the applied envelope of a Board write.
type BoardApplied struct {
	Applied    bool        `json:"applied"`
	Result     BoardResult `json:"result"`
	PlanDigest string      `json:"plan_digest"`
}

// BulkDryRunItem is one task of a planned batch.
type BulkDryRunItem struct {
	ID     string   `json:"id"`
	Title  string   `json:"title,omitempty"`
	Change string   `json:"change"`
	Argv   []string `json:"argv"`
}

// BulkDryRun is `tasks bulk --dry-run --json`.
type BulkDryRun struct {
	SchemaVersion int              `json:"schema_version"`
	DryRun        bool             `json:"dry_run"`
	Op            string           `json:"op"`
	Items         []BulkDryRunItem `json:"items"`
	Skipped       []BulkSkip       `json:"skipped,omitempty"`
	PlanDigest    string           `json:"plan_digest"`
}

// SetupResult is the outcome of one setup step that was attempted.
type SetupResult struct {
	Step    StepID `json:"step"`
	Applied bool   `json:"applied"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// SetupReport is `setup --json`: the steps (and what is left after applying), and what was attempted.
type SetupReport struct {
	Steps      []StepInfo    `json:"steps"`
	Results    []SetupResult `json:"results,omitempty"`
	PlanDigest string        `json:"plan_digest"`
	// Error is set when a step was refused because it was not the one reviewed (code "changed"), when its result
	// is unknown, or when it was written but not wholly as asked (code "applied_mismatch").
	Error *ErrorBody `json:"error,omitempty"`
}

// SetupRepairReport is `setup --repair --json`.
type SetupRepairReport struct {
	Results    []SetupResult `json:"results"`
	PlanDigest string        `json:"plan_digest,omitempty"`
	// Error is set when the repair failed: the same object as the error document of any failing command.
	Error *ErrorBody `json:"error,omitempty"`
}

// SchemaIndex is `schema --json`: the schemas `abacus schema` can print, and the file each one has with --out.
type SchemaIndex struct {
	Schemas []SchemaIndexEntry `json:"schemas"`
}

// SchemaIndexEntry names one schema and the commands whose --json output it describes.
type SchemaIndexEntry struct {
	Name     string `json:"name"`
	Commands string `json:"commands"`
	File     string `json:"file"`
}

// DemoConfigPath is the path `config show` gives in demo mode, where there is no settings file and the real one
// is never read.
const DemoConfigPath = "(demo data: no settings file)"

// DemoDeclarativeConfigPath is the path `init --dry-run` and `probe list` give in demo mode: no config.toml is
// read or written there.
const DemoDeclarativeConfigPath = "(demo data: no config.toml)"

// DemoConfigShow is the settings of demo data: none set.
func DemoConfigShow() ConfigShow { return ConfigShow{Path: DemoConfigPath} }

// ConfigShow is `config show --json`: the settings file's path and its settings.
type ConfigShow struct {
	Path string `json:"path"`
	Config
	// Level says which file Path is when a level was asked for: "global" or "project". Sources, ProjectPath
	// and Notes are set by the effective view (no level asked): where each set value came from, the project
	// file that was read, and what in it was ignored.
	Level       string            `json:"level,omitempty"`
	Sources     map[string]string `json:"sources,omitempty"`
	ProjectPath string            `json:"project_path,omitempty"`
	Notes       []string          `json:"notes,omitempty"`
}

// ConfigListEntry is one setting of `config list --json`.
type ConfigListEntry struct {
	Key string `json:"key"`
	// Value is what is in force: text, or a list of text for a list setting (never null).
	Value any `json:"value"`
	// Source is where Value came from: "env", "project", "global" or "default".
	Source      string   `json:"source"`
	Default     any      `json:"default"`
	Type        string   `json:"type"` // "string" or "array"
	Levels      []string `json:"levels"`
	Env         string   `json:"env,omitempty"`
	Description string   `json:"description"`
}

// ConfigList is `config list --json`: every setting with its effective value and the level it came from.
type ConfigList struct {
	Path        string            `json:"path"`
	ProjectPath string            `json:"project_path,omitempty"`
	Settings    []ConfigListEntry `json:"settings"`
	Notes       []string          `json:"notes,omitempty"`
}

// ProjectInfo is one project of the global view: where it is, whether it could be read, and its task
// counts. Counts are zero when State is "error", and Error then says why.
type ProjectInfo struct {
	Name   string `json:"name"`
	Dir    string `json:"dir"`
	Source string `json:"source"`          // root (found by the scan) or recent (a tracker you opened)
	State  string `json:"state"`           // ready or error
	Error  string `json:"error,omitempty"` // why the tracker could not be read
	// Problem and Suggest say the cause in a word (no_database, worktree, server_down) and the one command
	// that would help; present only for an unreadable tracker whose folder explains it.
	Problem string `json:"problem,omitempty"`
	Suggest string `json:"suggest,omitempty"`
	Tasks   int    `json:"tasks"`
	Open    int    `json:"open"`
	Ready   int    `json:"ready"`
	Blocked int    `json:"blocked"`
	// LambeConfig and LeaseConfig: this project's own Queues and Leases config files, when it has them.
	LambeConfig string `json:"lambe_config,omitempty"`
	LeaseConfig string `json:"lease_config,omitempty"`
	// Queues are the Queues daemons that belong to this project (by project_dir or config_path); absent
	// when the Queues tool is older than 0.15 or no daemon is tied to the project.
	Queues []ProjectQueue `json:"queues,omitempty"`
}

// WorkspacesReport is `abacus workspaces --json`: the folders scanned, the trackers found under them and their
// totals. Truncated says a scan limit was reached, so the list may be incomplete.
type WorkspacesReport struct {
	Roots      []string      `json:"roots"`
	Truncated  bool          `json:"truncated,omitempty"`
	Excluded   int           `json:"excluded,omitempty"` // trackers the exclude setting hid
	Notes      []string      `json:"notes,omitempty"`
	Workspaces []ProjectInfo `json:"workspaces"`
	Totals     TaskCounts    `json:"totals"`
	Demo       bool          `json:"demo,omitempty"`
}
