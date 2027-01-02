package core

import (
	"strings"
	"time"
)

// QueuesReportFromAdapter builds the Queues domain report from one
// factory.v1 adapter's reads (runs, queue, history, attention). It is the
// only factory read path when an adapter is configured: the adapter is read
// once, and BuildFactorySnapshot derives lanes and attention from the report
// (stalled/failed runs and blocked queue rows are derived there, so only
// needs-input attention items are carried here).
func QueuesReportFromAdapter(runs FactoryRunsDoc, queue FactoryQueueDoc, history FactoryHistoryDoc, attn FactoryAttentionDoc) QueuesReport {
	r := QueuesReport{Header: Header{Source: SourceLive}}
	for _, run := range runs.Runs {
		r.Runs = append(r.Runs, QueueRun{
			Issue: Sanitize(run.ID), State: ParseRunState(run.State),
			Phase: Sanitize(run.Phase), Machine: Sanitize(run.Machine),
			Stalled: run.Stalled, Workflow: Sanitize(run.Workflow),
		})
	}
	for _, q := range queue.Queue {
		r.Queue = append(r.Queue, QueueItem{
			ID: Sanitize(q.ID), Title: Sanitize(q.Title), Blocked: q.Blocked,
			Machine: Sanitize(q.Machine),
		})
	}
	for _, h := range history.History {
		outcome := Sanitize(h.Outcome)
		if outcome == "" {
			outcome = Sanitize(h.Phase)
		}
		r.History = append(r.History, HistoryItem{
			Issue: Sanitize(h.ID), Title: Sanitize(h.Title),
			Outcome: outcome, UpdatedAt: Sanitize(h.UpdatedAt),
		})
	}
	for _, a := range attn.Attention {
		if !strings.EqualFold(strings.TrimSpace(a.Kind), "needs-input") {
			continue
		}
		r.Attention = append(r.Attention, Attention{
			Issue: Sanitize(a.ID), Reason: Sanitize(a.Reason),
			Detail: Sanitize(a.Detail), Machine: Sanitize(a.Host),
		})
	}
	return r
}

// FactoryInputFromAdapter builds a FactoryInput from one adapter's reads,
// including the age/actor/since/blocker maps BuildFactorySnapshot reads.
// The TUI's adapter path uses it; the CLI builds the same report through
// QueuesReportFromAdapter and lets BuildFactorySnapshot derive the rest.
func FactoryInputFromAdapter(runs FactoryRunsDoc, queue FactoryQueueDoc, history FactoryHistoryDoc, attn FactoryAttentionDoc, now time.Time) FactoryInput {
	in := FactoryInput{Queues: QueuesReportFromAdapter(runs, queue, history, attn), Now: now,
		AttentionSince: map[string]string{}, QueueBlockers: map[string][]string{}}
	if len(runs.Runs) > 0 {
		in.RunAge = make(map[string]string, len(runs.Runs))
		in.RunActor = make(map[string]string, len(runs.Runs))
		for _, r := range runs.Runs {
			if r.LastEventAge != "" {
				in.RunAge[r.ID] = Sanitize(r.LastEventAge)
			}
			if r.Actor != "" {
				in.RunActor[r.ID] = Sanitize(r.Actor)
			}
		}
	}
	for _, a := range attn.Attention {
		if a.Kind == "needs-input" && a.Since != "" {
			in.AttentionSince[a.ID] = Sanitize(a.Since)
		}
	}
	for _, q := range queue.Queue {
		if len(q.Blockers) > 0 {
			ids := make([]string, 0, len(q.Blockers))
			for _, b := range q.Blockers {
				if b.ID != "" {
					ids = append(ids, Sanitize(b.ID))
				}
			}
			if len(ids) > 0 {
				in.QueueBlockers[q.ID] = ids
			}
		}
	}
	return in
}
