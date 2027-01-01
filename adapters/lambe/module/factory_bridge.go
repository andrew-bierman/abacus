package lambe

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Factory bridge: a pure, deterministic projection of a supervisor View into
// core.FactoryInput / core.FactorySnapshot, plus the anomaly, step-progress and
// transition views the Factory tab's Needs You rail needs. No I/O, no mutation
// of the input View; every string passes through core.Sanitize.

// FactoryDefaultStallAfter is the run-staleness threshold when the daemon
// reports no stall_after_seconds (Lambe's own default).
const FactoryDefaultStallAfter = 5 * time.Minute

// FactoryStaleHeartbeatFloor is the least daemon tick age reported as a stale
// heartbeat; mirrors the healthNotes bound (six stall intervals, never under
// 30m) so a healthy slow cycle is not flagged.
const FactoryStaleHeartbeatFloor = 30 * time.Minute

// FactoryCrashLoopFailures is how many failures of one issue (in history, or
// attempts on a live run) make it a crash loop rather than a bad run.
const FactoryCrashLoopFailures = 3

// AnomalySeverity ranks a FactoryAnomaly for the Needs You rail.
type AnomalySeverity string

const (
	SeverityInfo     AnomalySeverity = "info"
	SeverityWarn     AnomalySeverity = "warn"
	SeverityHigh     AnomalySeverity = "high"
	SeverityCritical AnomalySeverity = "critical"
)

// FactoryAnomaly is one Needs-You finding: what is wrong, how bad, why, how
// long it has been so, and what a person can do about it.
type FactoryAnomaly struct {
	Kind     string          `json:"kind"` // stale_heartbeat, stale_run, crash_loop, needs_human, failed_run, blocked_queue
	Code     string          `json:"code"` // stable reason code, e.g. human_gate
	Severity AnomalySeverity `json:"severity"`
	Issue    string          `json:"issue,omitempty"`
	Host     string          `json:"host,omitempty"`
	Reason   string          `json:"reason"`
	Detail   string          `json:"detail,omitempty"`
	Since    string          `json:"since,omitempty"`
	Duration string          `json:"duration,omitempty"`
	Hint     string          `json:"hint,omitempty"`
}

// FactoryStep is one run's progress summary: where it is, not its raw wire row.
type FactoryStep struct {
	Issue    string `json:"issue"`
	Host     string `json:"host,omitempty"`
	State    string `json:"state"`
	Phase    string `json:"phase,omitempty"`
	Workflow string `json:"workflow,omitempty"`
	Attempt  int    `json:"attempt,omitempty"`
	Stalled  bool   `json:"stalled,omitempty"`
	Age      string `json:"age,omitempty"` // human duration of last event/activity, "" when unknown
}

// FactoryTransition is one lifecycle move of a card: queued -> running ->
// needs_input/blocked -> succeeded/failed.
type FactoryTransition struct {
	Issue  string `json:"issue"`
	Host   string `json:"host,omitempty"`
	From   string `json:"from"`
	To     string `json:"to"`
	At     string `json:"at,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// FactoryBridgeResult is the whole bridge output for one View.
type FactoryBridgeResult struct {
	Input       core.FactoryInput
	Snapshot    core.FactorySnapshot
	Anomalies   []FactoryAnomaly
	Steps       []FactoryStep
	Transitions []FactoryTransition
}

// FactoryInputFromView builds the core.FactoryInput for a View: the queues
// report plus the age/actor/since/blocker maps BuildFactorySnapshot reads.
// A zero now leaves durations to the daemon's own last_event_age strings.
func FactoryInputFromView(v View, now time.Time) core.FactoryInput {
	in := core.FactoryInput{Queues: QueuesReportOf(v, false), Now: now, Unread: unread(v), LocalNames: v.LocalNames}
	if len(v.Snapshot.Runs) > 0 {
		in.RunAge = make(map[string]string, len(v.Snapshot.Runs))
		in.RunActor = make(map[string]string, len(v.Snapshot.Runs))
		for _, r := range v.Snapshot.Runs {
			id := clean(r.Issue)
			if id == "" {
				continue
			}
			if age := runAge(r, now); age != "" {
				// BuildFactorySnapshot looks these maps up by the raw issue id
				// from QueuesReportOf, so key by both raw and cleaned forms.
				in.RunAge[r.Issue] = age
				in.RunAge[id] = age
			}
			if a := clean(r.Actor); a != "" {
				in.RunActor[r.Issue] = a
				in.RunActor[id] = a
			}
		}
	}
	if len(v.Snapshot.NeedsHuman) > 0 {
		in.AttentionSince = make(map[string]string, len(v.Snapshot.NeedsHuman))
		for _, nh := range v.Snapshot.NeedsHuman {
			if id, since := clean(nh.Issue), clean(nh.Since); id != "" && since != "" {
				in.AttentionSince[nh.Issue] = since
				in.AttentionSince[id] = since
			}
		}
	}
	if len(v.Queue.Rows) > 0 {
		in.QueueBlockers = make(map[string][]string, len(v.Queue.Rows))
		for _, row := range v.Queue.Rows {
			if len(row.Blockers) == 0 {
				continue
			}
			ids := make([]string, 0, len(row.Blockers))
			for _, b := range row.Blockers {
				if id := clean(b.ID); id != "" {
					ids = append(ids, id)
				}
			}
			if id := clean(row.ID); id != "" && len(ids) > 0 {
				in.QueueBlockers[row.ID] = ids
				in.QueueBlockers[id] = ids
			}
		}
	}
	return in
}

// FactoryInput reads every daemon and host the module knows, for the factory view: the Queues
// report plus ages, actors and blockers (core.FactoryInputReader).
func (m *Module) FactoryInput(ctx context.Context, now time.Time) (core.FactoryInput, error) {
	v, err := m.ReadFleet(ctx)
	if errors.Is(err, ErrNoDaemon) {
		if why := m.trackerFailed(ctx); why != nil {
			return core.FactoryInput{}, why
		}
		return core.FactoryInput{}, &core.NotConnectedError{Reason: NoDaemonReason, HowToConnect: m.StartHint()}
	}
	if err != nil {
		return core.FactoryInput{}, errors.New(core.Sanitize(err.Error()))
	}
	return FactoryInputFromView(v, now), nil
}

// BuildFactoryBridge projects v into a FactorySnapshot and the anomaly, step
// and transition views. Deterministic: identical input gives identical output.
func BuildFactoryBridge(v View, now time.Time) FactoryBridgeResult {
	in := FactoryInputFromView(v, now)
	res := FactoryBridgeResult{Input: in, Snapshot: core.BuildFactorySnapshot(in)}
	stall := stallThreshold(v.Snapshot.StallAfterSeconds)
	seen := map[string]bool{} // "kind\x00host\x00issue" dedupes run vs history crash loops
	add := func(a FactoryAnomaly) {
		if a.Issue != "" {
			k := a.Kind + "\x00" + a.Host + "\x00" + a.Issue
			if seen[k] {
				return
			}
			seen[k] = true
		}
		res.Anomalies = append(res.Anomalies, a)
	}

	if at, err := time.Parse(time.RFC3339, clean(v.Snapshot.TickAt)); err == nil && !now.IsZero() {
		if age := now.Sub(at); age > heartbeatThreshold(v.Snapshot.StallAfterSeconds) {
			add(FactoryAnomaly{Kind: "stale_heartbeat", Code: "daemon_tick_stale", Severity: SeverityHigh,
				Host: hostOf(v.Snapshot.Daemon.Machine, core.Origin{}), Reason: "supervisor loop heartbeat is stale",
				Detail: "last tick " + ageString(age), Since: clean(v.Snapshot.TickAt), Duration: ageString(age),
				Hint: "check the supervisor loop; restart the daemon if it has wedged"})
		}
	}

	for _, r := range v.Snapshot.Runs {
		issue, host := clean(r.Issue), hostOf(r.Machine, r.Origin)
		if issue == "" {
			continue
		}
		state := r.RunState()
		age := runAge(r, now)
		res.Steps = append(res.Steps, FactoryStep{Issue: issue, Host: host, State: string(state),
			Phase: clean(r.Phase), Workflow: clean(r.Workflow), Attempt: r.Attempt, Stalled: r.Stalled, Age: age})
		res.Transitions = append(res.Transitions, runTransition(r, host))
		switch {
		case r.Attempt >= FactoryCrashLoopFailures && (r.Stalled || state == core.RunFailed):
			add(FactoryAnomaly{Kind: "crash_loop", Code: "repeated_failures", Severity: SeverityCritical,
				Issue: issue, Host: host, Reason: fmt.Sprintf("crash loop: %d attempts", r.Attempt),
				Detail: clean(r.Phase), Since: clean(r.LastEventAt), Duration: age,
				Hint: "inspect the failing phase before retrying; repeated attempts rarely fix themselves"})
		case r.Stalled:
			add(FactoryAnomaly{Kind: "stale_run", Code: "run_stalled", Severity: SeverityHigh,
				Issue: issue, Host: host, Reason: "run stalled", Detail: clean(r.Phase),
				Since: clean(r.LastEventAt), Duration: age,
				Hint: "check the run's last event; retry or stop it from the Queues tab"})
		case state == core.RunFailed:
			add(FactoryAnomaly{Kind: "failed_run", Code: "run_failed", Severity: SeverityHigh,
				Issue: issue, Host: host, Reason: "run failed", Detail: clean(r.Phase),
				Since: clean(r.LastEventAt), Duration: age, Hint: "retry the run or read its last event"})
		case state == core.RunRunning || state == core.RunPending:
			if ageDur, ok := parseAge(r, now); ok && ageDur > stall {
				add(FactoryAnomaly{Kind: "stale_run", Code: "run_stale", Severity: SeverityWarn,
					Issue: issue, Host: host, Reason: "run has not reported in", Detail: clean(r.Phase),
					Since: clean(r.LastEventAt), Duration: ageString(ageDur),
					Hint: "the run may be wedged; check its last activity"})
			}
		}
	}

	for _, nh := range v.Snapshot.NeedsHuman {
		if issue := clean(nh.Issue); issue != "" {
			add(FactoryAnomaly{Kind: "needs_human", Code: "human_gate", Severity: SeverityHigh,
				Issue: issue, Host: hostOf(nh.Machine, nh.Origin), Reason: clean(nh.Reason),
				Detail: clean(nh.Detail), Since: clean(nh.Since),
				Hint: "a person must decide: approve, answer, or release the gate"})
		}
	}

	for _, row := range v.Queue.Rows {
		if !row.Blocked {
			continue
		}
		ids := make([]string, 0, len(row.Blockers))
		for _, b := range row.Blockers {
			if id := clean(b.ID); id != "" {
				ids = append(ids, id)
			}
		}
		detail := clean(row.Title)
		if len(ids) > 0 {
			detail = "blocked by " + strings.Join(ids, ", ")
		}
		if id := clean(row.ID); id != "" {
			add(FactoryAnomaly{Kind: "blocked_queue", Code: "queue_blocked", Severity: SeverityWarn,
				Issue: id, Host: hostOf(row.Machine, row.Origin), Reason: "blocked", Detail: detail,
				Hint: "clear the blocker(s) before this can start"})
		}
	}

	// Crash loops visible only in history: same issue failed repeatedly.
	type histAgg struct {
		failures    int
		maxAttempt  int
		first, last string
	}
	byIssue := map[string]*histAgg{}
	for _, h := range v.History.Runs {
		if id := clean(h.Issue); id != "" && isFailedOutcome(h) {
			a := byIssue[id]
			if a == nil {
				a = &histAgg{}
				byIssue[id] = a
			}
			a.failures++
			if h.Attempt > a.maxAttempt {
				a.maxAttempt = h.Attempt
			}
			if updated := clean(h.UpdatedAt); updated != "" {
				if a.first == "" || updated < a.first {
					a.first = updated
				}
				if updated > a.last {
					a.last = updated
				}
			}
		}
	}
	// History rows carry no host, so a history crash loop inherits the host
	// of a live run for the same issue: the dedup key (kind, host, issue)
	// then collapses the live and history reports into one anomaly.
	liveHost := make(map[string]string, len(v.Snapshot.Runs))
	for _, r := range v.Snapshot.Runs {
		if id := clean(r.Issue); id != "" {
			if _, ok := liveHost[id]; !ok {
				liveHost[id] = hostOf(r.Machine, r.Origin)
			}
		}
	}
	for id, a := range byIssue {
		if a.failures >= FactoryCrashLoopFailures || a.maxAttempt >= FactoryCrashLoopFailures {
			dur := ageStringFrom(a.first, now)
			if first, ok1 := parseRFC3339(a.first); ok1 {
				if last, ok2 := parseRFC3339(a.last); ok2 && !last.Before(first) {
					dur = ageString(last.Sub(first)) // how long the loop ran, not how long ago it started
				}
			}
			add(FactoryAnomaly{Kind: "crash_loop", Code: "repeated_failures", Severity: SeverityCritical,
				Issue: id, Host: liveHost[id], Reason: fmt.Sprintf("crash loop: %d failed runs in history", a.failures),
				Since: a.first, Duration: dur,
				Hint: "inspect the failing phase before retrying; repeated attempts rarely fix themselves"})
		}
	}

	slices.SortFunc(res.Anomalies, func(a, b FactoryAnomaly) int {
		return cmp.Or(-cmp.Compare(severityRank(a.Severity), severityRank(b.Severity)),
			strings.Compare(a.Host, b.Host), strings.Compare(a.Issue, b.Issue), strings.Compare(a.Code, b.Code))
	})
	slices.SortFunc(res.Steps, func(a, b FactoryStep) int {
		return cmp.Or(strings.Compare(a.Host, b.Host), strings.Compare(a.Issue, b.Issue))
	})
	slices.SortFunc(res.Transitions, func(a, b FactoryTransition) int {
		return cmp.Or(strings.Compare(a.Host, b.Host), strings.Compare(a.Issue, b.Issue), strings.Compare(a.To, b.To))
	})
	return res
}

func clean(s string) string { return strings.TrimSpace(core.Sanitize(s)) }
func hostOf(machine string, o core.Origin) string {
	if h := clean(machine); h != "" {
		return h
	}
	if h := clean(o.SSHHost); h != "" {
		return h
	}
	return "local"
}

func stallThreshold(stallAfterSeconds int) time.Duration {
	if stallAfterSeconds <= 0 {
		return FactoryDefaultStallAfter
	}
	return time.Duration(stallAfterSeconds) * time.Second
}

func heartbeatThreshold(stallAfterSeconds int) time.Duration {
	return max(FactoryStaleHeartbeatFloor, 6*stallThreshold(stallAfterSeconds))
}

func severityRank(s AnomalySeverity) int {
	switch s {
	case SeverityCritical:
		return 3
	case SeverityHigh:
		return 2
	case SeverityWarn:
		return 1
	default:
		return 0
	}
}

func isFailedOutcome(h HistoryRun) bool {
	for _, v := range []string{h.State, h.Outcome} {
		switch strings.ToLower(clean(v)) {
		case "failed", "error":
			return true
		}
	}
	// Projection rows (stopped, interrupted) carry the result as the phase, with no state/outcome.
	// Only a terminal phase counts: a bare token ("interrupted") or a token
	// followed by detail ("stopped: gate red", "failed: ci"). A phase merely
	// containing a word ("error handling", "failover", "terror") is a stage
	// name, not a failure.
	fields := strings.Fields(strings.ToLower(clean(h.Phase)))
	if len(fields) == 0 {
		return false
	}
	first := fields[0]
	hadPunct := strings.HasSuffix(first, ":") || strings.HasSuffix(first, ".") || strings.HasSuffix(first, "!")
	first = strings.TrimRight(first, ":.!;")
	switch first {
	case "failed", "failure", "error", "stopped", "interrupted":
		return len(fields) == 1 || hadPunct
	}
	return false
}

// parseAge returns the age of a run's last event/activity, preferring the
// timestamp fields over the daemon's own age string. A future timestamp is
// not an age: fall through to the next signal instead of reporting 0s.
func parseAge(r Run, now time.Time) (time.Duration, bool) {
	if !now.IsZero() {
		for _, raw := range []string{r.LastEventAt, r.LastActivityAt} {
			if at, ok := parseRFC3339(raw); ok && now.Sub(at) > 0 {
				return now.Sub(at), true
			}
		}
	}
	if d, err := time.ParseDuration(clean(r.LastEventAge)); err == nil && d > 0 {
		return d, true
	}
	return 0, false
}

func parseRFC3339(raw string) (time.Time, bool) {
	at, err := time.Parse(time.RFC3339, clean(raw))
	return at, err == nil
}

func runAge(r Run, now time.Time) string {
	if d, ok := parseAge(r, now); ok {
		return ageString(d)
	}
	if age := clean(r.LastEventAge); age != "n/a" { // the daemon's word for no event yet
		return age
	}
	return ""
}

func ageStringFrom(raw string, now time.Time) string {
	if at, err := time.Parse(time.RFC3339, clean(raw)); err == nil && !now.IsZero() {
		return ageString(now.Sub(at))
	}
	return ""
}

func ageString(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func runTransition(r Run, host string) FactoryTransition {
	t := FactoryTransition{Issue: clean(r.Issue), Host: host, At: clean(r.LastEventAt)}
	switch state := r.RunState(); {
	case state == core.RunPending:
		t.From, t.To = "Backlog", "Queued"
	case state == core.RunRunning && r.Stalled:
		t.From, t.To = "Running", "Needs input"
		t.Reason = "stalled"
	case state == core.RunRunning:
		t.From, t.To = "Queued", "Running"
	case state == core.RunFailed:
		t.From, t.To = "Running", "Failed"
	case state == core.RunSettled:
		t.From, t.To = "Running", "Succeeded"
	case state == core.RunCanceled:
		t.From, t.To = "Running", "Canceled"
	case state == core.RunDeferred:
		t.From, t.To = "Running", "Blocked"
		t.Reason = "deferred"
	default:
		t.From, t.To = "Unknown", string(state)
	}
	return t
}
