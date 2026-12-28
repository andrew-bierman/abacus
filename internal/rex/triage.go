package rex

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The rex-status plugin (https://github.com/andrew-bierman/rex-status) registers the optional
// rex_status_triage action on Rex 1.0.1+ (API revision 31). It sorts panes into needs_you,
// working and quiet, resolves worktrees to their repo, and reports what changed while the user was
// away. Everything here is best-effort: a missing binary, server, or action is simply no triage.

const (
	triageMaxPanes     = 512
	triageMaxOption    = 64
	triageMaxTasks     = 64
	triageMaxDeltaList = 1024
	maxSessionID       = 128
	maxBlockID         = 128
	maxRepoLabel       = 128
	maxBranchLabel     = 128
	maxPaneState       = 32
	maxPaneReason      = 64
	maxPaneHarness     = 32
	maxPaneAsk         = 2048
	maxPaneQuestion    = 1024
	maxPaneOptionLabel = 256
	maxPaneOptionWhat  = 512
	maxPaneOptionMore  = 512
	maxPaneTask        = 256
	maxPaneReset       = 64
	maxPaneUpdatedAt   = 64
	maxAwayText        = 256
	maxAwayFor         = 32
	maxDeltaSince      = 64
	maxHealthList      = 64
	maxHealthItem      = 128
)

// TriageState is whether the optional rex-status triage action answered for this host.
type TriageState string

const (
	TriageAvailable   TriageState = "available"
	TriageUnavailable TriageState = "unavailable"
)

// TriageResult is what Module.Triage returns. It never carries an error that should fail the
// cockpit: Unavailable explains in a line why there is no snapshot, and Snapshot is nil then.
type TriageResult struct {
	State    TriageState     `json:"state"`
	Note     string          `json:"note,omitempty"`
	Snapshot *TriageSnapshot `json:"snapshot,omitempty"`
}

// TriageSnapshot is the rex_status_triage JSON shape as returned by both the Rex Lua action and
// bin/rex-pigeon-status --triage --format json.
type TriageSnapshot struct {
	ObservedAt int64            `json:"observed_at"`
	Counts     TriageCounts     `json:"counts"`
	AwayNote   *TriageAwayNote  `json:"away_note,omitempty"`
	Delta      *TriageAwayDelta `json:"delta,omitempty"`
	Health     *TriageHealth    `json:"health,omitempty"`
	Panes      []TriagePane     `json:"panes"`
}

// TriageCounts are the three bucket totals (the sum covers every pane).
type TriageCounts struct {
	NeedsYou int `json:"needs_you"`
	Working  int `json:"working"`
	Quiet    int `json:"quiet"`
	Total    int `json:"total"`
}

// TriageAwayNote is rex-status's summary of what finished or needs the user after an away gap.
type TriageAwayNote struct {
	Text          string `json:"text,omitempty"`
	AwayFor       string `json:"away_for,omitempty"`
	ElapsedS      int64  `json:"elapsed_s,omitempty"`
	FinishedCount int    `json:"finished_count,omitempty"`
	NeedsYouCount int    `json:"needs_you_count,omitempty"`
}

// TriageAwayDelta is the pane-level change since the previous gathered snapshot.
type TriageAwayDelta struct {
	Since         string            `json:"since,omitempty"`
	ElapsedS      int64             `json:"elapsed_s,omitempty"`
	FinishedCount int               `json:"finished_count,omitempty"`
	NeedsYouCount int               `json:"needs_you_count,omitempty"`
	Finished      []TriageDeltaPane `json:"finished"`
	NeedsYou      []TriageDeltaPane `json:"needs_you"`
}

// TriageDeltaPane is one pane that finished or needs attention in the away delta.
type TriageDeltaPane struct {
	SessionID string `json:"session_id"`
	BlockID   string `json:"block_id"`
	Harness   string `json:"harness,omitempty"`
	Repo      string `json:"repo,omitempty"`
	Branch    string `json:"branch,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// TriageHealth is the optional health summary from rex-pigeon-status.
type TriageHealth struct {
	BoardStarved     bool     `json:"board_starved,omitempty"`
	StarvedRepos     []string `json:"starved_repos,omitempty"`
	PluginsUnhealthy bool     `json:"plugins_unhealthy,omitempty"`
	FailingPlugins   []string `json:"failing_plugins,omitempty"`
}

// TriagePane is one interactive pane after rex-status cleanup. Unknown fields are ignored so a
// newer plugin stays readable.
type TriagePane struct {
	SessionID       string        `json:"session_id"`
	SessionLabel    string        `json:"session_label,omitempty"`
	BlockID         string        `json:"block_id"`
	BlockLabel      string        `json:"block_label,omitempty"`
	Title           string        `json:"title,omitempty"`
	Harness         string        `json:"harness,omitempty"`
	Repo            string        `json:"repo,omitempty"`
	RepoSlug        string        `json:"repo_slug,omitempty"`
	Branch          string        `json:"branch,omitempty"`
	Bucket          string        `json:"bucket,omitempty"`
	Reason          string        `json:"reason,omitempty"`
	AskReason       string        `json:"ask_reason,omitempty"`
	Ask             string        `json:"ask,omitempty"`
	Kind            string        `json:"kind,omitempty"`
	PID             int           `json:"pid,omitempty"`
	Choice          *TriageChoice `json:"choice,omitempty"`
	BackgroundTasks []string      `json:"background_tasks,omitempty"`
	IsWorktree      bool          `json:"is_worktree,omitempty"`
	ResetAt         string        `json:"reset_at,omitempty"`
	UpdatedAt       string        `json:"updated_at,omitempty"`
	UpdatedEpoch    int64         `json:"updated_epoch,omitempty"`
	State           string        `json:"state,omitempty"`
	Other           bool          `json:"other,omitempty"`
	CanReply        bool          `json:"can_reply,omitempty"`
	CanChoose       bool          `json:"can_choose,omitempty"`
	// Cwd is a path a future action version might send instead of a resolved repo. It is used for
	// worktree resolution and not repeated in normalized output.
	Cwd string `json:"-"`
}

// UnmarshalJSON accepts an optional cwd from a newer action (it is not emitted again) so a pane
// whose repo is still a worktree path can be resolved.
func (p *TriagePane) UnmarshalJSON(data []byte) error {
	type paneAlias TriagePane
	aux := struct {
		*paneAlias
		Cwd string `json:"cwd"`
	}{paneAlias: (*paneAlias)(p)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	p.Cwd = aux.Cwd
	return nil
}

// TriageChoice is a multiple-choice prompt rex-status found on a blocked pane.
type TriageChoice struct {
	Question   string               `json:"question,omitempty"`
	Options    []TriageChoiceOption `json:"options,omitempty"`
	More       []string             `json:"more,omitempty"`
	At         string               `json:"at,omitempty"`
	PromptHash string               `json:"prompt_hash,omitempty"`
}

// TriageChoiceOption is one option of a TriageChoice.
type TriageChoiceOption struct {
	N        int    `json:"n"`
	Label    string `json:"label,omitempty"`
	What     string `json:"what,omitempty"`
	Selected bool   `json:"selected,omitempty"`
}

// TriageBuckets splits a snapshot's panes into the three attention buckets, always non-nil.
type TriageBuckets struct {
	NeedsYou []TriagePane
	Working  []TriagePane
	Quiet    []TriagePane
}

// WorktreeInfo is the repo, branch and worktree flag resolved for a pane's directory.
type WorktreeInfo struct {
	Repo       string
	Branch     string
	IsWorktree bool
}

// Triage asks the optional rex-status action for this host's triage snapshot. It never returns a
// fatal error: absence of rex, a server, the action, or malformed output is Unavailable.
func (m *Module) Triage(ctx context.Context) TriageResult {
	f, why := m.Find("rex", m.o.Bin, m.o.LookPath)
	if why != "" {
		return TriageResult{State: TriageUnavailable, Note: "Rex is not installed here (optional)"}
	}
	bin := f.Bin
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := m.o.TriageTimeout
	if timeout <= 0 {
		timeout = triageTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	argv := append([]string{bin}, triageArgv()...)
	out, stderr, exit, err := m.run.RunSplit(runCtx, bin, argv[1:]...)
	if err != nil {
		if runCtx.Err() != nil {
			return TriageResult{State: TriageUnavailable, Note: "rex-status triage timed out"}
		}
		return TriageResult{State: TriageUnavailable, Note: "rex-status triage " + runFailure(err)}
	}
	if exit != 0 {
		if exit == exitNoServer {
			return TriageResult{State: TriageUnavailable, Note: "No Rex server is running for triage"}
		}
		if exit == exitAmbiguous {
			return TriageResult{State: TriageUnavailable, Note: "Rex could not choose a server for triage"}
		}
		lower := strings.ToLower(string(out) + "\n" + string(stderr))
		switch {
		case strings.Contains(lower, "no action named") && strings.Contains(lower, "rex_status_triage"),
			strings.Contains(lower, "unknown action") && strings.Contains(lower, "rex_status_triage"),
			strings.Contains(lower, "rex_status_triage") && strings.Contains(lower, "not found"):
			return TriageResult{State: TriageUnavailable, Note: "rex-status triage action is not installed (optional)"}
		case strings.Contains(lower, "unknown command") || strings.Contains(lower, "unrecognized subcommand") || strings.Contains(lower, "usage: rex do"):
			return TriageResult{State: TriageUnavailable, Note: "this Rex version does not support rex do (triage needs Rex 1.0.1+)"}
		default:
			return TriageResult{State: TriageUnavailable, Note: "rex-status triage is not available"}
		}
	}
	snap, ok := ParseTriage(out)
	if !ok {
		return TriageResult{State: TriageUnavailable, Note: "rex-status triage returned an unrecognized report"}
	}
	return TriageResult{State: TriageAvailable, Snapshot: &snap}
}

// ParseTriage decodes and normalizes one rex_status_triage JSON document. It accepts the Lua
// action's numeric observed_at and the Python tool's ISO string, tolerates unknown extra fields,
// and returns false unless the document has a panes array.
func ParseTriage(data []byte) (TriageSnapshot, bool) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil || top == nil {
		return TriageSnapshot{}, false
	}
	if _, ok := top["panes"]; !ok {
		return TriageSnapshot{}, false
	}
	var snap TriageSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return TriageSnapshot{}, false
	}
	snap.Normalize()
	return snap, true
}

// UnmarshalJSON accepts observed_at as either a Unix epoch number (Lua action) or an RFC 3339
// string (rex-pigeon-status). A missing or unreadable value becomes 0.
func (s *TriageSnapshot) UnmarshalJSON(data []byte) error {
	type plain TriageSnapshot
	aux := struct {
		*plain
		ObservedAt json.RawMessage `json:"observed_at"`
	}{plain: (*plain)(s)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	s.ObservedAt = parseTimestamp(aux.ObservedAt)
	return nil
}

func parseTimestamp(raw json.RawMessage) int64 {
	b := strings.TrimSpace(string(raw))
	if b == "" || b == "null" {
		return 0
	}
	if strings.HasPrefix(b, `"`) {
		var str string
		if json.Unmarshal(raw, &str) == nil {
			return parseISOTimestamp(str)
		}
		return 0
	}
	return parseNumericTimestamp(b)
}

func parseISOTimestamp(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.Unix()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Unix()
	}
	if t, err := time.Parse("2006-01-02T15:04:05", s); err == nil {
		return t.UTC().Unix()
	}
	return parseNumericTimestamp(s)
}

func parseNumericTimestamp(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f <= 0 || f > 1e15 {
		return 0
	}
	if f > 1e12 { // milliseconds from a client; normalize to seconds
		f /= 1000
	}
	return int64(f)
}

// Buckets returns the snapshot's panes grouped into needs_you, working and quiet.
func (s *TriageSnapshot) Buckets() TriageBuckets {
	b := TriageBuckets{NeedsYou: []TriagePane{}, Working: []TriagePane{}, Quiet: []TriagePane{}}
	if s == nil {
		return b
	}
	for _, p := range s.Panes {
		switch p.Bucket {
		case string(BucketNeedsYou):
			b.NeedsYou = append(b.NeedsYou, p)
		case string(BucketWorking):
			b.Working = append(b.Working, p)
		case string(BucketQuiet):
			b.Quiet = append(b.Quiet, p)
		}
	}
	return b
}

// Bucket is the canonical triage bucket name.
type Bucket string

const (
	BucketNeedsYou Bucket = "needs_you"
	BucketWorking  Bucket = "working"
	BucketQuiet    Bucket = "quiet"
)

// bucketRank is rex-status's BUCKET_ORDER: needs_you first, then working, then quiet.
var bucketRank = map[string]int{
	string(BucketNeedsYou): 0,
	string(BucketWorking):  1,
	string(BucketQuiet):    2,
}

func normalizeBucket(raw, state string) string {
	b := strings.ToLower(strings.TrimSpace(raw))
	b = strings.ReplaceAll(b, "-", "_")
	b = strings.ReplaceAll(b, " ", "_")
	switch b {
	case "needs_you", "need_you", "needsyou", "needs":
		return string(BucketNeedsYou)
	case "working", "work", "running":
		return string(BucketWorking)
	case "quiet", "idle", "waiting":
		return string(BucketQuiet)
	case "":
		switch strings.ToLower(strings.TrimSpace(state)) {
		case "working", "busy", "running":
			return string(BucketWorking)
		case "blocked", "limit_hit", "error", "waiting_for_input", "asking":
			return string(BucketNeedsYou)
		default:
			return string(BucketQuiet)
		}
	default:
		return string(BucketQuiet)
	}
}

// NormalizeHarness applies rex-status's HARNESS_ALIASES and returns a stable display name. An
// unknown harness is kept (lowercased, basename only) rather than dropped, so future harnesses show.
func NormalizeHarness(raw string) string {
	s := cleanText(raw, maxPaneHarness+16)
	if s == "" {
		return ""
	}
	first := strings.Fields(s)[0]
	base := strings.ToLower(filepath.Base(first))
	switch base {
	case "claude", "claude-code", "claude_code":
		return "claude-code"
	case "codex", "codex-cli":
		return "codex"
	case "opencode", "open-code":
		return "opencode"
	case "agy", "antigravity":
		return "agy"
	case "pi":
		return "pi"
	}
	return cleanText(base, maxPaneHarness)
}

// Normalize cleans a decoded snapshot in place: safe bounded strings, canonical buckets and
// harnesses, worktree-to-repo resolution, recomputed counts, and BUCKET_ORDER sorting.
func (s *TriageSnapshot) Normalize() {
	if s.ObservedAt < 0 {
		s.ObservedAt = 0
	}
	panes := make([]TriagePane, 0, min(len(s.Panes), triageMaxPanes))
	for _, p := range s.Panes {
		if len(panes) >= triageMaxPanes {
			break
		}
		np, ok := normalizePane(p)
		if !ok {
			continue
		}
		panes = append(panes, np)
	}
	s.Panes = panes
	sort.SliceStable(s.Panes, func(i, j int) bool {
		a, b := s.Panes[i], s.Panes[j]
		ra, rb := bucketRank[a.Bucket], bucketRank[b.Bucket]
		if ra != rb {
			return ra < rb
		}
		if a.Other != b.Other {
			return !a.Other
		}
		if a.UpdatedEpoch != b.UpdatedEpoch {
			return a.UpdatedEpoch > b.UpdatedEpoch
		}
		if a.SessionID != b.SessionID {
			return a.SessionID < b.SessionID
		}
		return a.BlockID < b.BlockID
	})
	b := s.Buckets()
	s.Counts = TriageCounts{NeedsYou: len(b.NeedsYou), Working: len(b.Working), Quiet: len(b.Quiet), Total: len(s.Panes)}
	if s.AwayNote != nil {
		s.AwayNote.Text = cleanText(s.AwayNote.Text, maxAwayText)
		s.AwayNote.AwayFor = cleanText(s.AwayNote.AwayFor, maxAwayFor)
		if s.AwayNote.ElapsedS < 0 {
			s.AwayNote.ElapsedS = 0
		}
		if s.AwayNote.FinishedCount < 0 {
			s.AwayNote.FinishedCount = 0
		}
		if s.AwayNote.NeedsYouCount < 0 {
			s.AwayNote.NeedsYouCount = 0
		}
		if s.AwayNote.Text == "" {
			s.AwayNote.Text = awayText(s.AwayNote.FinishedCount, s.AwayNote.NeedsYouCount)
		}
	}
	if s.Delta != nil {
		s.Delta.Since = cleanText(s.Delta.Since, maxDeltaSince)
		if s.Delta.ElapsedS < 0 {
			s.Delta.ElapsedS = 0
		}
		s.Delta.Finished = normalizeDeltaPanes(s.Delta.Finished)
		s.Delta.NeedsYou = normalizeDeltaPanes(s.Delta.NeedsYou)
		if s.Delta.FinishedCount < 0 {
			s.Delta.FinishedCount = 0
		}
		if s.Delta.NeedsYouCount < 0 {
			s.Delta.NeedsYouCount = 0
		}
	}
	if s.Health != nil {
		s.Health.StarvedRepos = cleanList(s.Health.StarvedRepos, maxHealthList, maxHealthItem)
		s.Health.FailingPlugins = cleanList(s.Health.FailingPlugins, maxHealthList, maxHealthItem)
		if len(s.Health.StarvedRepos) > 0 {
			s.Health.BoardStarved = true
		}
		if len(s.Health.FailingPlugins) > 0 {
			s.Health.PluginsUnhealthy = true
		}
	}
}

func normalizePane(p TriagePane) (TriagePane, bool) {
	p.SessionID = cleanText(p.SessionID, maxSessionID)
	p.BlockID = cleanText(p.BlockID, maxBlockID)
	if p.SessionID == "" || p.BlockID == "" {
		return TriagePane{}, false
	}
	p.SessionLabel = cleanText(p.SessionLabel, maxRepoLabel)
	p.BlockLabel = cleanText(p.BlockLabel, maxRepoLabel)
	p.Title = cleanText(p.Title, maxRepoLabel)
	p.Harness = NormalizeHarness(p.Harness)
	if p.Harness == "" {
		p.Harness = "unknown"
	}
	p.State = cleanText(p.State, maxPaneState)
	p.Reason = cleanText(p.Reason, maxPaneReason)
	p.Bucket = normalizeBucket(p.Bucket, p.State)
	p.AskReason = cleanText(p.AskReason, maxPaneReason)
	p.Ask = cleanText(p.Ask, maxPaneAsk)
	p.Kind = cleanText(p.Kind, maxPaneState)
	if p.PID < 0 {
		p.PID = 0
	}
	p.ResetAt = cleanText(p.ResetAt, maxPaneReset)
	p.UpdatedAt = cleanText(p.UpdatedAt, maxPaneUpdatedAt)
	if p.UpdatedEpoch <= 0 && p.UpdatedAt != "" {
		p.UpdatedEpoch = parseISOTimestamp(p.UpdatedAt)
	}
	if p.UpdatedEpoch < 0 {
		p.UpdatedEpoch = 0
	}
	if p.Choice != nil {
		c := &TriageChoice{
			Question:   cleanText(p.Choice.Question, maxPaneQuestion),
			At:         cleanText(p.Choice.At, maxPaneReset),
			PromptHash: cleanText(p.Choice.PromptHash, 128),
		}
		for i, opt := range p.Choice.Options {
			if i >= triageMaxOption {
				break
			}
			c.Options = append(c.Options, TriageChoiceOption{
				N:        opt.N,
				Label:    cleanText(opt.Label, maxPaneOptionLabel),
				What:     cleanText(opt.What, maxPaneOptionWhat),
				Selected: opt.Selected,
			})
		}
		if len(p.Choice.More) > 0 {
			for i, m := range p.Choice.More {
				if i >= triageMaxOption {
					break
				}
				if cm := cleanText(m, maxPaneOptionMore); cm != "" {
					c.More = append(c.More, cm)
				}
			}
		}
		if c.Question != "" || len(c.Options) > 0 || len(c.More) > 0 || c.At != "" || c.PromptHash != "" {
			p.Choice = c
		} else {
			p.Choice = nil
		}
	}
	if len(p.BackgroundTasks) > 0 {
		tasks := make([]string, 0, min(len(p.BackgroundTasks), triageMaxTasks))
		for _, t := range p.BackgroundTasks {
			if len(tasks) >= triageMaxTasks {
				break
			}
			if ct := cleanText(t, maxPaneTask); ct != "" {
				tasks = append(tasks, ct)
			}
		}
		p.BackgroundTasks = tasks
	}
	p.Repo = cleanText(p.Repo, maxRepoLabel)
	p.RepoSlug = cleanText(p.RepoSlug, maxRepoLabel)
	p.Branch = cleanText(p.Branch, maxBranchLabel)
	p.Cwd = strings.TrimSpace(p.Cwd)
	info := WorktreeInfo{}
	fromPath := false
	if p.Cwd != "" {
		info = ResolveWorktree(p.Cwd)
		fromPath = true
	} else if looksLikeWorktreePath(p.Repo) {
		info = ResolveWorktree(p.Repo)
		fromPath = true
	}
	if fromPath {
		if info.Repo != "" {
			p.Repo = cleanText(info.Repo, maxRepoLabel)
		}
		if info.Branch != "" || info.IsWorktree {
			if info.Branch != "" {
				p.Branch = cleanText(info.Branch, maxBranchLabel)
			}
		}
		if info.IsWorktree {
			p.IsWorktree = true
		}
	}
	if p.Repo == "" && p.RepoSlug != "" {
		p.Repo = repoFromSlug(p.RepoSlug)
	}
	p.Cwd = ""
	return p, true
}

func looksLikeWorktreePath(repo string) bool {
	s := strings.TrimSpace(repo)
	if s == "" {
		return false
	}
	if strings.Contains(s, ".worktrees/") || strings.Contains(s, ".worktrees"+string(filepath.Separator)) {
		return true
	}
	if filepath.IsAbs(s) && strings.Contains(s, "/") {
		return true
	}
	return false
}

// repoFromSlug turns an owner/repo slug (or a plain repo name) into the repo label rex-status uses.
func repoFromSlug(slug string) string {
	s := strings.Trim(strings.TrimSpace(slug), "/")
	if s == "" {
		return ""
	}
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.LastIndex(s, ":"); i >= 0 {
		s = s[i+1:]
	}
	return cleanText(s, maxRepoLabel)
}

func normalizeDeltaPanes(in []TriageDeltaPane) []TriageDeltaPane {
	out := make([]TriageDeltaPane, 0, min(len(in), triageMaxDeltaList))
	for _, d := range in {
		if len(out) >= triageMaxDeltaList {
			break
		}
		d.SessionID = cleanText(d.SessionID, maxSessionID)
		d.BlockID = cleanText(d.BlockID, maxBlockID)
		if d.SessionID == "" && d.BlockID == "" {
			continue
		}
		d.Harness = NormalizeHarness(d.Harness)
		d.Repo = cleanText(d.Repo, maxRepoLabel)
		d.Branch = cleanText(d.Branch, maxBranchLabel)
		d.Reason = cleanText(d.Reason, maxPaneReason)
		out = append(out, d)
	}
	return out
}

func awayText(finished, needs int) string {
	var parts []string
	if needs > 0 {
		parts = append(parts, plural(needs, "needs you")) // "1 needs you", "2 needs you"
	}
	if finished > 0 {
		parts = append(parts, strconv.Itoa(finished)+" finished")
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, ", ")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word
}

func cleanList(in []string, maxItems, maxRunes int) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(in), maxItems))
	for _, s := range in {
		if len(out) >= maxItems {
			break
		}
		if c := cleanText(s, maxRunes); c != "" {
			out = append(out, c)
		}
	}
	return out
}

// cleanText sanitizes control and bidi characters, trims, and bounds the string on a rune
// boundary so foreign pane text can never smuggle terminal escapes into the cockpit.
func cleanText(s string, maxRunes int) string {
	s = strings.TrimSpace(core.Sanitize(s))
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return core.ClipRunes(s, maxRunes)
}

var worktreePathRE = regexp.MustCompile(`(?:^|/)([^/]+)\.worktrees/([^/]+)`)

// ResolveWorktree mirrors rex-status's resolve_worktree: it recognizes <repo>.worktrees/<branch>
// paths and walks up to the nearest .git entry, reading HEAD and commondir for real git worktrees.
func ResolveWorktree(cwd string) WorktreeInfo {
	s := strings.TrimSpace(cwd)
	if s == "" {
		return WorktreeInfo{}
	}
	s = strings.TrimRight(s, `/\`)
	if s == "" {
		return WorktreeInfo{}
	}
	slashed := filepath.ToSlash(s)
	var pathRepo, pathBranch string
	pathWt := false
	if m := worktreePathRE.FindStringSubmatch(slashed); len(m) == 3 {
		pathRepo, pathBranch, pathWt = m[1], m[2], true
	}
	var gitRepo, gitBranch string
	headKnown := false
	gitWt := false
	cur := filepath.Clean(s)
	for depth := 0; depth < 64; depth++ {
		dotgit := filepath.Join(cur, ".git")
		var gitDir string
		if info, err := os.Stat(dotgit); err == nil {
			if info.IsDir() {
				gitDir = dotgit
			} else if b, err := os.ReadFile(dotgit); err == nil {
				first := firstLine(string(b))
				if strings.HasPrefix(strings.ToLower(first), "gitdir:") {
					rel := strings.TrimSpace(first[len("gitdir:"):])
					if rel != "" {
						if !filepath.IsAbs(rel) {
							rel = filepath.Join(cur, rel)
						}
						gitDir = filepath.Clean(rel)
					}
				}
			}
		}
		if gitDir != "" {
			if b, err := os.ReadFile(filepath.Join(gitDir, "HEAD")); err == nil {
				headKnown = true
				head := firstLine(string(b))
				if strings.HasPrefix(head, "ref:") {
					ref := strings.TrimSpace(strings.TrimPrefix(head, "ref:"))
					if strings.HasPrefix(ref, "refs/heads/") {
						gitBranch = strings.TrimPrefix(ref, "refs/heads/")
					}
				}
			}
			if b, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
				gitWt = true
				rel := strings.TrimSpace(firstLine(string(b)))
				if rel != "" {
					if !filepath.IsAbs(rel) {
						rel = filepath.Join(gitDir, rel)
					}
					common := filepath.Clean(rel)
					base := filepath.Base(common)
					if strings.HasPrefix(base, ".") {
						gitRepo = filepath.Base(filepath.Dir(common))
					} else {
						gitRepo = strings.TrimSuffix(base, ".git")
					}
				}
			}
			if gitRepo == "" {
				gitRepo = filepath.Base(cur)
			}
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	if gitRepo != "" || headKnown {
		branch := gitBranch
		return WorktreeInfo{Repo: gitRepo, Branch: branch, IsWorktree: gitWt}
	}
	// No .git entry was found, so fall back to rex-status's <repo>.worktrees/<branch> convention.
	repo := pathRepo
	if repo == "" {
		repo = filepath.Base(s)
	}
	return WorktreeInfo{Repo: repo, Branch: pathBranch, IsWorktree: pathWt}
}

func firstLine(s string) string {
	s = strings.TrimRight(s, "\r\n")
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}
