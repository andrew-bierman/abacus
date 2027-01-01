package tui

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The Queues tab's view, read through the factory.v1 adapter (or the
// registry's Queues provider when no adapter is configured). It mirrors the
// shape the tab renders; no adapters/lambe/module type reaches this package.

type queueRun struct {
	Issue        string `json:"issue"`
	Session      string `json:"session"`
	Attempt      int    `json:"attempt"`
	State        string `json:"state"`
	LastEventAge string `json:"last_event_age"`
	Phase        string `json:"phase"`
	Workflow     string `json:"workflow"`
	Machine      string `json:"machine"`
	Actor        string `json:"actor"`
	Stalled      bool   `json:"stalled"`
}

func (r queueRun) RunState() core.RunState { return core.ParseRunState(r.State) }

type queueBlocker struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type queueRow struct {
	ID       string         `json:"id"`
	Title    string         `json:"title"`
	Blocked  bool           `json:"blocked"`
	Blockers []queueBlocker `json:"blockers"`
}

type queueHistory struct {
	Issue     string `json:"issue"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Phase     string `json:"phase"`
	Outcome   string `json:"outcome"`
	Attempt   int    `json:"attempt"`
	UpdatedAt string `json:"updated_at"`
}

type queueAttention struct {
	Issue, Reason, Detail, Since, Machine string
}

type queuesView struct {
	Runs       []queueRun
	QueueRows  []queueRow
	History    []queueHistory
	Attention  []queueAttention
	Source     string // sourceTracker when only the tracker subset was read
	QueueErr   string
	HistoryErr string
	Skipped    int
	Daemons    int
	SkippedErr string
	Offline    []string
	Notes      []string
}

const sourceTracker = "tracker subset"

var errNoDaemon = errors.New("no live daemon found (state API disabled or daemon not running)")

const noDaemonReason = "The supervisor is not running, so there are no live runs or queue to show."

const queuesStartHint = "Start it yourself with: lambe run  (abacus never starts it for you). Its state API must be on to show live runs."

// queuesReaderFor is the Queues tab's read: demo fixtures, else the factory
// adapter when one is resolved, else the registry's Queues provider.
func queuesReaderFor(entries []core.Entry, adapterArgv []string) func(context.Context) (queuesView, error) {
	return func(ctx context.Context) (queuesView, error) {
		if isDemo(entries) {
			return demoQueuesView()
		}
		if len(adapterArgv) > 0 {
			if v, err := fetchAdapterQueuesView(ctx, adapterArgv); err == nil {
				return v, nil
			}
		}
		return queuesViewFromReport(core.ReadDomain(ctx, entries, core.DomainQueues).Queues), nil
	}
}

func fetchAdapterQueuesView(ctx context.Context, argv []string) (queuesView, error) {
	client := core.NewFactoryClient(argv)
	runs, err := client.Runs(ctx)
	if err != nil {
		return queuesView{}, errNoDaemon
	}
	queue, err := client.Queue(ctx)
	if err != nil {
		return queuesView{}, errNoDaemon
	}
	history, err := client.History(ctx)
	if err != nil {
		return queuesView{}, errNoDaemon
	}
	attn, err := client.Attention(ctx)
	if err != nil {
		return queuesView{}, errNoDaemon
	}
	v := queuesView{Daemons: 1}
	for _, r := range runs.Runs {
		v.Runs = append(v.Runs, queueRun{
			Issue: r.ID, Session: r.Session, Attempt: r.Attempt, State: r.State,
			LastEventAge: r.LastEventAge, Phase: r.Phase, Workflow: r.Workflow,
			Machine: r.Machine, Actor: r.Actor, Stalled: r.Stalled,
		})
	}
	for _, q := range queue.Queue {
		row := queueRow{ID: q.ID, Title: q.Title, Blocked: q.Blocked}
		for _, b := range q.Blockers {
			row.Blockers = append(row.Blockers, queueBlocker{ID: b.ID, Title: b.Title})
		}
		v.QueueRows = append(v.QueueRows, row)
	}
	for _, h := range history.History {
		v.History = append(v.History, queueHistory{
			Issue: h.ID, Title: h.Title, State: h.State, Phase: h.Phase,
			Outcome: h.Outcome, Attempt: h.Attempt, UpdatedAt: h.UpdatedAt,
		})
	}
	for _, a := range attn.Attention {
		if a.Kind == "needs-input" {
			v.Attention = append(v.Attention, queueAttention{
				Issue: a.ID, Reason: a.Reason, Detail: a.Detail, Since: a.Since, Machine: a.Host,
			})
		}
	}
	return v, nil
}

func queuesViewFromReport(rep core.QueuesReport) queuesView {
	v := queuesView{Source: rep.Source}
	for _, r := range rep.Runs {
		v.Runs = append(v.Runs, queueRun{
			Issue: r.Issue, State: string(r.State), Phase: r.Phase,
			Machine: r.Machine, Stalled: r.Stalled, Workflow: r.Workflow,
		})
	}
	for _, q := range rep.Queue {
		v.QueueRows = append(v.QueueRows, queueRow{ID: q.ID, Title: q.Title, Blocked: q.Blocked})
	}
	for _, h := range rep.History {
		v.History = append(v.History, queueHistory{Issue: h.Issue, Title: h.Title, Outcome: h.Outcome, UpdatedAt: h.UpdatedAt})
	}
	for _, a := range rep.Attention {
		v.Attention = append(v.Attention, queueAttention{Issue: a.Issue, Reason: a.Reason, Detail: a.Detail, Machine: a.Machine})
	}
	return v
}

//go:embed testdata/demo-queues/snapshot.json
var demoSnapshotJSON []byte

//go:embed testdata/demo-queues/queue.json
var demoQueueJSON []byte

//go:embed testdata/demo-queues/history.json
var demoHistoryJSON []byte

func demoQueuesView() (queuesView, error) {
	var snap struct {
		Runs       []queueRun `json:"runs"`
		NeedsHuman []struct {
			Issue, Reason, Detail, Since string
		} `json:"needs_human"`
	}
	var queue struct {
		Rows []queueRow `json:"rows"`
	}
	var history struct {
		Runs []queueHistory `json:"runs"`
	}
	if err := json.Unmarshal(demoSnapshotJSON, &snap); err != nil {
		return queuesView{}, err
	}
	if err := json.Unmarshal(demoQueueJSON, &queue); err != nil {
		return queuesView{}, err
	}
	if err := json.Unmarshal(demoHistoryJSON, &history); err != nil {
		return queuesView{}, err
	}
	v := queuesView{Runs: snap.Runs, QueueRows: queue.Rows, History: history.Runs}
	for _, nh := range snap.NeedsHuman {
		v.Attention = append(v.Attention, queueAttention{Issue: nh.Issue, Reason: nh.Reason, Detail: nh.Detail, Since: nh.Since})
	}
	return v, nil
}

// queuesViewReport is the typed Queues report of a view already read, for
// search: the same report the Queues domain prints, without the demo note.
func queuesViewReport(v queuesView) core.QueuesReport {
	r := core.QueuesReport{Header: core.Header{Source: core.SourceLive}}
	if v.Source == sourceTracker {
		r.Header.Source = core.SourceTracker
		r.Header.Reason = "no live daemon: showing the tracker's in-progress claims only"
	}
	for _, run := range v.Runs {
		r.Runs = append(r.Runs, core.QueueRun{
			Issue: run.Issue, State: run.RunState(), Phase: run.Phase,
			Machine: run.Machine, Stalled: run.Stalled, Workflow: run.Workflow,
		})
	}
	for _, q := range v.QueueRows {
		r.Queue = append(r.Queue, core.QueueItem{ID: q.ID, Title: q.Title, Blocked: q.Blocked})
	}
	for _, h := range v.History {
		outcome := h.Outcome
		if outcome == "" {
			outcome = h.Phase
		}
		r.History = append(r.History, core.HistoryItem{Issue: h.Issue, Title: h.Title, Outcome: outcome, UpdatedAt: h.UpdatedAt})
	}
	for _, a := range v.Attention {
		r.Attention = append(r.Attention, core.Attention{Issue: a.Issue, Reason: a.Reason, Detail: a.Detail, Machine: a.Machine})
	}
	return r
}
