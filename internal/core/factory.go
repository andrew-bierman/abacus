package core

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// FactoryInput collects the typed snapshots that feed the Factory tab
// (OpenFactory/Beam-style live lanes, moving cards, and Needs You / Blocked rail).
// Every field is optional so the view works with any subset of connected sources.
type FactoryInput struct {
	Queues         QueuesReport
	Tasks          TaskSnapshot
	RunAge         map[string]string   // issue -> human duration / last event age
	RunActor       map[string]string   // issue -> actor or agent label
	AttentionSince map[string]string   // issue -> RFC3339 or relative timestamp
	QueueBlockers  map[string][]string // queued issue id -> blocker ids
	HostSpend      map[string]string   // host -> compact spend summary (e.g. "$12.50")
	Agents         AgentsReport
	Now            time.Time
	// Unread is what the Queues provider could not read of an answer it did give, or "".
	Unread string
	// LocalNames is what the Queues provider calls this machine: all of them are the "local" lane.
	LocalNames []string
}

// IsLocal is whether a host name means this machine.
func (in FactoryInput) IsLocal(host string) bool {
	h := factoryHost(host)
	return h != "" && slices.ContainsFunc(in.LocalNames, func(n string) bool { return strings.EqualFold(factoryHost(n), h) })
}

// withOneLocalName gives everything on this machine the one host name "local", under which its agents
// are listed, whatever its feeds call it.
func (in FactoryInput) withOneLocalName() FactoryInput {
	if len(in.LocalNames) == 0 {
		return in
	}
	name := func(h *string) {
		if in.IsLocal(*h) {
			*h = localHost
		}
	}
	q := &in.Queues
	q.Runs, q.Queue, q.Attention = slices.Clone(q.Runs), slices.Clone(q.Queue), slices.Clone(q.Attention)
	for i := range q.Runs {
		name(&q.Runs[i].Machine)
	}
	for i := range q.Queue {
		name(&q.Queue[i].Machine)
	}
	for i := range q.Attention {
		name(&q.Attention[i].Machine)
	}
	in.Agents.RateLimits = slices.Clone(in.Agents.RateLimits)
	for i := range in.Agents.RateLimits {
		name(&in.Agents.RateLimits[i].SourceHost)
	}
	spend := make(map[string]string, len(in.HostSpend))
	for h, v := range in.HostSpend {
		name(&h)
		spend[h] = v
	}
	in.HostSpend = spend
	return in
}

// localHost is the lane of the machine abacus runs on.
const localHost = "local"

// FactoryAttentionItem is one urgent human-gated, failed, stalled, blocked, or
// near-exhausted-quota entry pinned in the top Needs You / Blocked rail.
type FactoryAttentionItem struct {
	Kind   string `json:"kind"` // source-error, needs-input, stalled, failed, blocked, quota
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	Host   string `json:"host,omitempty"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
	Since  string `json:"since,omitempty"`
	Tone   Tone   `json:"tone"`
	URL    string `json:"url,omitempty"` // a web page that opens the item
	Origin
}

// FactoryLaneItem is one active supervised run or coding agent inside a host lane.
type FactoryLaneItem struct {
	Key      string `json:"key"`
	Kind     string `json:"kind"` // run, agent, task, session
	ID       string `json:"id"`
	Title    string `json:"title,omitempty"`
	Host     string `json:"host"`
	Step     string `json:"step,omitempty"`
	State    string `json:"state"`
	Workflow string `json:"workflow,omitempty"`
	Actor    string `json:"actor,omitempty"`
	Duration string `json:"duration,omitempty"`
	Stalled  bool   `json:"stalled,omitempty"`
	Tone     Tone   `json:"tone"`
	Detail   string `json:"detail,omitempty"`
	URL      string `json:"url,omitempty"` // a web page that opens the item
	Origin
}

// FactoryHostLane groups active work on one host (for example nucbox, macmini,
// Hetzner VPS, or local).
type FactoryHostLane struct {
	Host         string            `json:"host"`
	QuotaSummary string            `json:"quota_summary,omitempty"`
	SpendSummary string            `json:"spend_summary,omitempty"`
	Offline      bool              `json:"offline,omitempty"`
	ActiveCount  int               `json:"active_count"`
	BlockedCount int               `json:"blocked_count"`
	StalledCount int               `json:"stalled_count"`
	Items        []FactoryLaneItem `json:"items"`
}

// FactoryEvent is one card transition in the Moving Cards / Event Stream
// (Backlog -> In progress -> PR/Review -> Merged/Done, or Needs input / Failed).
type FactoryEvent struct {
	ID        string `json:"id"`
	Title     string `json:"title,omitempty"`
	FromStage string `json:"from_stage"`
	ToStage   string `json:"to_stage"`
	Host      string `json:"host,omitempty"`
	Detail    string `json:"detail,omitempty"`
	At        string `json:"at,omitempty"`
	Tone      Tone   `json:"tone"`
	Origin
}

// FactorySnapshot is the normalized, sanitized view model rendered by the Factory tab.
type FactorySnapshot struct {
	CollectedAt   string                 `json:"collected_at,omitempty"`
	Attention     []FactoryAttentionItem `json:"attention"`
	Lanes         []FactoryHostLane      `json:"lanes"`
	Events        []FactoryEvent         `json:"events"`
	OfflineHosts  []string               `json:"offline_hosts,omitempty"`
	TotalRuns     int                    `json:"total_runs"`
	TotalAgents   int                    `json:"total_agents"`
	NeedsYouCount int                    `json:"needs_you_count"`
	HostCount     int                    `json:"host_count"`
}

const factoryQuotaWarnPct = 95.0

// BuildFactorySnapshot builds a deterministic, sanitized FactorySnapshot from
// existing Queues and Agents snapshots. Pure function: zero I/O.
func BuildFactorySnapshot(in FactoryInput) FactorySnapshot {
	snap := FactorySnapshot{}
	in = in.withOneLocalName()
	if !in.Now.IsZero() {
		snap.CollectedAt = in.Now.UTC().Format(time.RFC3339)
	}

	// Build host -> quota summary map and collect quota warnings (>= 95%).
	hostQuota := map[string]string{}
	// An alert is listed once per kind, id and daemon. Agents are shown by repository, which several can
	// share, so an agent's alert is told apart by the agent's own id as well.
	type attnKey struct{ kind, id, instance, agent string }
	seenAttn := map[attnKey]bool{}
	addAgentAttn := func(it FactoryAttentionItem, agent string) {
		k := attnKey{it.Kind, strings.ToLower(it.ID), it.Instance, agent}
		if seenAttn[k] {
			return
		}
		seenAttn[k] = true
		snap.Attention = append(snap.Attention, it)
	}
	addAttn := func(it FactoryAttentionItem) { addAgentAttn(it, "") }

	for _, rl := range in.Agents.RateLimits {
		host := factoryHost(rl.SourceHost)
		if summary := formatQuotaSummary(rl); summary != "" && host != "" {
			if prev, exists := hostQuota[host]; !exists || len(summary) > len(prev) {
				hostQuota[host] = summary
			}
		}
		if rl.Stale {
			continue
		}
		if pctOver(rl.FiveHourPct, factoryQuotaWarnPct) || pctOver(rl.SevenDayPct, factoryQuotaWarnPct) {
			id := strings.TrimSpace(Sanitize(rl.Harness))
			if acct := strings.TrimSpace(Sanitize(rl.Account)); acct != "" {
				id += "/" + acct
			}
			addAttn(FactoryAttentionItem{
				Kind:   "quota",
				ID:     id,
				Host:   host,
				Reason: "quota 95%+",
				Detail: formatQuotaSummary(rl),
				Since:  strings.TrimSpace(Sanitize(rl.UpdatedAt)),
				Tone:   ToneWarn,
			})
		}
	}

	// 1. Needs You / Blocked rail: needs_human first, then stalled/failed runs, then blocked queue rows.
	runHostByIssue := map[string]string{}
	for _, r := range in.Queues.Runs {
		if h := itemHost(r.Machine, r.Origin); h != "" {
			runHostByIssue[strings.TrimSpace(Sanitize(r.Issue))] = h
		}
	}

	for _, nh := range in.Queues.Attention {
		id := strings.TrimSpace(Sanitize(nh.Issue))
		reason := strings.TrimSpace(Sanitize(nh.Reason))
		if reason == "" {
			reason = "needs input"
		}
		addAttn(FactoryAttentionItem{
			Kind:   "needs-input",
			ID:     id,
			Host:   attentionHost(nh, runHostByIssue[id]),
			Origin: cleanOrigin(nh.Origin),
			Reason: reason,
			Detail: strings.TrimSpace(Sanitize(nh.Detail)),
			Since:  strings.TrimSpace(Sanitize(in.AttentionSince[nh.Issue])),
			Tone:   ToneFail,
		})
	}

	for _, r := range in.Queues.Runs {
		id := strings.TrimSpace(Sanitize(r.Issue))
		host := itemHost(r.Machine, r.Origin)
		if r.Stalled {
			addAttn(FactoryAttentionItem{
				Kind:   "stalled",
				Origin: cleanOrigin(r.Origin),
				ID:     id,
				Host:   host,
				Reason: "stalled",
				Detail: strings.TrimSpace(Sanitize(r.Phase)),
				Since:  strings.TrimSpace(Sanitize(in.RunAge[r.Issue])),
				Tone:   ToneFail,
			})
		} else if r.State == RunFailed {
			addAttn(FactoryAttentionItem{
				Kind:   "failed",
				Origin: cleanOrigin(r.Origin),
				ID:     id,
				Host:   host,
				Reason: "failed",
				Detail: strings.TrimSpace(Sanitize(r.Phase)),
				Since:  strings.TrimSpace(Sanitize(in.RunAge[r.Issue])),
				Tone:   ToneFail,
			})
		}
	}

	for _, q := range in.Queues.Queue {
		if !q.Blocked {
			continue
		}
		id := strings.TrimSpace(Sanitize(q.ID))
		detail := strings.TrimSpace(Sanitize(q.Title))
		if bs := in.QueueBlockers[q.ID]; len(bs) > 0 {
			clean := make([]string, 0, len(bs))
			for _, b := range bs {
				if s := strings.TrimSpace(Sanitize(b)); s != "" {
					clean = append(clean, s)
				}
			}
			if len(clean) > 0 {
				detail = "blocked by " + strings.Join(clean, ", ")
			}
		}
		addAttn(FactoryAttentionItem{
			Kind:   "blocked",
			ID:     id,
			Host:   itemHost(q.Machine, q.Origin),
			Origin: cleanOrigin(q.Origin),
			Reason: "blocked",
			Detail: detail,
			Tone:   ToneWarn,
		})
	}

	for _, a := range in.Agents.Agents {
		if a.State == AgentWaiting || a.State == AgentError {
			id := strings.TrimSpace(Sanitize(a.Repo))
			if id == "" {
				id = strings.TrimSpace(Sanitize(a.ID))
			}
			kind, reason, tone := "needs-input", "waiting for input", ToneWarn
			if a.State == AgentError {
				kind, reason, tone = "failed", "agent error", ToneFail
			}
			addAgentAttn(FactoryAttentionItem{
				Kind:   kind,
				ID:     id,
				Host:   "local",
				Reason: reason,
				Detail: strings.TrimSpace(Sanitize(a.Task)),
				Tone:   tone,
			}, a.ID)
		}
	}

	for _, t := range in.Tasks.Issues {
		if strings.ToLower(strings.TrimSpace(t.Status)) != "blocked" {
			continue
		}
		id := strings.TrimSpace(Sanitize(t.ID))
		host := factoryHost(t.Workspace)
		if host == "" {
			host = "local"
		}
		addAttn(FactoryAttentionItem{
			Kind:   "blocked",
			ID:     id,
			Host:   host,
			Reason: "blocked",
			Detail: strings.TrimSpace(Sanitize(t.Title)),
			Tone:   ToneWarn,
		})
	}

	offlineSet := map[string]bool{}
	for _, rawHost := range append(slices.Clone(in.Tasks.Unread), in.Queues.OfflineHosts...) {
		host := factoryHost(rawHost)
		if host == "" || offlineSet[host] {
			continue
		}
		offlineSet[host] = true
		snap.OfflineHosts = append(snap.OfflineHosts, host)
		addAttn(FactoryAttentionItem{
			Kind:   "unreachable",
			ID:     host,
			Host:   host,
			Reason: "host unreachable",
			Detail: "probe poll failed",
			Tone:   ToneFail,
		})
	}
	slices.Sort(snap.OfflineHosts)

	slices.SortStableFunc(snap.Attention, func(a, b FactoryAttentionItem) int {
		return cmp.Or(cmp.Compare(attentionPriority(a.Kind), attentionPriority(b.Kind)), strings.Compare(a.ID, b.ID))
	})

	// 2. Live Host Lanes: group supervised runs and running coding agents by host.
	hostSpend := map[string]string{}
	for rawHost, rawVal := range in.HostSpend {
		h := factoryHost(rawHost)
		val := strings.TrimSpace(Sanitize(rawVal))
		if h != "" && val != "" {
			hostSpend[h] = val
		}
	}
	laneMap := map[string]*FactoryHostLane{}
	getLane := func(host string) *FactoryHostLane {
		h := factoryHost(host)
		if h == "" {
			h = "local"
		}
		if l, ok := laneMap[h]; ok {
			return l
		}
		l := &FactoryHostLane{Host: h, QuotaSummary: hostQuota[h], SpendSummary: hostSpend[h]}
		laneMap[h] = l
		return l
	}

	usedKeys := make(map[string]int, len(in.Queues.Runs)) // a key names its lane's host, so one map serves every lane
	for _, r := range in.Queues.Runs {
		id := strings.TrimSpace(Sanitize(r.Issue))
		lane := getLane(itemHost(r.Machine, r.Origin))
		step := strings.TrimSpace(Sanitize(r.Phase))
		if step == "" {
			step = strings.TrimSpace(Sanitize(r.Workflow))
		}
		stateLabel := string(r.State)
		if stateLabel == "" {
			stateLabel = "unknown"
		}
		tone := r.State.Tone()
		if r.Stalled {
			tone = ToneFail
			lane.StalledCount++
		} else if r.State == RunFailed || r.State == RunDeferred {
			lane.BlockedCount++
		} else if r.State != RunSettled && r.State != RunCanceled { // an ended run is listed, but nothing is active
			lane.ActiveCount++
		}
		item := FactoryLaneItem{
			Key:      "run:" + lane.Host + ":" + id,
			Kind:     "run",
			ID:       id,
			Host:     lane.Host,
			Step:     step,
			State:    stateLabel,
			Workflow: strings.TrimSpace(Sanitize(r.Workflow)),
			Actor:    strings.TrimSpace(Sanitize(in.RunActor[r.Issue])),
			Duration: strings.TrimSpace(Sanitize(in.RunAge[r.Issue])),
			Stalled:  r.Stalled,
			Tone:     tone,
			Origin:   cleanOrigin(r.Origin),
		}
		if usedKeys[item.Key] > 0 && item.Instance != "" {
			item.Key += ":" + item.Instance // the same issue id under two daemons of one machine
		}
		usedKeys[item.Key]++
		if n := usedKeys[item.Key]; n > 1 { // still not told apart: a front end selects a row by its key
			item.Key += "#" + strconv.Itoa(n)
		}
		lane.Items = append(lane.Items, item)
		snap.TotalRuns++
	}

	for _, a := range in.Agents.Agents {
		if a.State == AgentStopped {
			continue
		}
		lane := getLane("local")
		id := strings.TrimSpace(Sanitize(a.Repo))
		if id == "" {
			id = strings.TrimSpace(Sanitize(a.ID))
		}
		step := strings.TrimSpace(Sanitize(a.Branch))
		if step == "" {
			step = strings.TrimSpace(Sanitize(a.Model))
		}
		tone := agentTone(a.State)
		switch a.State {
		case AgentWaiting, AgentError:
			lane.BlockedCount++
		default:
			lane.ActiveCount++
		}
		item := FactoryLaneItem{
			Key:      "agent:" + lane.Host + ":" + strings.TrimSpace(Sanitize(a.ID)),
			Kind:     "agent",
			ID:       id,
			Title:    strings.TrimSpace(Sanitize(a.Task)),
			Host:     lane.Host,
			Step:     step,
			State:    string(a.State),
			Actor:    strings.TrimSpace(Sanitize(a.Harness)),
			Duration: formatAgentAge(a.LastActivity, in.Now),
			Tone:     tone,
			Detail:   strings.TrimSpace(Sanitize(a.Cwd)),
		}
		lane.Items = append(lane.Items, item)
		snap.TotalAgents++
	}

	for _, t := range in.Tasks.Issues {
		st := strings.ToLower(strings.TrimSpace(t.Status))
		if st != "in_progress" && st != "blocked" {
			continue
		}
		lane := getLane(t.Workspace)
		id := strings.TrimSpace(Sanitize(t.ID))
		title := strings.TrimSpace(Sanitize(t.Title))
		tone := ToneInfo
		if st == "blocked" {
			tone = ToneWarn
			lane.BlockedCount++
		} else {
			lane.ActiveCount++
		}
		lane.Items = append(lane.Items, FactoryLaneItem{
			Key:    "task:" + lane.Host + ":" + id,
			Kind:   "task",
			ID:     id,
			Title:  title,
			Host:   lane.Host,
			State:  st,
			Actor:  strings.TrimSpace(Sanitize(t.Assignee)),
			Tone:   tone,
			Detail: title,
		})
		snap.TotalRuns++
	}

	for host := range offlineSet {
		lane := getLane(host)
		lane.Offline = true
	}

	lanes := make([]FactoryHostLane, 0, len(laneMap))
	for _, l := range laneMap {
		slices.SortStableFunc(l.Items, func(a, b FactoryLaneItem) int {
			if a.Stalled != b.Stalled {
				if a.Stalled {
					return -1
				}
				return 1
			}
			return cmp.Or(cmp.Compare(laneKindOrder(a.Kind), laneKindOrder(b.Kind)), strings.Compare(a.ID, b.ID))
		})
		lanes = append(lanes, *l)
	}
	slices.SortFunc(lanes, compareLanes)
	snap.Lanes = lanes

	// 3. Moving Cards / Event Stream: needs-input escalations, active runs, recent history, queued.
	if n := len(in.Queues.Attention) + len(in.Queues.Runs) + len(in.Queues.History) + len(in.Queues.Queue) + len(in.Tasks.Issues); n > 0 {
		snap.Events = make([]FactoryEvent, 0, n)
	}
	for _, nh := range in.Queues.Attention {
		id := strings.TrimSpace(Sanitize(nh.Issue))
		snap.Events = append(snap.Events, FactoryEvent{
			ID:        id,
			FromStage: "In progress",
			ToStage:   "Needs input",
			Host:      attentionHost(nh, runHostByIssue[id]),
			Origin:    cleanOrigin(nh.Origin),
			Detail:    strings.TrimSpace(Sanitize(nh.Reason)),
			At:        strings.TrimSpace(Sanitize(in.AttentionSince[nh.Issue])),
			Tone:      ToneFail,
		})
	}
	for _, r := range in.Queues.Runs {
		id := strings.TrimSpace(Sanitize(r.Issue))
		from, to := runTransition(r)
		tone := r.State.Tone()
		if r.Stalled {
			tone = ToneFail
		}
		snap.Events = append(snap.Events, FactoryEvent{
			ID:        id,
			FromStage: from,
			ToStage:   to,
			Host:      itemHost(r.Machine, r.Origin),
			Origin:    cleanOrigin(r.Origin),
			Detail:    strings.TrimSpace(Sanitize(r.Phase)),
			At:        strings.TrimSpace(Sanitize(in.RunAge[r.Issue])),
			Tone:      tone,
		})
	}
	for _, h := range in.Queues.History {
		id := strings.TrimSpace(Sanitize(h.Issue))
		to, tone := historyOutcomeStage(h.Outcome)
		snap.Events = append(snap.Events, FactoryEvent{
			ID:        id,
			Title:     strings.TrimSpace(Sanitize(h.Title)),
			FromStage: "PR",
			ToStage:   to,
			Detail:    strings.TrimSpace(Sanitize(h.Outcome)),
			At:        strings.TrimSpace(Sanitize(h.UpdatedAt)),
			Tone:      tone,
		})
	}
	for _, q := range in.Queues.Queue {
		to, tone := "Queued", ToneInfo
		if q.Blocked {
			to, tone = "Blocked", ToneWarn
		}
		snap.Events = append(snap.Events, FactoryEvent{
			ID:        strings.TrimSpace(Sanitize(q.ID)),
			Title:     strings.TrimSpace(Sanitize(q.Title)),
			FromStage: "Backlog",
			ToStage:   to,
			Host:      itemHost(q.Machine, q.Origin),
			Origin:    cleanOrigin(q.Origin),
			Tone:      tone,
		})
	}
	for _, t := range in.Tasks.Issues {
		host := factoryHost(t.Workspace)
		if host == "" {
			host = "local"
		}
		from, to, tone := "Backlog", "Queued", ToneInfo
		switch strings.ToLower(strings.TrimSpace(t.Status)) {
		case "blocked":
			to, tone = "Blocked", ToneWarn
		case "in_progress":
			to, tone = "In progress", ToneInfo
		case "closed", "done":
			from, to, tone = "PR", "Merged/Done", ToneOK
		}
		snap.Events = append(snap.Events, FactoryEvent{
			ID:        strings.TrimSpace(Sanitize(t.ID)),
			Title:     strings.TrimSpace(Sanitize(t.Title)),
			FromStage: from,
			ToStage:   to,
			Host:      host,
			Tone:      tone,
		})
	}

	snap.NeedsYouCount = len(snap.Attention)
	snap.HostCount = len(snap.Lanes)
	return snap
}

func attentionPriority(kind string) int {
	switch kind {
	case FactorySourceError:
		return -1
	case "needs-input":
		return 0
	case "stalled":
		return 1
	case "failed":
		return 2
	case "blocked":
		return 3
	case "quota":
		return 4
	default:
		return 5
	}
}

// laneKindOrder is the order of the kinds inside a lane: supervised runs, agents, then tasks.
func laneKindOrder(kind string) int {
	switch kind {
	case "run":
		return 0
	case "agent":
		return 1
	}
	return 2
}

// prPhase reports whether a run's phase says it has a pull request: a word "pr" (or "prs", "pr12"), or one
// about a review or a merge. Words are compared, because "prepare", "in_progress" and "preview" are none of these.
func prPhase(phase string) bool {
	words := strings.FieldsFuncSeq(strings.ToLower(phase), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for w := range words {
		if rest, ok := strings.CutPrefix(w, "pr"); ok && (rest == "s" || strings.Trim(rest, "0123456789") == "") {
			return true
		}
		if strings.Contains(w, "merge") || strings.Contains(w, "review") && !strings.Contains(w, "preview") {
			return true
		}
	}
	return false
}

func runTransition(r QueueRun) (string, string) {
	switch {
	case r.Stalled:
		return "In progress", "Stalled"
	case r.State == RunFailed:
		return "In progress", "Failed"
	case r.State == RunSettled || r.State == RunCanceled: // over, whatever phase it ended in
		to, _ := historyOutcomeStage(string(r.State))
		return "In progress", to
	case prPhase(r.Phase):
		return "In progress", "PR"
	case r.State == RunPending:
		return "Backlog", "Queued"
	default:
		return "Backlog", "In progress"
	}
}

func historyOutcomeStage(outcome string) (string, Tone) {
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case "completed", "merged", "settled", "done", "ok":
		return "Merged/Done", ToneOK
	case "failed", "error":
		return "Failed", ToneFail
	case "canceled", "cancelled":
		return "Canceled", ToneMuted
	default:
		return "Done", ToneMuted
	}
}

func agentTone(state AgentState) Tone {
	switch state {
	case AgentRunning:
		return ToneOK
	case AgentWaiting:
		return ToneWarn
	case AgentError:
		return ToneFail
	default:
		return ToneMuted
	}
}

func attentionHost(a Attention, runHost string) string {
	for _, h := range []string{a.Machine, runHost, a.SSHHost} {
		if h = factoryHost(h); h != "" {
			return h
		}
	}
	return ""
}

// itemHost is the host a queue item belongs to: its machine, else the configured name it was read from.
// Lanes, alerts and events all use it, so filtering by a host keeps the three together.
func itemHost(machine string, o Origin) string {
	if h := factoryHost(machine); h != "" {
		return h
	}
	return factoryHost(o.SSHHost)
}

func cleanOrigin(o Origin) Origin {
	return Origin{Instance: factoryHost(o.Instance), SSHHost: factoryHost(o.SSHHost), ReadOnly: factoryHost(o.ReadOnly)}
}

func factoryHost(raw string) string {
	return strings.TrimSpace(Sanitize(raw))
}

func pctOver(p *float64, threshold float64) bool {
	return p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0) && *p >= threshold
}

func formatQuotaSummary(rl RateLimit) string {
	var parts []string
	if rl.FiveHourPct != nil && !math.IsNaN(*rl.FiveHourPct) {
		parts = append(parts, fmt.Sprintf("%s %.0f%%", WindowLabel(rl.ShortWindowMinutes, "5h"), *rl.FiveHourPct))
	}
	if rl.SevenDayPct != nil && !math.IsNaN(*rl.SevenDayPct) {
		parts = append(parts, fmt.Sprintf("%s %.0f%%", WindowLabel(rl.LongWindowMinutes, "7d"), *rl.SevenDayPct))
	}
	return strings.Join(parts, " ")
}

func formatAgentAge(raw string, now time.Time) string {
	if raw == "" || now.IsZero() {
		return ""
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return ""
	}
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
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
