package core

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// FactorySource is one adapter shown in the factory view beside the one that
// feeds Queues: its lanes and attention are merged in, and it is never written to.
type FactorySource struct {
	Name    string
	Command []string
}

// NewFactorySource names an adapter after what it reads: the word after
// "adapter" for a built-in (`abacus adapter omnigent`), else its program.
func NewFactorySource(command []string) FactorySource {
	name := BuiltinAdapter(command)
	if name == "" && len(command) > 0 {
		name = filepath.Base(command[0])
	}
	return FactorySource{Name: name, Command: command}
}

// BuiltinAdapter is the adapter a `<abacus> adapter NAME ...` command runs, or "".
func BuiltinAdapter(command []string) string {
	if len(command) >= 3 && command[1] == "adapter" {
		return command[2]
	}
	return ""
}

// FactorySourceRead is what one source answered, or why it could not be read.
type FactorySourceRead struct {
	Name      string
	Lanes     []FactoryHostLane
	Attention []FactoryAttentionItem
	Err       error
	// Partial says that Err is about a part: the rest was read, and is shown.
	Partial bool
}

// ReadFactorySource reads a source's lanes and attention. A verb the adapter
// does not claim is left out; any other failure is Err, never an empty answer.
func ReadFactorySource(ctx context.Context, src FactorySource) FactorySourceRead {
	c := NewFactoryClient(src.Command)
	var (
		wg              sync.WaitGroup
		lanes           FactoryLanesDoc
		attn            FactoryAttentionDoc
		laneErr, attErr error
	)
	wg.Add(2)
	go func() { defer wg.Done(); lanes, laneErr = c.Lanes(ctx) }()
	go func() { defer wg.Done(); attn, attErr = c.Attention(ctx) }()
	wg.Wait()
	r := FactorySourceRead{Name: src.Name, Lanes: lanes.Lanes, Attention: attn.Attention}
	if laneErr != nil && c.claims(ctx, "lanes", laneErr) {
		r.Err = laneErr
	} else if attErr != nil && c.claims(ctx, "attention", attErr) {
		r.Err = attErr
	}
	return r
}

// ReadFactorySources reads every source side by side, in the order given.
func ReadFactorySources(ctx context.Context, srcs []FactorySource) []FactorySourceRead {
	out := make([]FactorySourceRead, len(srcs))
	var wg sync.WaitGroup
	for i, s := range srcs {
		wg.Add(1)
		go func() { defer wg.Done(); out[i] = ReadFactorySource(ctx, s) }()
	}
	wg.Wait()
	return out
}

// FactoryInputReader is a Queues module that can say more for the factory view than its Queues
// report holds: how long each run has gone, who is on it, and what blocks a queued task.
type FactoryInputReader interface {
	FactoryInput(ctx context.Context, now time.Time) (FactoryInput, error)
}

// ReadFactoryQueues reads the Queues provider for the factory view. Its second result is a read
// that failed, to be merged so the screen says so; a supervisor that is simply not running is not one.
// The third is whether a supervisor answered.
func ReadFactoryQueues(ctx context.Context, entries []Entry, now time.Time) (FactoryInput, []FactorySourceRead, bool) {
	var failed []FactorySourceRead
	for _, e := range entries {
		r, ok := e.Module.(FactoryInputReader)
		if !ok || e.Detection.State == Absent {
			continue
		}
		in, err := r.FactoryInput(ctx, now)
		if err == nil {
			in.Queues.State = Connected
			if in.Unread != "" {
				failed = append(failed, FactorySourceRead{Name: e.Module.ID(), Err: errors.New(in.Unread), Partial: true})
			}
			return in, failed, true
		}
		var off *NotConnectedError
		if !errors.As(err, &off) {
			failed = append(failed, FactorySourceRead{Name: e.Module.ID(), Err: err})
		}
	}
	in := FactoryInput{Queues: ReadDomain(ctx, entries, DomainQueues).Queues}
	return in, failed, in.Queues.State == Connected
}

// FactorySourceError is the attention kind of a source that could not be read.
// It sorts first: everything below it is incomplete.
const FactorySourceError = "source-error"

// FactoryView is the whole factory view: what this machine runs, and what each source reads. An agent
// that is a session a source lists is counted there, where it has its title and page, and not here too.
func FactoryView(in FactoryInput, reads []FactorySourceRead) FactorySnapshot {
	listed := sessionsOf(reads)
	in.Agents.Agents = slices.DeleteFunc(slices.Clone(in.Agents.Agents), func(a Agent) bool { return listed[a.OuterSession] })
	return MergeFactorySources(BuildFactorySnapshot(in), reads)
}

// sessionsOf is the ids of the sessions the sources list.
func sessionsOf(reads []FactorySourceRead) map[string]bool {
	ids := map[string]bool{}
	for _, r := range reads {
		for _, l := range r.Lanes {
			for _, it := range l.Items {
				if it.Kind == "session" && it.ID != "" {
					ids[it.ID] = true
				}
			}
		}
	}
	return ids
}

// MergeFactorySources adds each source's lanes and attention to a snapshot. An
// item the snapshot already has on that host (same kind and id) is kept once.
func MergeFactorySources(snap FactorySnapshot, reads []FactorySourceRead) FactorySnapshot {
	if len(reads) == 0 {
		return snap
	}
	type itemKey struct{ host, kind, id string }
	low := strings.ToLower
	attnSeen := map[itemKey]bool{}
	for _, a := range snap.Attention {
		attnSeen[itemKey{low(a.Host), a.Kind, low(a.ID)}] = true
	}
	laneAt := map[string]int{}
	itemSeen := map[itemKey]bool{}
	snap.Lanes = slices.Clone(snap.Lanes)
	for i, l := range snap.Lanes {
		laneAt[low(l.Host)] = i
		for _, it := range l.Items {
			itemSeen[itemKey{low(l.Host), it.Kind, low(it.ID)}] = true
		}
	}
	snap.Attention = slices.Clone(snap.Attention)
	for _, r := range reads {
		if r.Err != nil {
			name := factoryHost(r.Name)
			reason := "could not read " + name
			if r.Partial {
				reason = "could not read all of " + name
			}
			snap.Attention = append(snap.Attention, FactoryAttentionItem{
				Kind: FactorySourceError, ID: name, Reason: reason,
				Detail: factoryHost(r.Err.Error()), Tone: ToneFail,
			})
		}
		for _, a := range r.Attention {
			a = cleanAttentionItem(a)
			k := itemKey{low(a.Host), a.Kind, low(a.ID)}
			if attnSeen[k] {
				continue
			}
			attnSeen[k] = true
			snap.Attention = append(snap.Attention, a)
		}
		for _, l := range r.Lanes {
			host := cmp.Or(factoryHost(l.Host), "local")
			i, ok := laneAt[low(host)]
			if !ok {
				i = len(snap.Lanes)
				laneAt[low(host)] = i
				snap.Lanes = append(snap.Lanes, FactoryHostLane{Host: host})
			}
			dst := &snap.Lanes[i]
			dst.Offline = dst.Offline || l.Offline
			dst.QuotaSummary = cmp.Or(dst.QuotaSummary, factoryHost(l.QuotaSummary))
			dst.SpendSummary = cmp.Or(dst.SpendSummary, factoryHost(l.SpendSummary))
			items := slices.Clip(dst.Items)
			for _, it := range l.Items {
				it = cleanLaneItem(it)
				it.Host = dst.Host
				k := itemKey{low(host), it.Kind, low(it.ID)}
				if itemSeen[k] { // counted where it was first read
					switch {
					case it.Stalled:
						l.StalledCount--
					case it.Tone == ToneFail || it.Tone == ToneWarn:
						l.BlockedCount--
					default:
						l.ActiveCount--
					}
					continue
				}
				itemSeen[k] = true
				items = append(items, it)
				if it.Kind == "agent" {
					snap.TotalAgents++
				} else {
					snap.TotalRuns++
				}
			}
			dst.Items = items
			dst.ActiveCount += max(l.ActiveCount, 0)
			dst.BlockedCount += max(l.BlockedCount, 0)
			dst.StalledCount += max(l.StalledCount, 0)
		}
	}
	slices.SortStableFunc(snap.Attention, func(a, b FactoryAttentionItem) int {
		return cmp.Compare(attentionPriority(a.Kind), attentionPriority(b.Kind))
	})
	slices.SortStableFunc(snap.Lanes, compareLanes)
	snap.NeedsYouCount = len(snap.Attention)
	snap.HostCount = len(snap.Lanes)
	return snap
}

func compareLanes(a, b FactoryHostLane) int {
	return cmp.Or(cmp.Compare(b.StalledCount, a.StalledCount), cmp.Compare(b.BlockedCount, a.BlockedCount),
		cmp.Compare(b.ActiveCount, a.ActiveCount), strings.Compare(a.Host, b.Host))
}

func cleanAttentionItem(a FactoryAttentionItem) FactoryAttentionItem {
	return FactoryAttentionItem{
		Kind: factoryHost(a.Kind), ID: factoryHost(a.ID), Title: factoryHost(a.Title), Host: factoryHost(a.Host),
		Reason: factoryHost(a.Reason), Detail: factoryHost(a.Detail), Since: factoryHost(a.Since),
		Tone: Tone(factoryHost(string(a.Tone))), URL: cleanWebURL(a.URL), Origin: cleanOrigin(a.Origin),
	}
}

func cleanLaneItem(it FactoryLaneItem) FactoryLaneItem {
	return FactoryLaneItem{
		Key: factoryHost(it.Key), Kind: factoryHost(it.Kind), ID: factoryHost(it.ID), Title: factoryHost(it.Title),
		Host: factoryHost(it.Host), Step: factoryHost(it.Step), State: factoryHost(it.State), Workflow: factoryHost(it.Workflow),
		Actor: factoryHost(it.Actor), Duration: factoryHost(it.Duration), Stalled: it.Stalled,
		Tone: Tone(factoryHost(string(it.Tone))), Detail: factoryHost(it.Detail), URL: cleanWebURL(it.URL), Origin: cleanOrigin(it.Origin),
	}
}

// cleanWebURL keeps an http(s) address and drops anything else.
func cleanWebURL(raw string) string {
	u := factoryHost(raw)
	if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
		return u
	}
	return ""
}

// Label is what to call an item on screen: a session's title, since its id says
// nothing, else the id.
func (it FactoryLaneItem) Label() string {
	if it.Kind == "session" && it.Title != "" {
		return it.Title
	}
	return it.ID
}

// Label is what to call an attention item on screen: its title when it has one, else the id.
func (a FactoryAttentionItem) Label() string { return cmp.Or(a.Title, a.ID) }
