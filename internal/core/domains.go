package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// DomainID names what the user manages. Providers (the tools) are invisible behind it.
type DomainID string

const (
	DomainBoard   DomainID = "board"
	DomainTasks   DomainID = "tasks"
	DomainLeases  DomainID = "leases"
	DomainQueues  DomainID = "queues"
	DomainAgents  DomainID = "agents"
	DomainFactory DomainID = "factory"
)

// DomainOrder is the navigation order.
var DomainOrder = []DomainID{DomainBoard, DomainTasks, DomainLeases, DomainQueues, DomainAgents, DomainFactory}

// Title is the user-facing name of a domain.
func (d DomainID) Title() string {
	switch d {
	case DomainBoard:
		return "Board"
	case DomainTasks:
		return "Tasks"
	case DomainLeases:
		return "Leases"
	case DomainQueues:
		return "Queues"
	case DomainAgents:
		return "Agents"
	case DomainFactory:
		return "Factory"
	}
	return string(d)
}

// Connection is whether a domain has a provider that can be read.
type Connection string

const (
	Connected    Connection = "connected"
	NotConnected Connection = "not-connected"
	// Degraded is a read from a reduced source, or a ready provider whose read failed.
	Degraded Connection = "degraded"
)

// Label is the human spelling of a connection state: the wire value without its hyphens.
func (c Connection) Label() string { return strings.ReplaceAll(string(c), "-", " ") }

// Provider-neutral source labels: never a tool name.
const (
	SourceLive     = "live"
	SourceTracker  = "tracker subset"
	SourceSnapshot = "snapshot"
	SourceGraph    = "graph analysis"
)

// Header is common to every domain report.
type Header struct {
	Domain       DomainID   `json:"domain"`
	Title        string     `json:"title"`
	State        Connection `json:"state"`
	Source       string     `json:"source,omitempty"`
	Summary      string     `json:"summary,omitempty"`
	Reason       string     `json:"reason,omitempty"`
	HowToConnect string     `json:"how_to_connect,omitempty"`
	// Setup is set when State is needs-setup: the guided step that fixes it. Additive.
	Setup *Guide `json:"setup,omitempty"`
}

// TaskCounts are the compact Tasks summary (not an issue browser).
type TaskCounts struct {
	Total      int `json:"total"`
	Open       int `json:"open"`
	InProgress int `json:"in_progress"`
	Blocked    int `json:"blocked"`
	Deferred   int `json:"deferred"`
	Closed     int `json:"closed"`
	Ready      int `json:"ready"`
}

// Task is one recently changed issue.
type Task struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Priority  int    `json:"priority"`
	Type      string `json:"type,omitempty"`
	Assignee  string `json:"assignee,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	// Labels and DependsOn (the tasks that block this one) are filled by a single-task re-read only
	// (TaskReader), never by the summary.
	Labels    []string `json:"labels,omitempty"`
	DependsOn []string `json:"depends_on,omitempty"`
}

// TasksReport is the typed view of the Tasks domain: tasks, counts and where they came from.
type TasksReport struct {
	Header
	Counts TaskCounts `json:"counts"`
	// Workspaces is each project's share in the global view (`tasks summary --all`); omitted otherwise.
	Workspaces []ProjectInfo   `json:"workspaces,omitempty"`
	Recent     []Task          `json:"recent,omitempty"`
	Insights   *InsightsReport `json:"insights,omitempty"`
	// Unreadable is "project: why" for each project of the all-projects read that could not be read; the
	// summary counts them in one line instead of failing once per project.
	Unreadable []string `json:"unreadable,omitempty"`
	// NotSetUp is "project: why" for each project whose tracker files are here without a database on this machine (a
	// clone, a git worktree). Nothing is wrong with them, so they are not in Unreadable. Additive.
	NotSetUp []string `json:"not_set_up,omitempty"`
	// TotalOnly marks a count-only read (doctor): Counts holds the total and nothing else, so the summary
	// does not show a breakdown that would differ from `status`.
	TotalOnly bool `json:"-"`
}

// Ranked is an issue with a metric value (bottleneck, critical path).
type Ranked struct {
	ID    string  `json:"id"`
	Value float64 `json:"value"`
}

// Pick is a recommended next task or a blocker worth clearing.
type Pick struct {
	ID       string   `json:"id"`
	Title    string   `json:"title,omitempty"`
	Score    float64  `json:"score,omitempty"`
	Reasons  []string `json:"reasons,omitempty"`
	Unblocks int      `json:"unblocks,omitempty"`
}

// Track is a group of actionable work that can proceed independently.
type Track struct {
	ID    string   `json:"id"`
	Items []string `json:"items,omitempty"`
}

// InsightsReport is provider-neutral graph analysis of the task dependency graph: what to
// work on next, what blocks the most, the critical path and dependency cycles. Any section a
// provider cannot supply is simply empty; Header.Reason says which were unavailable.
type InsightsReport struct {
	Header
	TopPicks     []Pick   `json:"top_picks,omitempty"`
	Blockers     []Pick   `json:"blockers,omitempty"`
	CriticalPath []Ranked `json:"critical_path,omitempty"`
	Bottlenecks  []Ranked `json:"bottlenecks,omitempty"`
	// Influencers ranks tasks by eigenvector centrality (a PageRank-style score: well-connected tasks that
	// important tasks depend on). Additive: older readers ignore it.
	Influencers     []Ranked   `json:"influencers,omitempty"`
	Cycles          [][]string `json:"cycles,omitempty"`
	Tracks          []Track    `json:"tracks,omitempty"`
	TotalActionable int        `json:"total_actionable,omitempty"`
	TotalBlocked    int        `json:"total_blocked,omitempty"`
	// CriticalPathNote says why the critical path is empty when the provider skipped it (for
	// example a dependency cycle), so an empty list is not read as "no critical path".
	CriticalPathNote string `json:"critical_path_note,omitempty"`
	// Empty is set when the tracker has no tasks, so there is nothing to analyze.
	Empty      bool `json:"empty,omitempty"`
	GraphNodes int  `json:"graph_nodes,omitempty"`
	GraphEdges int  `json:"graph_edges,omitempty"`
}

// TaskReader re-reads one task, so a confirm screen can check the issue has not changed since
// the user opened it.
type TaskReader interface {
	ReadTask(ctx context.Context, id string) (Task, error)
}

// InsightsProvider supplies graph analysis for the Tasks domain. It is a separate
// provider because it reads a different surface than the task counts do.
type InsightsProvider interface {
	Insights(context.Context) (InsightsReport, error)
}

// InsightsUnavailable is the plain one-liner for a graph-insights read that failed on a tracker that has
// tasks. The actual reason is kept for Doctor.
const InsightsUnavailable = "Graph insights could not be read just now. Details are in Doctor."

// ErrInsightsPerProject is what an insights source says when every tracker found is shown together:
// dependencies never cross trackers, so the graph is per project and there is no single one to analyze.
// It is not a fault: ReadInsights turns it into a plain information line.
var ErrInsightsPerProject = errors.New("graph insights are per project")

// InsightsPerProjectNote is that information line.
const InsightsPerProjectNote = "per project: open one project to see its graph insights"

// EmptyInsights is the Insights state of a tracker with no tasks: nothing to analyze, which is
// not a failure and does not run the analysis at all.
func EmptyInsights() InsightsReport {
	return InsightsReport{Header: Header{Domain: DomainTasks, Title: "Insights", State: Connected, Summary: "no tasks yet"}, Empty: true}
}

// LeaseState is a lease's state; a provider may pass through an unknown one.
type LeaseState string

const (
	LeaseHeld  LeaseState = "held"
	LeaseStale LeaseState = "stale"
	LeaseFree  LeaseState = "free"
)

// Lease is one lease as the Leases domain reports it.
type Lease struct {
	Resource  string     `json:"resource"`
	State     LeaseState `json:"state"`
	Holder    string     `json:"holder,omitempty"`
	ExpiresAt string     `json:"expires_at,omitempty"`
}

// LeasesReport is the typed view of the Leases domain.
type LeasesReport struct {
	Header
	Leases []Lease `json:"leases"`
}

// RunState is a supervised run's lifecycle state. The known values are the names the supervisor
// reports; a newer supervisor may report one this build has not heard of, which passes through
// unchanged (JSON stays a plain string) and is shown quietly.
type RunState string

const (
	RunPending  RunState = "pending"
	RunRunning  RunState = "running"
	RunDeferred RunState = "deferred"
	RunSettled  RunState = "settled"
	RunFailed   RunState = "failed"
	RunCanceled RunState = "canceled"
)

// ParseRunState reads a supervisor's state name once, at the edge: case and padding are
// forgiven, an unknown name passes through (lowercased) as an unknown state.
func ParseRunState(name string) RunState { return RunState(strings.ToLower(strings.TrimSpace(name))) }

// Known reports whether the state is one this build recognizes.
func (s RunState) Known() bool {
	switch s {
	case RunPending, RunRunning, RunDeferred, RunSettled, RunFailed, RunCanceled:
		return true
	}
	return false
}

// Tone is the state's severity for every front-end: running is healthy, deferred is waiting on
// something, failed needs a look, and the rest (including an unknown state) stays quiet.
func (s RunState) Tone() Tone {
	switch s {
	case RunRunning:
		return ToneOK
	case RunFailed:
		return ToneFail
	case RunDeferred:
		return ToneWarn
	}
	return ToneMuted
}

// Origin says where a queue item was read, so an action can be sent back there (additive).
type Origin struct {
	// Instance is the run daemon's instance name, when it is known.
	Instance string `json:"instance,omitempty"`
	// SSHHost is the backend's configured name of the other machine it was read from; empty for this one.
	// It is not the machine name, which can differ.
	SSHHost string `json:"ssh_host,omitempty"`
	// ReadOnly says why the item cannot be acted on; empty when it can.
	ReadOnly string `json:"read_only,omitempty"`
}

// QueueRun is one supervised run in the Queues domain.
type QueueRun struct {
	Issue   string   `json:"issue"`
	State   RunState `json:"state,omitempty"`
	Phase   string   `json:"phase,omitempty"`
	Machine string   `json:"machine,omitempty"`
	Stalled bool     `json:"stalled,omitempty"`
	// Workflow names what the run is doing (additive; global search matches it).
	Workflow string `json:"workflow,omitempty"`
	Title    string `json:"title,omitempty"`
	Repo     string `json:"repo,omitempty"` // the repository the run works in, by its short name
	Origin
}

// QueueItem is one task waiting in a queue.
type QueueItem struct {
	ID      string `json:"id"`
	Title   string `json:"title,omitempty"`
	Blocked bool   `json:"blocked,omitempty"`
	Machine string `json:"machine,omitempty"`
	Origin
}

// Attention is one task a person needs to look at, with the reason.
type Attention struct {
	Issue   string `json:"issue"`
	Reason  string `json:"reason,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Machine string `json:"machine,omitempty"`
	Title   string `json:"title,omitempty"`
	Repo    string `json:"repo,omitempty"`
	// Parts is the smaller tasks proposed for one that was stopped as too big.
	Parts []string `json:"parts,omitempty"`
	Origin
}

// HistoryItem is one finished run in the Queues history.
type HistoryItem struct {
	Issue     string `json:"issue"`
	Title     string `json:"title,omitempty"`
	Outcome   string `json:"outcome,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// QueuesReport is the typed view of the Queues domain.
type QueuesReport struct {
	Header
	Runs      []QueueRun    `json:"runs,omitempty"`
	Queue     []QueueItem   `json:"queue,omitempty"`
	Attention []Attention   `json:"attention,omitempty"`
	History   []HistoryItem `json:"history,omitempty"`
	// OfflineHosts is the configured other machines that could not be read (additive).
	OfflineHosts []string `json:"offline_hosts,omitempty"`
	// Merged is how many run daemons were read into this report, when more than one; Summary says so.
	Merged int `json:"-"`
}

// BoardChannel is a place on the board where threads are posted.
type BoardChannel struct {
	Path     string `json:"path"`
	Threads  int    `json:"threads,omitempty"`
	Messages int    `json:"messages,omitempty"`
}

// BoardMessage is one post: who wrote it, when, and what it says.
type BoardMessage struct {
	ID      string `json:"id"`
	Channel string `json:"channel,omitempty"`
	Author  string `json:"author,omitempty"`
	At      string `json:"at,omitempty"`
	Text    string `json:"text,omitempty"`
	// Cut: the board's text was longer than BoardMaxText and ends here.
	Cut bool `json:"cut,omitempty"`
}

// BoardThread is a root message with its reply count and its latest reply.
type BoardThread struct {
	Root    BoardMessage  `json:"root"`
	Replies int           `json:"replies"`
	Last    *BoardMessage `json:"last,omitempty"`
}

// BoardTask is a thread agents are to do: a state the board keeps, and who holds it.
type BoardTask struct {
	ID       string `json:"id"`
	Channel  string `json:"channel,omitempty"`
	Text     string `json:"text,omitempty"`
	State    string `json:"state"`
	Claimant string `json:"claimant,omitempty"`
	Until    string `json:"until,omitempty"`
	// Cut: the board's text was longer than BoardMaxText and ends here.
	Cut bool `json:"cut,omitempty"`
}

// BoardReport is the Board domain: a message board for agents. It is bounded by the provider
// (a few channels, a few recent threads, one page of open tasks), not a full mirror.
type BoardReport struct {
	Header
	Channels []BoardChannel `json:"channels,omitempty"`
	Threads  []BoardThread  `json:"threads,omitempty"`
	Tasks    []BoardTask    `json:"tasks,omitempty"`
	// Truncated says what the bounded read left out (more channels, threads of other channels,
	// more tasks). It is not a failure and does not make the domain degraded.
	Truncated string `json:"truncated,omitempty"`
}

// DomainsReport is the additive `domains` section of `status --json`.
type DomainsReport struct {
	Board  BoardReport  `json:"board"`
	Tasks  TasksReport  `json:"tasks"`
	Leases LeasesReport `json:"leases"`
	Queues QueuesReport `json:"queues"`
	// Agents is the running coding agents, merged from every feed. Additive.
	Agents AgentsReport `json:"agents"`
	// Workspace is where items live as terminal sessions, from the optional workspace
	// provider. Additive: omitted when there is no provider or nothing to report.
	Workspace *WorkspaceReport `json:"workspace,omitempty"`
}

// Providers. A module opts into a domain by implementing the interface; the provider fills
// the body and Header.Source, core fills the rest of the Header. A future provider (for
// example a graph-insights one) plugs in the same way.
type (
	TaskProvider interface {
		Tasks(context.Context) (TasksReport, error)
	}
	LeaseProvider interface {
		Leases(context.Context) (LeasesReport, error)
	}
	QueueProvider interface {
		Queues(context.Context) (QueuesReport, error)
	}
	BoardProvider interface {
		Board(context.Context) (BoardReport, error)
	}
)

// HowToConnectBoardDegraded is the hint for a Board read that failed although the tool is there.
const HowToConnectBoardDegraded = "Check board_url and the network, then press r."

// HowToConnectDegraded is the hint for any other domain whose read failed although the tool is
// there: the tool is fine, so there is nothing to set up.
const HowToConnectDegraded = "Press r to read again; abacus doctor shows the details."

// degradedHint is the hint under a failed read of a present provider.
func degradedHint(d DomainID) string {
	if d == DomainBoard {
		return HowToConnectBoardDegraded
	}
	return HowToConnectDegraded
}

func header(d DomainID) Header { return Header{Domain: d, Title: d.Title()} }

// notConnected builds the header for a domain with no usable provider. With no reason the header
// says what the domain needs, in domain words, as its how-to-connect, and names no tool.
func notConnected(d DomainID, reason string) Header {
	h := header(d)
	h.State = NotConnected
	if reason == "" {
		h.HowToConnect = DomainProblem(d, "")
		return h
	}
	h.Reason, h.HowToConnect = Sanitize(reason), howToConnectFor(d, reason)
	return h
}

// absentReason is what a domain shows for an absent add-on provider: the domain's own sentence,
// never the tool's. An add-on that backs no domain keeps its tool sentence.
func absentReason(tool, detail string) string {
	if d, ok := domainOfTool(tool); ok {
		return DomainProblem(d, RefusedReason(detail))
	}
	return addonWhat(tool, RefusedReason(detail))
}

// pick finds the provider for a domain. It returns the first ready module that implements
// it; otherwise the reason the best candidate is unusable ("" when there is none at all).
func pick[P any](entries []Entry) (p P, reason string, ok bool) {
	for _, e := range entries {
		prov, is := e.Module.(P)
		if !is {
			continue
		}
		switch e.Detection.State {
		case Ready:
			return prov, "", true
		case Absent:
			if id := e.Module.ID(); reason == "" && IsAddonTool(id) {
				reason = absentReason(id, e.Detection.Detail)
			}
		default:
			if reason == "" {
				reason = fmt.Sprintf("provider %s: %s", e.Detection.State, e.Detection.Detail)
			}
		}
	}
	return p, reason, false
}

// finish turns a provider read into a header. A reduced source, a failed read or a Reason
// (for example demo data, or a missing history) make the domain degraded.
func finish(d DomainID, h Header, err error) Header {
	if g, ok := AsNeedsSetup(err); ok {
		out := header(d)
		out.State, out.Reason, out.Setup = NeedsSetup, Sanitize(g.CLILine()), &g
		return out
	}
	var nc *NotConnectedError
	if errors.As(err, &nc) {
		out := header(d)
		out.State, out.Reason, out.HowToConnect = NotConnected, Sanitize(nc.Reason), Sanitize(nc.HowToConnect)
		if nc.Reason == "" {
			out.Reason = DomainProblem(d, "")
		}
		return out
	}
	if err != nil {
		out := header(d)
		out.State, out.Reason, out.HowToConnect = Degraded, Sanitize(err.Error()), degradedHint(d)
		return out
	}
	h.Domain, h.Title, h.State = d, d.Title(), Connected
	h.Source, h.Reason = Sanitize(h.Source), Sanitize(h.Reason)
	if (h.Source != "" && h.Source != SourceLive && h.Source != SourceSnapshot) || h.Reason != "" {
		h.State = Degraded
	}
	return h
}

// readDomain is the one read for every domain: find the provider, call it, shape the header.
// With no usable provider the body is empty and the header says not-connected.
func readDomain[P, B any](ctx context.Context, entries []Entry, d DomainID, call func(P, context.Context) (B, error), hdr func(*B) *Header, sum func(B) string) B {
	var body B
	p, why, ok := pick[P](entries)
	if !ok {
		*hdr(&body) = notConnected(d, why)
		return body
	}
	body, err := recoveredRead(func() (B, error) { return call(p, ctx) })
	if err != nil {
		var empty B
		*hdr(&empty) = finish(d, Header{}, err)
		return empty
	}
	h := hdr(&body)
	*h = finish(d, *h, nil)
	h.Summary = sum(body)
	return body
}

// Count is "N thing" with the noun in its singular for exactly one: Count(1, "cycle", "cycles").
func Count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Summarize is the one-line summary shown in the overview.
func (r TasksReport) Summarize() string {
	c := r.Counts
	s := fmt.Sprintf("%s: %d open, %d in progress, %d blocked, %d ready", Count(c.Total, "task", "tasks"), c.Open, c.InProgress, c.Blocked, c.Ready)
	if r.TotalOnly {
		s = Count(c.Total, "task", "tasks") + " (abacus status has the breakdown)"
	}
	if n := len(r.Unreadable); n > 0 {
		s += fmt.Sprintf(" (%s could not be read: abacus workspaces --unreadable lists them and what to do)", Count(n, "project", "projects"))
	}
	return s
}

// Summarize is the one-line summary shown in the overview.
func (r LeasesReport) Summarize() string {
	held, stale, free := r.counts()
	return fmt.Sprintf("%d held, %d stale, %d free", held, stale, free)
}

// Summarize is the one-line summary shown in the overview.
func (r QueuesReport) Summarize() string {
	if r.Source == SourceTracker { // the tracker subset has no queue to count
		return fmt.Sprintf("%d runs, %d need attention (%s, no live daemon)", len(r.Runs), len(r.Attention), SourceTracker)
	}
	s := fmt.Sprintf("%d runs, %d queued, %d need attention", len(r.Runs), len(r.Queue), len(r.Attention))
	if r.Merged > 1 {
		s += fmt.Sprintf(" (%d run daemons merged)", r.Merged)
	}
	return s
}

// Summarize is the one-line summary shown in the overview.
func (r BoardReport) Summarize() string {
	return fmt.Sprintf("%s, %s, %s", Count(len(r.Channels), "channel", "channels"), Count(len(r.Threads), "recent thread", "recent threads"), Count(len(r.Tasks), "open task", "open tasks"))
}

// Summarize is the one-line summary shown in the overview.
func (r InsightsReport) Summarize() string {
	return fmt.Sprintf("%d actionable, %d blocked, %s", r.TotalActionable, r.TotalBlocked, Count(len(r.Cycles), "cycle", "cycles"))
}

// Line is the one-line run summary every front-end shows.
func (r QueueRun) Line() string {
	orQ := func(s string) string {
		if s == "" {
			return "?"
		}
		return s
	}
	s := fmt.Sprintf("%s  %s  %s", r.Issue, orQ(string(r.State)), orQ(r.Phase))
	if r.Stalled {
		s += "  (stalled)"
	}
	return s
}

func (r LeasesReport) counts() (held, stale, free int) {
	for _, l := range r.Leases {
		switch l.State {
		case LeaseHeld:
			held++
		case LeaseStale:
			stale++
		case LeaseFree:
			free++
		}
	}
	return
}

// Expiry is when a lease expires: the hub's time, or "?" for a held lease it gave no time for.
func (l Lease) Expiry() string {
	if l.ExpiresAt == "" && l.State == LeaseHeld {
		return "?"
	}
	return l.ExpiresAt
}

// Until is how long a held lease has left (negative once past) at now; ok is false when the
// lease has no readable expiry. The provider reports no acquisition time, so there is no age.
func (l Lease) Until(now time.Time) (d time.Duration, ok bool) {
	t, err := time.Parse(time.RFC3339, l.ExpiresAt)
	if err != nil {
		return 0, false
	}
	return t.Sub(now), true
}

// Detail is the lease's one-line description, shared by every front-end.
func (l Lease) Detail() string {
	switch l.State {
	case LeaseHeld:
		return "by " + l.Holder + " (expires " + l.Expiry() + ")"
	case LeaseStale:
		return "(last holder " + l.Holder + ")"
	}
	return ""
}

// Tone is the lease's severity.
func (l Lease) Tone() Tone {
	switch l.State {
	case LeaseHeld:
		return ToneInfo
	case LeaseStale:
		return ToneWarn
	case LeaseFree:
		return ToneOK
	}
	return ToneMuted
}

// Status shapes the report as a module Status: summary, typed rows and the plain lines. A live
// source is not a badge, so Source is set only for a reduced one.
func (r LeasesReport) Status() Status {
	st := Status{Summary: r.Summarize()}
	if r.Source != "" && r.Source != SourceLive {
		st.Source = r.Source
	}
	for _, l := range r.Leases {
		row := Row{Resource: l.Resource, State: string(l.State), Tone: l.Tone(), Detail: l.Detail()}
		line := row.Resource + "  " + row.State
		if row.Detail != "" {
			line += " " + row.Detail
		}
		st.Lines, st.Rows = append(st.Lines, line), append(st.Rows, row)
	}
	return st
}

func tasksHdr(b *TasksReport) *Header   { return &b.Header }
func leasesHdr(b *LeasesReport) *Header { return &b.Header }
func queuesHdr(b *QueuesReport) *Header { return &b.Header }
func boardHdr(b *BoardReport) *Header   { return &b.Header }

func (r *DomainsReport) readTasks(ctx context.Context, entries []Entry) {
	r.Tasks = readDomain(ctx, entries, DomainTasks, func(p TaskProvider, c context.Context) (TasksReport, error) { return p.Tasks(c) }, tasksHdr, TasksReport.Summarize)
}

func (r *DomainsReport) readLeases(ctx context.Context, entries []Entry) {
	r.Leases = readDomain(ctx, entries, DomainLeases, func(p LeaseProvider, c context.Context) (LeasesReport, error) { return p.Leases(c) }, leasesHdr, LeasesReport.Summarize)
	if r.Leases.Leases == nil { // [] not null, whatever the state
		r.Leases.Leases = []Lease{}
	}
}

func (r *DomainsReport) readQueues(ctx context.Context, entries []Entry) {
	r.Queues = readDomain(ctx, entries, DomainQueues, func(p QueueProvider, c context.Context) (QueuesReport, error) { return p.Queues(c) }, queuesHdr, QueuesReport.Summarize)
}

func (r *DomainsReport) readBoard(ctx context.Context, entries []Entry) {
	r.Board = readDomain(ctx, entries, DomainBoard, func(p BoardProvider, c context.Context) (BoardReport, error) { return p.Board(c) }, boardHdr, BoardReport.Summarize)
}

// ProbeTimeout bounds each of the smaller probes (Leases, Queues, Board, Agents) of one report, so one slow
// probe costs its own area a warning and not the whole command. Tasks has the caller's own deadline.
var ProbeTimeout = 8 * time.Second

// readIndependent reads the five domains side by side: they are separate tools, so the report takes as long
// as the slowest probe instead of the sum. A probe that runs out of time is that area's degraded line.
// afterCore, when not nil, runs as soon as Tasks, Leases, Queues and Agents are in (Board may still be running).
func (r *DomainsReport) readIndependent(ctx context.Context, entries []Entry, afterCore func()) {
	probe := func(f func(context.Context)) func() {
		return func() {
			pctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
			defer cancel()
			f(pctx)
		}
	}
	var wg, lead sync.WaitGroup
	for _, f := range []func(){
		func() { r.readTasks(ctx, entries) },
		probe(func(c context.Context) { r.readLeases(c, entries) }),
		probe(func(c context.Context) { r.readQueues(c, entries) }),
		probe(func(c context.Context) { r.Agents = ReadAgents(c, entries) }),
	} {
		wg.Add(1)
		lead.Add(1)
		go func() { defer wg.Done(); defer lead.Done(); f() }()
	}
	// The board lands in its own report until every read is in: afterCore reads r while it may still be running.
	var late DomainsReport
	wg.Add(1)
	go func() { defer wg.Done(); probe(func(c context.Context) { late.readBoard(c, entries) })() }()
	lead.Wait()
	if afterCore != nil {
		afterCore()
	}
	wg.Wait()
	r.Board = late.Board
}

// ReadDomain reads one domain only (and its insights, for Tasks): a single-domain
// command must not run the other providers. The other domains are left empty.
func ReadDomain(ctx context.Context, entries []Entry, id DomainID) DomainsReport {
	var r DomainsReport
	r.Leases.Leases = []Lease{}
	switch id {
	case DomainTasks:
		r.readTasks(ctx, entries)
		ins := readInsightsFor(ctx, entries, r.Tasks)
		r.Tasks.Insights = &ins
	case DomainBoard:
		r.readBoard(ctx, entries)
	case DomainLeases:
		r.readLeases(ctx, entries)
	case DomainQueues:
		r.readQueues(ctx, entries)
	case DomainAgents:
		r.Agents = ReadAgents(ctx, entries)
	}
	return r
}

// ReadDomains reads every domain from the detected modules. A domain nobody provides is
// returned as not-connected with how to connect; it never disappears.
func ReadDomains(ctx context.Context, entries []Entry) DomainsReport {
	var r DomainsReport
	var (
		waitWorkspace func() *WorkspaceReport
		ins           InsightsReport
		insWG         sync.WaitGroup
	)
	r.readIndependent(ctx, entries, func() {
		waitWorkspace = startWorkspaceRead(ctx, entries, WorkspaceItems(r)) // overlaps the board
		insWG.Add(1)
		go func() {
			defer insWG.Done()
			ins = readInsightsFor(ctx, entries, r.Tasks) // overlaps board and workspace reads
		}()
	})
	insWG.Wait()
	r.Tasks.Insights = &ins
	r.Workspace = waitWorkspace()
	return r
}

// readInsightsFor reads insights for a tracker already read as tasks: with no tasks it says
// "no tasks yet" and does not run the analysis.
func readInsightsFor(ctx context.Context, entries []Entry, tasks TasksReport) InsightsReport {
	if tasks.State == Connected && tasks.Counts.Total == 0 {
		return EmptyInsights()
	}
	p, why, _ := pick[InsightsProvider](entries)
	return ReadInsights(ctx, p, why)
}

// ReadInsights reads graph insights from p. A nil p is "not connected" (whyNot says why the
// provider is unusable, if it was found). A failed read is degraded; a partial one (Reason set)
// is degraded too; the header is always the Insights one so every front-end shows it the same.
func ReadInsights(ctx context.Context, p InsightsProvider, whyNot string) InsightsReport {
	h := Header{Domain: DomainTasks, Title: "Insights"}
	if p == nil {
		h.State, h.Reason, h.HowToConnect = NotConnected, Sanitize(whyNot), HowToConnectInsightsUI()
		return InsightsReport{Header: h}
	}
	body, err := recoveredRead(func() (InsightsReport, error) { return p.Insights(ctx) })
	if errors.Is(err, ErrInsightsPerProject) {
		h.State, h.Summary = Connected, InsightsPerProjectNote
		return InsightsReport{Header: h, Empty: true}
	}
	if err != nil {
		h.State, h.Reason = Degraded, InsightsUnavailable
		return InsightsReport{Header: h}
	}
	body.Header.Domain, body.Header.Title = DomainTasks, "Insights"
	body.Header.Source, body.Header.Reason = Sanitize(body.Header.Source), Sanitize(body.Header.Reason)
	body.Header.State = Connected
	if body.Header.Reason != "" {
		body.Header.State = Degraded
	}
	// A provider may leave a short note in Summary (the library engine's export age); it rides
	// after the counts.
	note := Sanitize(body.Header.Summary)
	body.Header.Summary = body.Summarize()
	if note != "" {
		body.Header.Summary += " (" + note + ")"
	}
	return body
}

// Providers is what a front-end needs to drive each domain lazily: the provider for each
// domain (nil when none is usable) and, for the others, the not-connected header to show.
type Providers struct {
	Tasks TaskProvider
	// Source reads the whole tracker for the Tasks list and detail; nil means only the compact
	// summary is available.
	Source TaskSource
	// Projects lists and reads every tracker for the global view; nil when the provider has no such ability.
	Projects ProjectSource
	// History reads one task's event log; Fingerprint is the cheap change check behind live refresh;
	// Switcher re-points Tasks at another tracker. Each is nil when the provider has no such ability.
	History     TaskHistorySource
	Fingerprint TaskFingerprinter
	Switcher    TrackerSwitcher
	Leases      LeaseProvider
	Queues      QueueProvider
	Board       BoardProvider
	Writer      TaskWriter // the module that can write tasks, if any
	// BoardWriter is the module that can post and reply to the board, if any.
	BoardWriter BoardWriter
	Reader      TaskReader // re-reads one task before a write is confirmed
	// Insights is the graph-analysis provider; nil means insights are not connected.
	Insights    InsightsProvider
	InsightsWhy string // why a found insights provider is unusable ("" when none was found)
	// Workspace is the optional terminal-workspace provider; nil means none is usable.
	Workspace WorkspaceProvider
	// Placer, Capturer and Watcher are the workspace provider's optional write, terminal-read and
	// live-feed capabilities; nil when it has none (or there is no provider).
	Placer   WorkspaceActor
	Capturer WorkspaceCapturer
	Watcher  WorkspaceWatcher
	// Guiders are the ready providers that can say their domain needs setup.
	Guiders map[DomainID]Guider
	Missing map[DomainID]Header
}

// ResolveProviders maps detected modules to domains exactly as ReadDomains does.
func ResolveProviders(entries []Entry) Providers {
	p := Providers{Missing: map[DomainID]Header{}, Guiders: map[DomainID]Guider{}}
	for _, e := range ReadyOnly(entries) {
		if g, ok := e.Module.(Guider); ok {
			p.Guiders[g.Domain()] = g
		}
	}
	var why string
	var ok bool
	if p.Tasks, why, ok = pick[TaskProvider](entries); !ok {
		p.Missing[DomainTasks] = notConnected(DomainTasks, why)
	}
	if p.Leases, why, ok = pick[LeaseProvider](entries); !ok {
		p.Missing[DomainLeases] = notConnected(DomainLeases, why)
	}
	if p.Queues, why, ok = pick[QueueProvider](entries); !ok {
		p.Missing[DomainQueues] = notConnected(DomainQueues, why)
	}
	if p.Board, why, ok = pick[BoardProvider](entries); !ok {
		p.Missing[DomainBoard] = notConnected(DomainBoard, why)
	}
	p.Source, _, _ = pick[TaskSource](entries)
	p.Projects, _, _ = pick[ProjectSource](entries)
	p.History, _, _ = pick[TaskHistorySource](entries)
	p.Fingerprint, _, _ = pick[TaskFingerprinter](entries)
	p.Switcher, _, _ = pick[TrackerSwitcher](entries)
	p.Writer, _, _ = pick[TaskWriter](entries)
	p.BoardWriter, _, _ = pick[BoardWriter](entries)
	p.Reader, _, _ = pick[TaskReader](entries)
	p.Insights, p.InsightsWhy, _ = pick[InsightsProvider](entries)
	p.Workspace, _, _ = pick[WorkspaceProvider](entries)
	if p.Workspace != nil {
		p.Placer, _ = p.Workspace.(WorkspaceActor)
		p.Capturer, _ = p.Workspace.(WorkspaceCapturer)
		p.Watcher, _ = p.Workspace.(WorkspaceWatcher)
	}
	return p
}

// readFailed reports a header from a failed provider read (empty body, how-to-connect set), as
// opposed to a degraded read that still has data.
func (h Header) readFailed() bool { return h.State == Degraded && h.HowToConnect != "" }

// statusFromDomains is a provider module's Status taken from an already-read domain, so one
// `status` run reads each provider once. ok is false for a module that provides no domain.
func statusFromDomains(m Module, d DomainsReport) (Status, bool) {
	var h Header
	var st Status
	switch m.(type) {
	case TaskProvider:
		h, st = d.Tasks.Header, Status{Summary: d.Tasks.Summary}
	case LeaseProvider:
		h, st = d.Leases.Header, d.Leases.Status()
	case QueueProvider:
		h, st = d.Queues.Header, Status{Summary: d.Queues.Summary}
		for _, x := range d.Queues.Runs {
			st.Lines = append(st.Lines, x.Line())
		}
		if d.Queues.Source == SourceTracker {
			st.Source = SourceTracker
		}
	case BoardProvider:
		h, st = d.Board.Header, Status{Summary: d.Board.Summary, Source: d.Board.Source}
		if h.State == NotConnected { // the Board's own words for how to connect, as its Status gives them
			return Status{Unavailable: h.Reason, HowToConnect: h.HowToConnect}, true
		}
	case InsightsProvider:
		if d.Tasks.Insights == nil {
			return Status{}, false
		}
		h, st = d.Tasks.Insights.Header, Status{Summary: d.Tasks.Insights.Summary, Source: SourceGraph}
	default:
		return Status{}, false
	}
	if h.State == NotConnected || h.State == NeedsSetup || h.readFailed() {
		return Status{Unavailable: h.Reason}, true
	}
	return st, true
}

// FleetStatusReport is the `status` report: the fleet domains, read once, plus each ready
// module's status taken from them (a module that provides no domain keeps its own Status).
func FleetStatusReport(ctx context.Context, version string, entries []Entry) Report {
	r := newReport(version)
	dom := ReadDomains(ctx, entries)
	r.Domains = &dom
	for _, e := range present(entries) {
		m := base(e)
		if e.Detection.State == Ready {
			st, ok := statusFromDomains(e.Module, dom)
			if !ok {
				st = e.Module.Status(ctx)
			}
			m.Status = &st
		}
		r.Modules = append(r.Modules, m)
	}
	return r
}
