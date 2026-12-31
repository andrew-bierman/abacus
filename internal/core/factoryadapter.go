package core

import (
	"cmp"
	"slices"
	"strings"
)

// MergeAdapterReads replaces the run-derived parts of snap with an adapter's
// lanes and attention (factory.v1). Adapter lanes own the run-kind items of
// their hosts; adapter attention replaces base items with the same
// kind/id/host key. Agent, task, quota and unreachable items the adapter
// does not know about are kept, and events are untouched: the adapter
// reports no events yet. Lane counts are recomputed from the merged items
// with the same rules BuildFactorySnapshot uses.
func MergeAdapterReads(snap FactorySnapshot, lanes FactoryLanesDoc, attn FactoryAttentionDoc) FactorySnapshot {
	adapterHosts := map[string]bool{}
	for _, lane := range lanes.Lanes {
		if lane.Host != "" {
			adapterHosts[strings.ToLower(lane.Host)] = true
		}
	}
	for i := range snap.Lanes {
		if !adapterHosts[strings.ToLower(snap.Lanes[i].Host)] {
			continue
		}
		var kept []FactoryLaneItem
		for _, it := range snap.Lanes[i].Items {
			if it.Kind != "run" {
				kept = append(kept, it)
			}
		}
		snap.Lanes[i].Items = kept
	}
	for _, lane := range lanes.Lanes {
		if lane.Host == "" {
			continue
		}
		found := false
		for i := range snap.Lanes {
			if strings.EqualFold(snap.Lanes[i].Host, lane.Host) {
				snap.Lanes[i].Items = append(snap.Lanes[i].Items, lane.Items...)
				found = true
				break
			}
		}
		if !found {
			snap.Lanes = append(snap.Lanes, lane)
		}
	}
	for i := range snap.Lanes {
		sortLaneItems(&snap.Lanes[i])
		recomputeLaneCounts(&snap.Lanes[i])
	}

	seen := map[string]bool{}
	for _, it := range attn.Attention {
		seen[attentionKey(it)] = true
	}
	var kept []FactoryAttentionItem
	for _, it := range snap.Attention {
		if !seen[attentionKey(it)] {
			kept = append(kept, it)
		}
	}
	snap.Attention = append(kept, attn.Attention...)
	snap.NeedsYouCount = len(snap.Attention)
	snap.HostCount = len(snap.Lanes)
	runs, agents := 0, 0
	for _, l := range snap.Lanes {
		for _, it := range l.Items {
			if it.Kind == "agent" {
				agents++
			} else {
				runs++
			}
		}
	}
	snap.TotalRuns, snap.TotalAgents = runs, agents
	return snap
}

func attentionKey(it FactoryAttentionItem) string {
	return it.Kind + "\x00" + strings.ToLower(it.ID) + "\x00" + strings.ToLower(it.Host)
}

func sortLaneItems(lane *FactoryHostLane) {
	slices.SortStableFunc(lane.Items, func(a, b FactoryLaneItem) int {
		if a.Stalled != b.Stalled {
			if a.Stalled {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(laneKindOrder(a.Kind), laneKindOrder(b.Kind)), strings.Compare(a.ID, b.ID))
	})
}

func recomputeLaneCounts(lane *FactoryHostLane) {
	lane.ActiveCount, lane.BlockedCount, lane.StalledCount = 0, 0, 0
	for _, it := range lane.Items {
		switch {
		case it.Stalled:
			lane.StalledCount++
		case it.Kind == "agent":
			if it.State == string(AgentWaiting) || it.State == string(AgentError) {
				lane.BlockedCount++
			} else {
				lane.ActiveCount++
			}
		case it.Kind == "task":
			if strings.EqualFold(it.State, "blocked") {
				lane.BlockedCount++
			} else {
				lane.ActiveCount++
			}
		case it.State == string(RunFailed) || it.State == string(RunDeferred):
			lane.BlockedCount++
		case it.State != string(RunSettled) && it.State != string(RunCanceled):
			lane.ActiveCount++
		}
	}
}
