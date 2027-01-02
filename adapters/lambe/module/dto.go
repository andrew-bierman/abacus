package lambe

import "github.com/andrew-bierman/abacus/internal/core"

// Wire DTOs for Lambe's state API v1 (docs/api/state-api.md in the Lambe repo).
// Unknown fields are ignored; absent optional fields decode as their zero value,
// which this package treats as "unknown". Lists accept null and [] alike.

// SupportedAPIVersion is the only `lambe version --json` api_version this module reads.
const SupportedAPIVersion = 1

// Daemon is the supervisor's own state in a snapshot.
type Daemon struct {
	PID        int    `json:"pid"`
	Identity   string `json:"identity"`
	Machine    string `json:"machine"`
	Version    string `json:"version"`
	ConfigPath string `json:"config_path"`
	Actor      string `json:"actor"`
}

// Run is one supervised run in a snapshot.
type Run struct {
	Issue          string `json:"issue"`
	Session        string `json:"session"`
	Attempt        int    `json:"attempt"`
	State          string `json:"state"`
	LastEventAge   string `json:"last_event_age"`
	LastEventAt    string `json:"last_event_at"`
	Phase          string `json:"phase"`
	Workflow       string `json:"workflow"`
	Machine        string `json:"machine"`
	Actor          string `json:"actor"`
	LastActivityAt string `json:"last_activity_at"`
	Stalled        bool   `json:"stalled"`
	Title          string `json:"title"`
	Repo           string `json:"-"` // from the daemon's actor
	core.Origin    `json:"-"`
}

// NeedsHuman is one issue the supervisor has stopped on and a person must handle.
type NeedsHuman struct {
	Issue  string `json:"issue"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
	Since  string `json:"since"`
	Title  string `json:"title"`
	Repo   string `json:"-"` // from the daemon's actor
	// Parts is read from Reason before its line breaks are dropped.
	Parts []string `json:"-"`
	// Machine and Origin are filled in by the module from where the item was read.
	Machine     string `json:"-"`
	core.Origin `json:"-"`
}

// Snapshot is the supervisor's status document (schema version 1).
type Snapshot struct {
	SchemaVersion int          `json:"schema_version"`
	Daemon        Daemon       `json:"daemon"`
	Runs          []Run        `json:"runs"`
	NeedsHuman    []NeedsHuman `json:"needs_human"`
	RunsAsOf      string       `json:"runs_as_of"`
	TickAt        string       `json:"tick_at"`
	// StallAfterSeconds is the daemon's single stall threshold; 0 when unknown (older daemon).
	StallAfterSeconds int `json:"stall_after_seconds"`
}

// Blocker is one issue that blocks a queued issue.
type Blocker struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// QueueRow is one queued issue.
type QueueRow struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Reason   string    `json:"reason"`
	Blocked  bool      `json:"blocked"`
	Blockers []Blocker `json:"blockers"`
	// Machine and Origin are filled in by the module from where the row was read.
	Machine     string `json:"-"`
	core.Origin `json:"-"`
}

// Queue is the supervisor's queue document.
type Queue struct {
	SchemaVersion int        `json:"schema_version"`
	Daemon        Daemon     `json:"daemon"`
	AsOf          string     `json:"as_of"`
	Rows          []QueueRow `json:"rows"`
}

// HistoryRun is one finished run.
type HistoryRun struct {
	Issue     string `json:"issue"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Phase     string `json:"phase"`
	Outcome   string `json:"outcome"`
	Attempt   int    `json:"attempt"`
	UpdatedAt string `json:"updated_at"`
}

// History is the supervisor's run history document.
type History struct {
	SchemaVersion int          `json:"schema_version"`
	Daemon        Daemon       `json:"daemon"`
	AsOf          string       `json:"as_of"`
	Runs          []HistoryRun `json:"runs"`
}

// QuotaResponse is Lambe's GET /api/v1/quota document (schema version 1):
// read-only cached host cswap quota telemetry and optional long-TTL offline spend.
type QuotaResponse struct {
	SchemaVersion int           `json:"schema_version"`
	Daemon        Daemon        `json:"daemon"`
	AsOf          string        `json:"as_of"`
	Cswap         CswapQuota    `json:"cswap"`
	Spend         *SpendSummary `json:"spend,omitempty"`
}

// CswapQuota carries cached read-only multi-account Claude quota telemetry.
type CswapQuota struct {
	Available           bool           `json:"available"`
	Cached              bool           `json:"cached"`
	AsOf                string         `json:"as_of"`
	Note                string         `json:"note"`
	ActiveAccountNumber int            `json:"active_account_number"`
	Accounts            []CswapAccount `json:"accounts"`
}

// CswapAccount is one enabled Claude account reported by a host's cswap.
type CswapAccount struct {
	Number         int                 `json:"number"`
	Alias          string              `json:"alias"`
	Email          string              `json:"email"`
	Active         bool                `json:"active"`
	Plan           string              `json:"plan"`
	PlanTier       string              `json:"plan_tier"`
	UsageStatus    string              `json:"usage_status"`
	UsageFetchedAt string              `json:"usage_fetched_at"`
	FiveHour       *CswapWindow        `json:"five_hour,omitempty"`
	SevenDay       *CswapWindow        `json:"seven_day,omitempty"`
	Scoped         []CswapScopedWindow `json:"scoped,omitempty"`
}

// CswapWindow holds usage, reset, and pace projection fields for one window.
type CswapWindow struct {
	Pct                   *float64 `json:"pct,omitempty"`
	ResetsAt              string   `json:"resets_at,omitempty"`
	ExpectedPct           *float64 `json:"expected_pct,omitempty"`
	AheadOfPace           *bool    `json:"ahead_of_pace,omitempty"`
	WillLastToReset       *bool    `json:"will_last_to_reset,omitempty"`
	ProjectedExhaustionAt string   `json:"projected_exhaustion_at,omitempty"`
}

// CswapScopedWindow is one model-scoped allowance window.
type CswapScopedWindow struct {
	Name string `json:"name"`
	CswapWindow
}

// SpendSummary holds optional long-TTL offline ccusage spend telemetry.
type SpendSummary struct {
	Available    bool           `json:"available"`
	Cached       bool           `json:"cached"`
	AsOf         string         `json:"as_of"`
	TTLSeconds   int            `json:"ttl_seconds"`
	Since        string         `json:"since"`
	Note         string         `json:"note"`
	TotalCostUSD float64        `json:"total_cost_usd"`
	TotalTokens  int64          `json:"total_tokens"`
	Harnesses    []HarnessSpend `json:"harnesses"`
}

// HarnessSpend is one harness's offline spend rollup.
type HarnessSpend struct {
	Harness             string       `json:"harness"`
	TotalCostUSD        float64      `json:"total_cost_usd"`
	TotalTokens         int64        `json:"total_tokens"`
	InputTokens         int64        `json:"input_tokens"`
	OutputTokens        int64        `json:"output_tokens"`
	CacheReadTokens     int64        `json:"cache_read_tokens"`
	CacheCreationTokens int64        `json:"cache_creation_tokens"`
	Days                []DailySpend `json:"days,omitempty"`
}

// DailySpend is one day's spend entry within a harness.
type DailySpend struct {
	Date         string  `json:"date"`
	TotalCostUSD float64 `json:"total_cost_usd"`
	TotalTokens  int64   `json:"total_tokens"`
}

type errorBody struct {
	SchemaVersion int    `json:"schema_version"`
	Error         string `json:"error"`
	Message       string `json:"message"`
}

// Descriptor is the per-daemon discovery file. BearerToken is secret: never log or print it.
type Descriptor struct {
	SchemaVersion int    `json:"schema_version"`
	Instance      string `json:"instance"`
	Addr          string `json:"addr"`
	BearerToken   string `json:"bearer_token"`
	PID           int    `json:"pid"`
	Identity      string `json:"identity"`
	Version       string `json:"version"`
	ConfigPath    string `json:"config_path"`
	StartedAt     string `json:"started_at"`
}

// SourceTracker labels a View read from the tracker with no daemon (`lambe status -json`).
const SourceTracker = "tracker subset"

// View is everything the status and TUI surfaces read in one poll. Source is empty for a
// live state-API read; SourceTracker marks the degraded subset, which has no queue.
type View struct {
	Snapshot Snapshot
	Queue    Queue
	History  History // best effort: empty when the history route is unavailable
	// HistoryErr is why the history could not be read ("" when it was); sanitized with the rest.
	HistoryErr string
	// QueueErr is why the queue could not be read ("" when it was): the runs are still shown.
	QueueErr string
	Source   string
	// Offline is the configured hosts that could not be read.
	Offline []string
	// Daemons is how many live daemons were merged into this view (0 or 1 for a single one).
	Daemons int
	// Skipped is how many more live daemons could not be read, and SkippedErr why the first could not.
	Skipped    int
	SkippedErr string
	// Stores is how many task stores `lambe status` answered for, when its config has several.
	Stores int
	// LocalNames is what the daemons of this machine call it.
	LocalNames []string
	// Notes are health findings of a live read (a stale loop heartbeat, a queue not read yet): the
	// view is shown, but never as healthy.
	Notes []string
}
