package core

import (
	"context"
	"time"
)

// Entry pairs a module with its detection for this invocation.
type Entry struct {
	Module    Module
	Detection Detection
}

// RegistryMeta is what the app learned while building the registry that is not a module: the
// error from reading the global config (an unreadable file leaves settings empty while reads
// continue with a warning) and where the Tasks tracker and Board target came from.
// TrackerSource is ResolveTracker's source (flag, env, here, config, config-missing,
// workspace or none); BoardSource is the boardURL source (ABACUS_BOARD_URL,
// board_url (config), BOARD_URL or default).
type RegistryMeta struct {
	ConfigErr     error
	TrackerSource string
	BoardSource   string
}

// Registry holds compiled-in modules in a fixed order.
type Registry struct {
	mods []Module
	meta RegistryMeta
}

// NewRegistry returns a registry iterating modules in the given order.
func NewRegistry(mods ...Module) *Registry { return &Registry{mods: mods} }

// NewRegistryWithMeta returns a registry iterating modules in the given order, carrying the
// config error and target sources the app recorded (needed to gate writes when the global
// config could not be read).
func NewRegistryWithMeta(meta RegistryMeta, mods ...Module) *Registry {
	return &Registry{mods: mods, meta: meta}
}

// Meta returns the metadata the app recorded for this registry.
func (r *Registry) Meta() RegistryMeta { return r.meta }

// ConfigError returns core.LoadEffective's error when the global config could not be read, or
// nil when it could. Reads continue with empty settings; writes must not trust targets that did
// not come from a flag or environment variable.
func (r *Registry) ConfigError() error { return r.meta.ConfigErr }

// ConfigUnreadable reports whether the global config could not be read.
func (r *Registry) ConfigUnreadable() bool { return r.meta.ConfigErr != nil }

// TrackerSource names where the Tasks tracker came from (see TrackerChoice.Source).
func (r *Registry) TrackerSource() string { return r.meta.TrackerSource }

// BoardSource names where the Board target came from (ABACUS_BOARD_URL, board_url (config),
// BOARD_URL or default).
func (r *Registry) BoardSource() string { return r.meta.BoardSource }

// TrackerTargetExplicit reports whether the Tasks tracker came from --tracker (flag) or
// ABACUS_BD_DIR (env): the targets trusted for writes when the global config was unreadable.
func (r *Registry) TrackerTargetExplicit() bool {
	switch r.meta.TrackerSource {
	case "flag", "env":
		return true
	}
	return false
}

// BoardTargetExplicit reports whether the Board target came from an environment variable
// (ABACUS_BOARD_URL or BOARD_URL): the targets trusted for writes when the global config was
// unreadable.
func (r *Registry) BoardTargetExplicit() bool {
	switch r.meta.BoardSource {
	case "ABACUS_BOARD_URL", "BOARD_URL":
		return true
	}
	return false
}

// DetectDeadline bounds one tool's first detection attempt, so a slow probe cannot hold up the
// first frame; the probes run side by side. DetectRetryDeadline bounds the one retry of an
// attempt that timed out, with the tool's exec timeout raised to match (a cold bd or a freshly
// unpacked program can take seconds to answer on a loaded machine).
var (
	DetectDeadline      = 8 * time.Second
	DetectRetryDeadline = 25 * time.Second
	// PreparingWait bounds how long DetectSettled waits for tools that are still preparing.
	PreparingWait = 60 * time.Second
	preparingPoll = 500 * time.Millisecond
)

// Detect probes every module exactly once, concurrently, and returns all entries in module
// order, absent ones included. Built-in tools are unpacked first, under their own deadline, so
// unpacking time never counts against detection. A module that has not answered in DetectDeadline
// is tried once more with DetectRetryDeadline; if it is still silent it is "preparing" when its
// built-in copy was unpacked moments ago, else broken ("detection timed out").
func (r *Registry) Detect(ctx context.Context) []Entry {
	ClearEmbeddedFailures() // a refresh tries a failed built-in tool again
	r.Prepare(ctx, false)
	chans := make([]chan Detection, len(r.mods))
	for i, m := range r.mods {
		chans[i] = make(chan Detection, 1)
		go func() { chans[i] <- detectOne(ctx, m) }()
	}
	out := make([]Entry, 0, len(r.mods))
	for i, m := range r.mods {
		d := <-chans[i]
		// Version and Detail come from the tool; no front-end should ever see control characters.
		d.Version, d.Detail = Sanitize(d.Version), Sanitize(d.Detail)
		if l, ok := m.(Located); ok && d.State != Absent {
			f := l.Located()
			d.Path, d.Source, d.Ignored = Sanitize(f.Bin), f.Src, Sanitize(f.Ignored)
		}
		out = append(out, Entry{Module: m, Detection: d})
	}
	return out
}

// deferredTools are built-in tools whose detection unpacks nothing: they are unpacked on first
// use (the Board CLI, the largest and optional one), so a start that never needs one never unpacks it.
var deferredTools = map[string]bool{"board": true}

// Prepare unpacks the built-in tools the modules will look for (a demo module needs none), under
// PrepareDeadline. A caller that wraps detection in an overall deadline calls it first, so that
// unpacking is not part of that deadline; Detect calls it too and finds nothing left to do.
// Deferred tools are left alone unless withDeferred (Doctor runs every tool's checks).
func (r *Registry) Prepare(ctx context.Context, withDeferred bool) {
	var tools []string
	for _, m := range r.mods {
		if d, ok := m.(interface{ IsDemo() bool }); ok && d.IsDemo() {
			continue
		}
		if IsBundledTool(m.ID()) && (withDeferred || !deferredTools[m.ID()]) {
			tools = append(tools, m.ID())
		}
	}
	PrepareEmbedded(ctx, tools)
}

func detectOne(ctx context.Context, m Module) Detection {
	d, timedOut := attempt(ctx, m, DetectDeadline, false)
	if timedOut {
		d, timedOut = attempt(ctx, m, DetectRetryDeadline, true)
	}
	if timedOut {
		if FreshlyUnpacked(m.ID()) {
			return Detection{State: Preparing, Detail: "Starting for the first time; this can take a moment."}
		}
		return Detection{State: Broken, Detail: "detection timed out"}
	}
	return d
}

// attempt runs one detection under its own deadline. timedOut is true when the deadline, not the
// caller, ended it without a usable answer; an answer that arrived at the same moment counts.
func attempt(parent context.Context, m Module, d time.Duration, raiseExec bool) (det Detection, timedOut bool) {
	ctx, cancel := context.WithTimeout(parent, d)
	defer cancel()
	if raiseExec {
		ctx = WithExecTimeout(ctx, d)
	}
	ch := make(chan Detection, 1)
	go func() { ch <- m.Detect(ctx) }()
	expired := func(det Detection) bool {
		return (det.State == Broken || det.State == Incompatible) && ctx.Err() != nil && parent.Err() == nil
	}
	select {
	case det = <-ch:
		return det, expired(det)
	case <-ctx.Done():
		select {
		case det = <-ch:
			return det, expired(det)
		default:
			return Detection{State: Broken, Detail: "detection timed out"}, parent.Err() == nil
		}
	}
}

// DetectSettled is Detect, repeated while a built-in tool is still preparing, so a report is about
// tools that are ready, not ones that were still starting. PreparingWait is one global bound that
// includes the time the detections themselves take: a re-detection cut off by it is dropped and the
// previous answer (preparing, honestly) stands, never replaced by a timeout.
func (r *Registry) DetectSettled(ctx context.Context) []Entry {
	deadline := time.Now().Add(PreparingWait)
	en := r.Detect(ctx)
	for HasPreparing(en) {
		wait := min(preparingPoll, time.Until(deadline))
		if wait <= 0 {
			break
		}
		select {
		case <-ctx.Done():
			return en
		case <-time.After(wait):
		}
		sctx, cancel := context.WithDeadline(ctx, deadline)
		next := r.Detect(sctx)
		cut := sctx.Err() != nil
		cancel()
		if cut {
			break
		}
		en = next
	}
	return en
}

// PreparingEntries answers every module as preparing, at once, without touching anything: what a
// long-lived server says while the built-in tools are being unpacked in the background.
func (r *Registry) PreparingEntries(detail string) []Entry {
	out := make([]Entry, len(r.mods))
	for i, m := range r.mods {
		out[i] = Entry{Module: m, Detection: Detection{State: Preparing, Detail: detail}}
	}
	return out
}

// HasPreparing reports whether any tool is still preparing.
func HasPreparing(entries []Entry) bool {
	for _, e := range entries {
		if e.Detection.State == Preparing {
			return true
		}
	}
	return false
}

// ReadyOnly filters entries to modules the umbrella can use.
func ReadyOnly(entries []Entry) []Entry {
	var out []Entry
	for _, e := range entries {
		if e.Detection.State == Ready {
			out = append(out, e)
		}
	}
	return out
}
