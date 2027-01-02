package core

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The Agents domain is one dashboard of every coding agent running on this machine, across
// harnesses (Claude Code, Codex, ...). Feeds (modules that implement AgentFeed) each report what
// they can see; MergeAgents joins the answers. Nothing here writes anything.

// AgentState is what an agent is doing. The values are a closed set; a feed that cannot tell says
// AgentUnknown, never a guess dressed as a fact (Agent.Source says how the state was learned).
type AgentState string

const (
	AgentRunning AgentState = "running"
	AgentIdle    AgentState = "idle"
	AgentWaiting AgentState = "waiting" // wants a person (a prompt or a permission)
	AgentError   AgentState = "error"
	AgentStopped AgentState = "stopped"
	AgentUnknown AgentState = "unknown"
)

// AgentStates is the display and filter order.
var AgentStates = []AgentState{AgentWaiting, AgentError, AgentRunning, AgentIdle, AgentUnknown, AgentStopped}

// Valid reports whether s is one of the closed set.
func (s AgentState) Valid() bool {
	switch s {
	case AgentWaiting, AgentError, AgentRunning, AgentIdle, AgentUnknown, AgentStopped:
		return true
	}
	return false
}

// Normalize maps an undeclared state to AgentUnknown, so no front-end sees a value outside the set.
func (s AgentState) Normalize() AgentState {
	if s.Valid() {
		return s
	}
	return AgentUnknown
}

// Tone is the state's severity for every front-end.
func (s AgentState) Tone() Tone {
	switch s {
	case AgentRunning:
		return ToneOK
	case AgentWaiting:
		return ToneWarn
	case AgentError:
		return ToneFail
	}
	return ToneMuted
}

// rank orders states for the default sort: what needs a person first.
func (s AgentState) rank() int {
	switch s {
	case AgentWaiting:
		return 0
	case AgentError:
		return 1
	case AgentRunning:
		return 2
	case AgentIdle:
		return 3
	case AgentUnknown:
		return 4
	case AgentStopped:
		return 5
	}
	return len(AgentStates)
}

// AgentEvidence says how a fact about an agent was learned, so a guess is never shown as certain.
type AgentEvidence string

const (
	EvidenceMonitor    AgentEvidence = "monitor"    // a live session monitor that watches processes and sessions together
	EvidenceHook       AgentEvidence = "hook"       // the harness itself says it (Claude Code, in its own state file)
	EvidenceTranscript AgentEvidence = "transcript" // inferred from the session file's last records and age
	EvidencePane       AgentEvidence = "pane"       // inferred from a terminal pane
	EvidenceProcess    AgentEvidence = "process"    // a matching process exists; nothing is known about what it is doing
)

// priority is who wins a conflict: an agent's own word, then the monitor, then files, then a bare process.
func (e AgentEvidence) priority() int {
	switch e {
	case EvidenceHook:
		return 5
	case EvidenceMonitor:
		return 4
	case EvidenceTranscript:
		return 3
	case EvidencePane:
		return 2
	case EvidenceProcess:
		return 1
	}
	return 0
}

// Harness ids and their display names.
const (
	HarnessClaude   = "claude-code"
	HarnessCodex    = "codex"
	HarnessGemini   = "gemini-cli"
	HarnessOpenCode = "opencode"
	HarnessAider    = "aider"
	HarnessPi       = "pi"
	HarnessCopilot  = "copilot-cli"
	HarnessQwen     = "qwen-code"
	HarnessGrok     = "grok"
	HarnessHermes   = "hermes"
)

// Harnesses is every harness id the Agents feeds can name, in display order. harness stays an open string
// in the schema (a new harness is additive, so a schema enum would break a client that generates one); this
// list is what the drift tests pin against the titles, the process rules and docs/agents.md.
var Harnesses = []string{HarnessClaude, HarnessCodex, HarnessGemini, HarnessOpenCode, HarnessPi, HarnessAider,
	HarnessCopilot, HarnessQwen, HarnessGrok, HarnessHermes}

// HarnessTitle is the display name of a harness id (an unknown id is shown as it is).
func HarnessTitle(id string) string {
	switch id {
	case HarnessClaude:
		return "Claude Code"
	case HarnessCodex:
		return "Codex"
	case HarnessGemini:
		return "Gemini CLI"
	case HarnessOpenCode:
		return "OpenCode"
	case HarnessAider:
		return "Aider"
	case HarnessPi:
		return "pi"
	case HarnessCopilot:
		return "Copilot CLI"
	case HarnessQwen:
		return "Qwen Code"
	case HarnessGrok:
		return "Grok"
	case HarnessHermes:
		return "Hermes"
	}
	return id
}

// TermRef says where an agent's terminal lives. Ref is the machine-readable address; Command is
// the line a person can copy to get there. abacus never runs it.
type TermRef struct {
	Kind    string `json:"kind"` // "tmux pane" | "cmux surface" | "rex session"
	Ref     string `json:"ref"`
	Command string `json:"command,omitempty"`
}

// Terminal kinds.
const (
	TermTmux = "tmux pane"
	TermCmux = "cmux surface"
	TermRex  = "rex session"
)

// AgentPort is a listening port owned by an agent's child process.
type AgentPort struct {
	Port    int    `json:"port"`
	PID     int    `json:"pid,omitempty"`
	Command string `json:"command,omitempty"`
}

// AgentChild is a process an agent started (a build, a test run, a dev server).
type AgentChild struct {
	PID     int    `json:"pid"`
	Command string `json:"command"`
	MemKB   *int64 `json:"mem_kb,omitempty"`
	Port    int    `json:"port,omitempty"`
}

// Subagent is one helper an agent spawned.
type Subagent struct {
	Name   string `json:"name"`
	State  string `json:"state,omitempty"` // free text from the harness ("working", "done")
	Tokens *int64 `json:"tokens,omitempty"`
	// Started and LastActivity are RFC 3339 in UTC, "" when unknown.
	Started      string `json:"started,omitempty"`
	LastActivity string `json:"last_activity,omitempty"`
}

// AgentGit is a repository's uncommitted work: files added (new or untracked) and files changed.
// Absent means unknown (git could not be read), never zero.
type AgentGit struct {
	Added    int `json:"added"`
	Modified int `json:"modified"`
}

// maxTurnPoints bounds the per-turn token series of one agent.
const maxTurnPoints = 120

// MaxTokenCount bounds any token figure a feed reports (a trillion): a larger or negative one is a
// feed's bug or a hostile file, never data, and is unknown. It keeps every sum and scale in a front end
// far from overflow.
const MaxTokenCount = 1_000_000_000_000

// Agent is one coding agent. Pointer fields are nil when unknown (nil is never zero).
type Agent struct {
	ID           string     `json:"id"`
	Harness      string     `json:"harness"`
	PID          int        `json:"pid,omitempty"`
	SessionID    string     `json:"session_id,omitempty"`
	Repo         string     `json:"repo,omitempty"`
	Branch       string     `json:"branch,omitempty"`
	Worktree     string     `json:"worktree,omitempty"` // set only for a linked worktree
	Cwd          string     `json:"cwd,omitempty"`
	Model        string     `json:"model,omitempty"`
	State        AgentState `json:"state"`
	Task         string     `json:"task,omitempty"`
	Name         string     `json:"name,omitempty"`          // the session's title, when the harness gives it one
	LastActivity string     `json:"last_activity,omitempty"` // RFC 3339, UTC
	Tokens       *int64     `json:"tokens,omitempty"`
	CostUSD      *float64   `json:"cost_usd,omitempty"`
	ContextPct   *float64   `json:"context_pct,omitempty"`
	// ContextTokens is what the last model call read in (its prompt), ContextWindow the model's limit
	// when the harness records one; ContextPct is derived from the two when the feed gave no share.
	ContextTokens *int64 `json:"context_tokens,omitempty"`
	ContextWindow *int64 `json:"context_window,omitempty"`
	// TurnTokens is one point per model response, oldest first (cache reads left out), for a
	// sparkline. It covers the part of the session a bounded read saw, not necessarily all of it.
	TurnTokens []int64   `json:"turn_tokens,omitempty"`
	Git        *AgentGit `json:"git,omitempty"`
	Term       *TermRef  `json:"term,omitempty"`
	// Source says how State was learned; Sources is every feed that saw this agent.
	Source   AgentEvidence   `json:"source"`
	Sources  []AgentEvidence `json:"sources,omitempty"`
	Ports    []AgentPort     `json:"ports,omitempty"`
	Children []AgentChild    `json:"children,omitempty"`
	Subs     []Subagent      `json:"subagents,omitempty"`
	// Background is the background agents the session is running now, from its own files. Subs is every
	// one a monitor knows of, finished ones too.
	Background []Subagent `json:"background,omitempty"`
	// WaitingFor is what the harness says it waits for a person to do; set only when it says so itself.
	WaitingFor string `json:"waiting_for,omitempty"`
	// OuterSession is the id of the session, in a program that runs agents (Omnigent), that this agent
	// is. That program lists it too: see FactoryView, which counts it once. Not part of any document.
	OuterSession string `json:"-"`
}

// Title is "Harness" for display.
func (a Agent) Title() string { return HarnessTitle(a.Harness) }

// Last parses LastActivity (zero when unknown).
func (a Agent) Last() time.Time {
	t, _ := time.Parse(time.RFC3339, a.LastActivity)
	return t
}

// Age is how long ago the agent was last active as a short word ("4s", "3m", "2h", "5d"), "" when unknown.
func (a Agent) Age(now time.Time) string {
	t := a.Last()
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < 0:
		return "0s"
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// Guess reports whether the state was inferred rather than reported by the monitor or the harness.
func (a Agent) Guess() bool {
	return a.Source != EvidenceMonitor && a.Source != EvidenceHook
}

// RateLimit is one harness account's usage windows, nil when a window is unknown.
type RateLimit struct {
	Harness string `json:"harness"`
	// Account names the harness account these windows belong to (an email or alias), so one
	// harness can report several accounts side by side; empty when the source did not say.
	Account string `json:"account,omitempty"`
	// Plan is the account's plan label when the source knows it ("max", "pro", ...).
	Plan           string   `json:"plan,omitempty"`
	FiveHourPct    *float64 `json:"five_hour_pct,omitempty"`
	FiveHourResets string   `json:"five_hour_resets_at,omitempty"`
	SevenDayPct    *float64 `json:"seven_day_pct,omitempty"`
	SevenDayResets string   `json:"seven_day_resets_at,omitempty"`
	// Optional pace projection fields from cswap / lambe GET /api/v1/quota (omitted when unknown).
	FiveHourExpectedPct  *float64 `json:"five_hour_expected_pct,omitempty"`
	FiveHourAheadOfPace  *bool    `json:"five_hour_ahead_of_pace,omitempty"`
	FiveHourWillLast     *bool    `json:"five_hour_will_last_to_reset,omitempty"`
	FiveHourExhaustionAt string   `json:"five_hour_projected_exhaustion_at,omitempty"`
	SevenDayExpectedPct  *float64 `json:"seven_day_expected_pct,omitempty"`
	SevenDayAheadOfPace  *bool    `json:"seven_day_ahead_of_pace,omitempty"`
	SevenDayWillLast     *bool    `json:"seven_day_will_last_to_reset,omitempty"`
	SevenDayExhaustionAt string   `json:"seven_day_projected_exhaustion_at,omitempty"`
	// SourceHost optionally names the remote stateapi host that reported this quota.
	SourceHost string `json:"source_host,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
	// The two slots are the near and the far window (5 hours and 7 days by default). A source that
	// records the real length says so here, so a 30-day allowance is never drawn as a 7-day one.
	ShortWindowMinutes int64 `json:"short_window_minutes,omitempty"`
	LongWindowMinutes  int64 `json:"long_window_minutes,omitempty"`
	// Stale is set (by the feed that read them, see RateLimitStale) when the numbers are older than
	// RateLimitStaleAfter or say nothing about their age: a front end dims them and drops the reset
	// countdown, since the window may have rolled over.
	Stale bool `json:"stale,omitempty"`
}

// RateLimitStaleAfter is how old a rate-limit read may be before it is marked stale.
const RateLimitStaleAfter = 10 * time.Minute

// rateLimitSkew is how far ahead of this machine's clock a read's time may be before it is distrusted.
const rateLimitSkew = 2 * time.Minute

// WindowLabel names a window from its length in minutes ("5h", "7d", "30d", "90m"); def is used
// when the source did not say.
func WindowLabel(minutes int64, def string) string {
	switch {
	case minutes <= 0:
		return def
	case minutes%(24*60) == 0:
		return fmt.Sprintf("%dd", minutes/(24*60))
	case minutes%60 == 0:
		return fmt.Sprintf("%dh", minutes/60)
	}
	return fmt.Sprintf("%dm", minutes)
}

// updated parses UpdatedAt (zero when unknown).
func (l RateLimit) updated() time.Time {
	t, _ := time.Parse(time.RFC3339, l.UpdatedAt)
	return t
}

// RateLimitStale is whether a read made at updatedAt (RFC 3339, "" when unknown) is stale at now. Each
// feed marks its own entries with it, using its own clock, so a feed under test is deterministic.
func RateLimitStale(updatedAt string, now time.Time) bool {
	t, err := time.Parse(time.RFC3339, updatedAt)
	// a time in the future (beyond clock skew) is as untrustworthy as no time
	return err != nil || now.Sub(t) > RateLimitStaleAfter || t.Sub(now) > rateLimitSkew
}

// rateLimitKey identifies one account's windows: a harness plus its account (an account-less read
// keeps the plain harness, so one harness with no account still yields one line).
func rateLimitKey(l RateLimit) string {
	if l.Account == "" {
		return l.Harness
	}
	return l.Harness + "\x00" + l.Account
}

// mergeRateLimits keeps one entry per harness account (two feeds may both see one account): the one
// updated most recently wins, an entry with a known time beating one without, then the earlier feed.
func mergeRateLimits(in []RateLimit) []RateLimit {
	if len(in) == 0 {
		return nil
	}
	out := make([]RateLimit, 0, len(in))
	times := make([]time.Time, 0, len(in))
	at := make(map[string]int, len(in))
	for _, l := range in {
		k := rateLimitKey(l)
		i, ok := at[k]
		if !ok {
			at[k] = len(out)
			out = append(out, l)
			times = append(times, l.updated())
			continue
		}
		if t := l.updated(); t.After(times[i]) {
			out[i] = l
			times[i] = t
		}
	}
	return out
}

// HostVitals is the machine's own load, read beside the agents so a monitor can show what they run
// on. Every field is nil when unknown (nil is never zero); CleanHost makes the rest trustworthy.
type HostVitals struct {
	CPUPercent *float64  `json:"cpu_percent,omitempty"` // 0..100
	MemUsed    *int64    `json:"mem_used,omitempty"`    // bytes; present only with MemTotal, never above it
	MemTotal   *int64    `json:"mem_total,omitempty"`   // bytes, positive
	Load       []float64 `json:"load,omitempty"`        // the 1, 5 and 15 minute averages together, or absent
}

// maxTokenRate bounds the tokens-per-second figure (a billion): more, or infinity, is a feed's bug.
const maxTokenRate = 1e9

// MonitorThemes are the names `abacus monitor --theme` accepts and `t` cycles.
var MonitorThemes = []string{"auto", "basic", "mono"}

// maxMemBytes bounds a memory figure (a petabyte): more is a feed's bug, not a machine.
const maxMemBytes = 1 << 50

// CleanHost keeps only what can be believed: a share is clamped to 0..100 and must be finite, memory
// must be a positive total with a used figure inside it, and the load average is three finite,
// non-negative numbers or nothing. A sample with nothing left is nil.
func CleanHost(h *HostVitals) *HostVitals {
	if h == nil {
		return nil
	}
	var o HostVitals
	if p := h.CPUPercent; p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0) {
		v := math.Max(0, math.Min(100, *p))
		o.CPUPercent = &v
	}
	if t, u := h.MemTotal, h.MemUsed; t != nil && u != nil && *t > 0 && *t <= maxMemBytes && *u >= 0 && *u <= *t {
		total, used := *t, *u
		o.MemTotal, o.MemUsed = &total, &used
	}
	if len(h.Load) == 3 {
		ok := true
		for _, v := range h.Load {
			ok = ok && v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v)
		}
		if ok {
			o.Load = append([]float64(nil), h.Load...)
		}
	}
	if o.CPUPercent == nil && o.MemTotal == nil && o.Load == nil {
		return nil
	}
	return &o
}

// AgentsReport is the typed view of the Agents domain.
type AgentsReport struct {
	Header
	Agents      []Agent     `json:"agents"`
	RateLimits  []RateLimit `json:"rate_limits,omitempty"`
	OrphanPorts []AgentPort `json:"orphan_ports,omitempty"`
	TokenRate   *float64    `json:"token_rate,omitempty"` // tokens per second across agents, nil when unknown
	Host        *HostVitals `json:"host,omitempty"`       // the machine's own load, nil when no feed could read it
	// Notes say which feeds could not be read or whose answer was not understood. A note is not a
	// failure: the other feeds still count.
	Notes []string `json:"notes,omitempty"`
}

// AgentsExtra is what a feed may add beyond agents.
type AgentsExtra struct {
	RateLimits  []RateLimit
	OrphanPorts []AgentPort
	TokenRate   *float64
	Host        *HostVitals
}

// AgentFeed is a module that can see agents. Several feeds are merged; any of them may be
// partial. The error of a feed becomes a note, never the failure of the domain.
type AgentFeed interface {
	Agents(ctx context.Context) ([]Agent, AgentsExtra, error)
}

const (
	maxAgentTask   = 160
	maxAgentFields = 200
)

var secretRE = regexp.MustCompile(`(?i)\b(sk-[a-z0-9_-]{12,}|gh[pousr]_[a-z0-9]{16,}|xox[abp]-[a-z0-9-]{10,}|bearer\s+[a-z0-9._-]{16,}|AKIA[0-9A-Z]{16})`)

// The patterns below mask the shapes a credential most often takes in a command line or a prompt: a
// flag that names one, a KEY=VALUE whose name does, and a password inside a URL. They are a safety net,
// not a guarantee: a secret in plain prose, or behind a flag with an ordinary name, is not recognized
// (docs/agents.md says so).
var (
	secretFlagRE = regexp.MustCompile(`(?i)(--?(?:api[-_]?key|access[-_]?key|auth[-_]?token|access[-_]?token|token|password|passwd|pass|secret|client[-_]?secret|credentials?|bearer)(?:=|\s+))\S+`)
	secretEnvRE  = regexp.MustCompile(`(?i)\b([a-z0-9_]*(?:key|token|secret|password|passwd|credential)[a-z0-9_]*=)\S+`)
	secretURLRE  = regexp.MustCompile(`(://[^/\s:@]+:)[^@\s]+@`)
)

// collapseSingleLine matches strings.Join(strings.Fields(s), " ") with zero allocations when s is
// already trimmed, single-spaced text.
func collapseSingleLine(s string) string {
	if s == "" {
		return ""
	}
	clean := true
	prevSpace := true // true at start so leading space fails fast
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if b == ' ' {
				if prevSpace {
					clean = false
					break
				}
				prevSpace = true
			} else if b == '\t' || b == '\n' || b == '\v' || b == '\f' || b == '\r' {
				clean = false
				break
			} else {
				prevSpace = false
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			clean = false
			break
		}
		prevSpace = false
		i += size
	}
	if clean && !prevSpace {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	inWord := false
	needSpace := false
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r' {
				if inWord {
					needSpace = true
					inWord = false
				}
				i++
				continue
			}
			if needSpace {
				b.WriteByte(' ')
				needSpace = false
			}
			b.WriteByte(c)
			inWord = true
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			if inWord {
				needSpace = true
				inWord = false
			}
			i += size
			continue
		}
		if needSpace {
			b.WriteByte(' ')
			needSpace = false
		}
		b.WriteString(s[i : i+size])
		inWord = true
		i += size
	}
	return b.String()
}

// mayHaveSecretToken is a sound ASCII pre-filter for secretRE on single-line collapsed text.
func mayHaveSecretToken(s string) bool {
	if len(s) < 15 {
		return false
	}
	for i := 0; i <= len(s)-15; i++ {
		switch s[i] | 0x20 {
		case 's':
			if s[i+1]|0x20 == 'k' && s[i+2] == '-' {
				return true
			}
		case 'g':
			if i+20 <= len(s) && s[i+1]|0x20 == 'h' && s[i+3] == '_' {
				return true
			}
		case 'x':
			if s[i+1]|0x20 == 'o' && s[i+2]|0x20 == 'x' && s[i+4] == '-' {
				return true
			}
		case 'b':
			if i+23 <= len(s) && s[i+1]|0x20 == 'e' && s[i+2]|0x20 == 'a' &&
				s[i+3]|0x20 == 'r' && s[i+4]|0x20 == 'e' && s[i+5]|0x20 == 'r' && s[i+6] == ' ' {
				return true
			}
		case 'a':
			if i+20 <= len(s) && s[i+1]|0x20 == 'k' && s[i+2]|0x20 == 'i' && s[i+3]|0x20 == 'a' {
				return true
			}
		}
	}
	return false
}

// mayHaveSecretFlag is a sound ASCII pre-filter for secretFlagRE on single-line collapsed text.
func mayHaveSecretFlag(s string) bool {
	if len(s) < 7 || (strings.IndexByte(s, '=') < 0 && strings.IndexByte(s, ' ') < 0) {
		return false
	}
	for i := 0; i <= len(s)-7; i++ {
		if s[i] != '-' {
			continue
		}
		j := i + 1
		if j < len(s) && s[j] == '-' {
			j++
		}
		if j >= len(s) {
			break
		}
		switch s[j] | 0x20 {
		case 'a', 'b', 'c', 'p', 's', 't':
			return true
		}
	}
	return false
}

// CleanAgentText makes text from a transcript, a process list or a monitor safe to show: control
// characters removed, one line, obvious credentials masked, at most max runes.
func CleanAgentText(s string, max int) string {
	if s == "" {
		return ""
	}
	s = collapseSingleLine(Sanitize(s))
	if s == "" {
		return ""
	}
	if mayHaveSecretToken(s) {
		s = secretRE.ReplaceAllString(s, "[redacted]")
	}
	if mayHaveSecretFlag(s) {
		s = secretFlagRE.ReplaceAllString(s, "${1}[redacted]")
	}
	if len(s) >= 5 && strings.IndexByte(s, '=') >= 0 {
		s = secretEnvRE.ReplaceAllString(s, "${1}[redacted]")
	}
	if strings.IndexByte(s, '@') >= 0 && strings.Contains(s, "://") {
		s = secretURLRE.ReplaceAllString(s, "${1}[redacted]@")
	}
	if max > 0 && len(s) > max && utf8.RuneCountInString(s) > max {
		cut := 0
		for count := 0; count < max-1; count++ {
			_, size := utf8.DecodeRuneInString(s[cut:])
			cut += size
		}
		s = s[:cut] + "…"
	}
	return s
}

// Clean returns a copy with every text field sanitized and every enum normalized.
func (a Agent) Clean() Agent {
	c := func(s string) string { return CleanAgentText(s, maxAgentFields) }
	a.Harness, a.Repo, a.Branch, a.Worktree, a.Cwd, a.Model = c(a.Harness), c(a.Repo), c(a.Branch), c(a.Worktree), c(a.Cwd), c(a.Model)
	a.SessionID, a.LastActivity = c(a.SessionID), c(a.LastActivity)
	a.Task = CleanAgentText(a.Task, maxAgentTask)
	a.Name = CleanAgentText(a.Name, maxAgentTask)
	a.WaitingFor = CleanAgentText(a.WaitingFor, maxAgentTask)
	a.State = a.State.Normalize()
	if a.Term != nil {
		t := *a.Term
		t.Kind, t.Ref, t.Command = c(t.Kind), c(t.Ref), c(t.Command)
		a.Term = &t
	}
	a.Children = append([]AgentChild(nil), a.Children...) // never edit the feed's own slices
	for i := range a.Children {
		a.Children[i].Command = c(a.Children[i].Command)
	}
	a.Ports = append([]AgentPort(nil), a.Ports...)
	for i := range a.Ports {
		a.Ports[i].Command = c(a.Ports[i].Command)
	}
	subs := func(l []Subagent) []Subagent {
		l = append([]Subagent(nil), l...)
		for i, s := range l {
			l[i].Name, l[i].State, l[i].Started, l[i].LastActivity = CleanAgentText(s.Name, maxAgentTask), c(s.State), c(s.Started), c(s.LastActivity)
		}
		return l
	}
	a.Subs, a.Background = subs(a.Subs), subs(a.Background)
	if a.ContextPct != nil {
		v := *a.ContextPct
		if v < 0 || v > 100 || v != v {
			a.ContextPct = nil
		}
	}
	if a.ContextTokens != nil && (*a.ContextTokens < 0 || *a.ContextTokens > MaxTokenCount) {
		a.ContextTokens = nil
	}
	if a.ContextWindow != nil && (*a.ContextWindow <= 0 || *a.ContextWindow > MaxTokenCount) {
		a.ContextWindow = nil
	}
	if c := a.CostUSD; c != nil && (*c < 0 || *c != *c || *c > 1e9) {
		a.CostUSD = nil
	}
	if a.Tokens != nil && (*a.Tokens < 0 || *a.Tokens > MaxTokenCount) {
		a.Tokens = nil
	}
	if a.ContextPct == nil && a.ContextTokens != nil && a.ContextWindow != nil {
		if v := float64(*a.ContextTokens) / float64(*a.ContextWindow) * 100; v <= 100 {
			a.ContextPct = &v
		}
	}
	a.TurnTokens = cleanTurns(a.TurnTokens)
	if g := a.Git; g != nil {
		if g.Added < 0 || g.Modified < 0 {
			a.Git = nil
		} else {
			c := *g
			a.Git = &c
		}
	}
	return a
}

// cleanTurns copies the series, keeping the newest maxTurnPoints and dropping a series with a
// negative point (a feed's bug, not data).
func cleanTurns(in []int64) []int64 {
	if len(in) == 0 {
		return nil
	}
	if len(in) > maxTurnPoints {
		in = in[len(in)-maxTurnPoints:]
	}
	for _, v := range in {
		if v < 0 || v > MaxTokenCount {
			return nil
		}
	}
	return append([]int64(nil), in...)
}

// CleanExtra is Clean for what a feed reports beyond agents: every string is sanitized and masked,
// a share outside 0..100 is unknown. It is applied at the same door as Agent.Clean.
func CleanExtra(x AgentsExtra) AgentsExtra {
	pct := func(p *float64) *float64 {
		if p == nil || *p < 0 || *p > 100 || *p != *p {
			return nil
		}
		return p
	}
	var out AgentsExtra
	for _, l := range x.RateLimits {
		l.Harness = CleanAgentText(l.Harness, maxAgentFields)
		l.Account = CleanAgentText(l.Account, 120)
		l.Plan = CleanAgentText(l.Plan, 40)
		l.FiveHourResets, l.SevenDayResets, l.UpdatedAt = CleanAgentText(l.FiveHourResets, maxAgentFields), CleanAgentText(l.SevenDayResets, maxAgentFields), CleanAgentText(l.UpdatedAt, maxAgentFields)
		l.FiveHourPct, l.SevenDayPct = pct(l.FiveHourPct), pct(l.SevenDayPct)
		l.ShortWindowMinutes, l.LongWindowMinutes = max(0, l.ShortWindowMinutes), max(0, l.LongWindowMinutes)
		out.RateLimits = append(out.RateLimits, l)
	}
	for _, p := range x.OrphanPorts {
		p.Command = CleanAgentText(p.Command, maxAgentFields)
		out.OrphanPorts = append(out.OrphanPorts, p)
	}
	out.Host = CleanHost(x.Host)
	out.TokenRate = x.TokenRate
	if t := x.TokenRate; t != nil && (*t < 0 || *t != *t || *t > maxTokenRate) {
		out.TokenRate = nil
	}
	return out
}

// AgentID is the stable id of an agent: its harness plus the pid, else the session.
func AgentID(a Agent) string {
	switch {
	case a.PID > 0:
		return a.Harness + ":" + strconv.Itoa(a.PID)
	case a.SessionID != "":
		return a.Harness + ":" + a.SessionID
	}
	return a.Harness + ":" + a.Cwd
}

// MergeAgents joins the agents of several feeds. Two records are one agent when they share a pid
// or a session id (the same harness only). Fields are filled from the strongest evidence first;
// State and Source come from the strongest feed that knew the state. The result is sorted.
func MergeAgents(lists ...[]Agent) []Agent {
	total := 0
	for _, l := range lists {
		total += len(l)
	}
	if total == 0 {
		return []Agent{}
	}
	all := make([]Agent, 0, total)
	for _, l := range lists {
		for _, a := range l {
			a = a.Clean()
			if a.Source == "" {
				a.Source = EvidenceProcess
			}
			all = append(all, a)
		}
	}
	// union-find over records that share a pid or session
	parent := make([]int, len(all))
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	// Same harness and pid is the same agent. A shared session id joins records too, unless the two
	// groups hold different pids: a resumed session id can sit in two live processes, and they stay two
	// agents.
	type pidKey struct {
		harness string
		pid     int
	}
	type sessKey struct {
		harness string
		session string
	}
	pidOf := make(map[int]int, len(all)) // group root -> its pid (0: none yet)
	seen := make(map[pidKey]int, len(all))
	for i, a := range all {
		if a.PID > 0 {
			key := pidKey{harness: a.Harness, pid: a.PID}
			if j, ok := seen[key]; ok {
				parent[find(i)] = find(j)
			} else {
				seen[key] = i
			}
		}
	}
	for i, a := range all {
		if r := find(i); a.PID > 0 {
			pidOf[r] = a.PID
		}
	}
	sess := make(map[sessKey]int, len(all))
	for i, a := range all {
		if a.SessionID == "" {
			continue
		}
		key := sessKey{harness: a.Harness, session: a.SessionID}
		j, ok := sess[key]
		if !ok {
			sess[key] = i
			continue
		}
		ri, rj := find(i), find(j)
		if ri == rj {
			continue
		}
		if pi, pj := pidOf[ri], pidOf[rj]; pi != 0 && pj != 0 && pi != pj {
			continue
		}
		parent[ri] = rj
		if pidOf[rj] == 0 {
			pidOf[rj] = pidOf[ri]
		}
	}
	groupAt := make(map[int]int, len(all))
	groups := make([][]Agent, 0, len(all))
	for i, a := range all {
		r := find(i)
		idx, ok := groupAt[r]
		if !ok {
			idx = len(groups)
			groupAt[r] = idx
			groups = append(groups, []Agent{a})
		} else {
			groups[idx] = append(groups[idx], a)
		}
	}
	out := make([]Agent, len(groups))
	for i, g := range groups {
		out[i] = mergeOne(g)
	}
	SortAgents(out)
	return out
}

func mergeOne(g []Agent) Agent {
	if len(g) == 1 {
		m := g[0]
		if m.Last().IsZero() {
			m.LastActivity = ""
		}
		m.Sources = []AgentEvidence{m.Source}
		m.ID = AgentID(m)
		return m
	}
	sort.SliceStable(g, func(i, j int) bool { return g[i].Source.priority() > g[j].Source.priority() })
	var m Agent
	m.State = AgentUnknown
	stateSet := false
	var mLast time.Time
	for _, a := range g {
		if m.Harness == "" {
			m.Harness = a.Harness
		}
		if m.PID == 0 {
			m.PID = a.PID
		}
		if m.SessionID == "" {
			m.SessionID = a.SessionID
		}
		if m.Repo == "" {
			m.Repo = a.Repo
		}
		if m.Branch == "" {
			m.Branch = a.Branch
		}
		if m.Worktree == "" {
			m.Worktree = a.Worktree
		}
		if m.Cwd == "" {
			m.Cwd = a.Cwd
		}
		if m.Model == "" {
			m.Model = a.Model
		}
		if m.Task == "" {
			m.Task = a.Task
		}
		if m.Name == "" {
			m.Name = a.Name
		}
		if !stateSet && a.State != AgentUnknown {
			m.State, m.Source, m.WaitingFor, stateSet = a.State, a.Source, a.WaitingFor, true
		}
		if t := a.Last(); t.After(mLast) {
			mLast = t
			m.LastActivity = a.LastActivity
		}
		if m.Tokens == nil {
			m.Tokens = a.Tokens
		}
		if m.CostUSD == nil {
			m.CostUSD = a.CostUSD
		}
		if m.ContextPct == nil {
			m.ContextPct = a.ContextPct
		}
		if m.ContextTokens == nil {
			m.ContextTokens = a.ContextTokens
		}
		if m.ContextWindow == nil {
			m.ContextWindow = a.ContextWindow
		}
		if len(m.TurnTokens) == 0 {
			m.TurnTokens = a.TurnTokens
		}
		if m.Git == nil {
			m.Git = a.Git
		}
		if m.Term == nil {
			m.Term = a.Term
		}
		if len(m.Ports) == 0 {
			m.Ports = a.Ports
		}
		if len(m.Children) == 0 {
			m.Children = a.Children
		}
		if len(m.Subs) == 0 {
			m.Subs = a.Subs
		}
		if len(m.Background) == 0 {
			m.Background = a.Background
		}
		if m.OuterSession == "" {
			m.OuterSession = a.OuterSession
		}
		m.Sources = appendEvidence(m.Sources, a.Source)
	}
	if !stateSet {
		m.Source = g[0].Source
	}
	m.ID = AgentID(m)
	return m
}

func appendEvidence(l []AgentEvidence, e AgentEvidence) []AgentEvidence {
	for _, x := range l {
		if x == e {
			return l
		}
	}
	return append(l, e)
}

// SortAgents orders by what needs a person first, then the most recent, then id.
func SortAgents(l []Agent) {
	if len(l) <= 1 {
		return
	}
	type sortKey struct {
		agent Agent
		rank  int
		last  time.Time
	}
	ks := make([]sortKey, len(l))
	for i := range l {
		ks[i] = sortKey{agent: l[i], rank: l[i].State.rank(), last: l[i].Last()}
	}
	sort.SliceStable(ks, func(i, j int) bool {
		if ks[i].rank != ks[j].rank {
			return ks[i].rank < ks[j].rank
		}
		if !ks[i].last.Equal(ks[j].last) {
			return ks[i].last.After(ks[j].last)
		}
		return ks[i].agent.ID < ks[j].agent.ID
	})
	for i := range ks {
		l[i] = ks[i].agent
	}
}

// AgentFilter narrows the list. Empty fields match everything; Query matches the task, repo,
// branch, harness name and id (every word, case-insensitive).
type AgentFilter struct {
	Harness string
	State   AgentState
	Repo    string
	Query   string
}

func queryWords(q string) []string {
	if q == "" {
		return nil
	}
	return strings.Fields(strings.ToLower(q))
}

func (f AgentFilter) matchWithWords(a Agent, words []string) bool {
	if f.Harness != "" && !strings.EqualFold(f.Harness, a.Harness) && !strings.EqualFold(f.Harness, a.Title()) {
		return false
	}
	if f.State != "" && f.State != a.State {
		return false
	}
	if f.Repo != "" && !strings.EqualFold(f.Repo, a.Repo) {
		return false
	}
	if len(words) == 0 {
		return true
	}
	var b strings.Builder
	title := a.Title()
	b.Grow(len(a.ID) + len(title) + len(a.Harness) + len(a.Repo) + len(a.Branch) + len(a.Task) + len(a.Model) + len(a.Cwd) + 7)
	b.WriteString(a.ID)
	b.WriteByte(' ')
	b.WriteString(title)
	b.WriteByte(' ')
	b.WriteString(a.Harness)
	b.WriteByte(' ')
	b.WriteString(a.Repo)
	b.WriteByte(' ')
	b.WriteString(a.Branch)
	b.WriteByte(' ')
	b.WriteString(a.Task)
	b.WriteByte(' ')
	b.WriteString(a.Model)
	b.WriteByte(' ')
	b.WriteString(a.Cwd)
	hay := strings.ToLower(b.String())
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// Match reports whether a passes the filter.
func (f AgentFilter) Match(a Agent) bool {
	return f.matchWithWords(a, queryWords(f.Query))
}

// FilterAgents returns the agents that pass f, in order.
func FilterAgents(l []Agent, f AgentFilter) []Agent {
	words := queryWords(f.Query)
	out := make([]Agent, 0, len(l))
	for _, a := range l {
		if f.matchWithWords(a, words) {
			out = append(out, a)
		}
	}
	return out
}

// Filtered is the report with only the agents that pass f. Its summary counts the rows shown and says how many
// the filter hid, so a headline never describes the whole fleet above fewer rows. A summary that is not the
// agents' own (not connected, degraded) is left as it is.
func (r AgentsReport) Filtered(f AgentFilter) AgentsReport {
	total, was := len(r.Agents), r.Summarize()
	r.Agents = FilterAgents(r.Agents, f)
	if len(r.Agents) != total && r.Summary == was {
		r.Summary = fmt.Sprintf("%s (of %d)", r.Summarize(), total)
	}
	return r
}

// Counts is the number of agents per state.
func (r AgentsReport) Counts() map[AgentState]int {
	m := map[AgentState]int{}
	for _, a := range r.Agents {
		m[a.State]++
	}
	return m
}

// Summarize is the one-line summary shown in the overview.
func (r AgentsReport) Summarize() string {
	c := r.Counts()
	return fmt.Sprintf("%d agents: %d running, %d waiting, %d idle", len(r.Agents), c[AgentRunning], c[AgentWaiting], c[AgentIdle])
}

// Line is the one-line description every front-end shows.
func (a Agent) Line() string {
	s := fmt.Sprintf("%s  %s  %s", a.Title(), a.State, orDash(a.Repo))
	if a.Branch != "" {
		s += "@" + a.Branch
	}
	if a.Task != "" {
		s += "  " + a.Task
	}
	return s
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// AgentFeedDeadline bounds each feed of one read, so a slow one costs its own answer and no more.
var AgentFeedDeadline = 10 * time.Second

// ReadAgents merges every ready feed into one report. Feeds run side by side. A feed that fails
// or answers something unreadable becomes a note (what it did return still counts). With no feed
// at all the domain is not connected.
func ReadAgents(ctx context.Context, entries []Entry) AgentsReport {
	type answer struct {
		name  string
		list  []Agent
		extra AgentsExtra
		err   error
	}
	var chans []chan answer
	var names []string
	deadline := AgentFeedDeadline // read once, here: a feed that hangs outlives this call
	for _, e := range entries {
		f, ok := e.Module.(AgentFeed)
		if !ok || e.Detection.State != Ready {
			continue
		}
		ch := make(chan answer, 1)
		chans, names = append(chans, ch), append(names, e.Module.Name())
		go func() {
			fctx, cancel := context.WithTimeout(ctx, deadline)
			defer cancel()
			a := answer{name: e.Module.Name()}
			if perr := Recovered(func() { a.list, a.extra, a.err = f.Agents(fctx) }); perr != nil {
				a = answer{name: a.name, err: fmt.Errorf("%s: %w", a.name, perr)}
			}
			ch <- a
		}()
	}
	var r AgentsReport
	if len(chans) == 0 {
		r.Header = notConnected(DomainAgents, "")
		r.Agents = []Agent{}
		return r
	}
	var lists [][]Agent
	giveUp := time.Now().Add(deadline + 2*time.Second) // one limit for all: they run side by side
	timer := time.NewTimer(time.Until(giveUp))
	defer timer.Stop()
	timedOut := false
	for i, ch := range chans {
		var a answer
		if timedOut {
			select {
			case a = <-ch:
			default:
				a = answer{name: names[i], err: fmt.Errorf("%s: timed out", names[i])}
			}
		} else {
			select {
			case a = <-ch:
			case <-timer.C: // a feed that ignores its deadline
				timedOut = true
				select {
				case a = <-ch: // it had answered while an earlier one was waited for
				default:
					a = answer{name: names[i], err: fmt.Errorf("%s: timed out", names[i])}
				}
			}
		}
		if a.err != nil {
			r.Notes = append(r.Notes, CleanAgentText(a.err.Error(), 200))
		}
		lists = append(lists, a.list)
		x := CleanExtra(a.extra)
		r.RateLimits = append(r.RateLimits, x.RateLimits...)
		r.OrphanPorts = append(r.OrphanPorts, x.OrphanPorts...)
		if r.TokenRate == nil {
			r.TokenRate = x.TokenRate
		}
		if r.Host == nil {
			r.Host = x.Host
		}
	}
	r.RateLimits = mergeRateLimits(r.RateLimits)
	r.Agents = MergeAgents(lists...)
	r.Header = finish(DomainAgents, Header{Source: SourceLive}, nil)
	r.Header.Summary = r.Summarize()
	return r
}
