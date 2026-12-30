package rex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// maxCapture bounds what one terminal read keeps: the end of the output, which is what a person
// looks at. A terminal holds up to 64 MiB of scrollback, so the rest is cut as it is read.
const maxCapture = 128 << 10

// readParallel bounds how many sessions have their panes read at once.
const readParallel = 4

type cachedBlocks struct {
	at  time.Time
	by  map[string][]block
	win map[string][]window
	// partial: a session's panes or tabs could not be read, so the change feed does not vouch for the answer
	partial bool
}

// Invalidate drops what was read, so a front-end that just changed something sees it at once.
func (m *Module) Invalidate() { m.invalidate() }

// invalidate drops what was read, so the next read asks the server again. The change feed calls it.
func (m *Module) invalidate() {
	m.mu.Lock()
	m.cache, m.bcache = nil, nil
	m.inFlight, m.blocksFlight = nil, nil
	m.gen.Add(1)
	m.mu.Unlock()
}

// parseBlocks reads `block ls --json`: {"blocks": null | [{"block_id": string, "label": string}, ...]}.
// Unknown fields are ignored; anything else is not a pane list. A pane whose id is not a pane id
// is dropped, since the id ends up in a command.
func parseBlocks(out []byte) ([]block, bool) {
	var raw map[string]json.RawMessage
	if json.Unmarshal(out, &raw) != nil || raw == nil {
		return nil, false
	}
	rawBlocks, ok := raw["blocks"]
	if !ok {
		return nil, false
	}
	var items []struct {
		ID    string `json:"block_id"`
		Label string `json:"label"`
	}
	if json.Unmarshal(rawBlocks, &items) != nil {
		return nil, false
	}
	if len(items) == 0 {
		return nil, true
	}
	bs := make([]block, 0, min(len(items), maxBlocks))
	for _, b := range items {
		if len(bs) >= maxBlocks {
			break
		}
		if blockRE.MatchString(b.ID) {
			bs = append(bs, block{ID: b.ID, text: core.Sanitize(b.Label)})
		}
	}
	return bs, true
}

// parseWindows reads `window ls --json`: {"windows": null | [{"label": string, "focused_block_id": string, ...}]}.
// Only the label and the focused pane are kept; a focused id that is not a pane id is dropped.
func parseWindows(out []byte) ([]window, bool) {
	var raw map[string]json.RawMessage
	if json.Unmarshal(out, &raw) != nil || raw == nil {
		return nil, false
	}
	rawWindows, ok := raw["windows"]
	if !ok {
		return nil, false
	}
	var items []struct {
		Label   string `json:"label"`
		Focused string `json:"focused_block_id"`
	}
	if json.Unmarshal(rawWindows, &items) != nil {
		return nil, false
	}
	if len(items) == 0 {
		return nil, true
	}
	ws := make([]window, 0, min(len(items), maxBlocks))
	for _, w := range items {
		if len(ws) >= maxBlocks {
			break
		}
		f := w.Focused
		if !blockRE.MatchString(f) {
			f = ""
		}
		ws = append(ws, window{Focused: f, text: core.Sanitize(w.Label)})
	}
	return ws, true
}

// readBlocks reads the panes of a host's sessions (at most maxBlockSessions, a few at a time) for
// one workspace read, and their windows (tabs) beside them. Concurrent cold/expired reads for the
// same host share one scan. It is best effort: a session whose panes cannot be read, or that did
// not answer within blockReadTime, simply has none, and the read still stands on the session names.
func (m *Module) readBlocks(ctx context.Context, host string, ss []session) (map[string][]block, map[string][]window) {
	if ctx.Err() != nil {
		return nil, nil
	}
	for {
		var wait *blocksFlight
		var owned *blocksFlight
		var g uint64

		if m.o.CacheTTL > 0 {
			m.mu.Lock()
			c, ok := m.bcache[host]
			ttl := blockCacheTTL
			if host == "" && !c.partial && m.live.Load() { // as in read: only the local server is watched
				ttl = liveCacheTTL
			}
			if ok && m.o.Now().Sub(c.at) < ttl {
				m.mu.Unlock()
				return c.by, c.win
			}
			if f := m.blocksFlight[host]; f != nil {
				wait = f
			} else {
				owned = &blocksFlight{done: make(chan struct{})}
				if m.blocksFlight == nil {
					m.blocksFlight = map[string]*blocksFlight{}
				}
				m.blocksFlight[host] = owned
				g = m.gen.Load()
			}
			m.mu.Unlock()
		} else {
			g = m.gen.Load()
		}

		if wait != nil {
			select {
			case <-wait.done:
				if wait.canceled && ctx.Err() == nil {
					continue
				}
				return wait.by, wait.win
			case <-ctx.Done():
				return nil, nil
			}
		}

		var (
			by      map[string][]block
			win     map[string][]window
			partial bool
		)
		func() {
			defer func() {
				if owned == nil {
					return
				}
				canceled := ctx.Err() != nil
				m.mu.Lock()
				if m.blocksFlight[host] == owned {
					delete(m.blocksFlight, host)
				}
				if !canceled && m.gen.Load() == g { // a read that was cut short or invalidated is not kept
					if m.bcache == nil {
						m.bcache = map[string]cachedBlocks{}
					}
					m.bcache[host] = cachedBlocks{at: m.o.Now(), by: by, win: win, partial: partial}
				}
				owned.by, owned.win = by, win
				owned.canceled = canceled
				close(owned.done)
				m.mu.Unlock()
			}()
			by, win, partial = m.scanBlocks(ctx, host, ss)
		}()
		return by, win
	}
}

func (m *Module) scanBlocks(ctx context.Context, host string, ss []session) (map[string][]block, map[string][]window, bool) {
	ctx, cancel := context.WithTimeout(ctx, blockReadTime)
	defer cancel()
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		by  = map[string][]block{}
		win = map[string][]window{}
		bad atomic.Bool
		sem = make(chan struct{}, readParallel)
	)
sessionsLoop:
	for i, s := range ss {
		if i >= maxBlockSessions || !sessionRE.MatchString(s.ID) {
			continue
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			bad.Store(true)
			break sessionsLoop
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if ctx.Err() != nil {
				bad.Store(true)
				return
			}
			var inner sync.WaitGroup
			inner.Add(1)
			go func() { // the tabs, beside the panes
				defer inner.Done()
				if ctx.Err() != nil {
					bad.Store(true)
					return
				}
				out, exit, err := m.run.Run(ctx, m.Bin(), windowsArgv(host, s.ID)...)
				if err != nil { // an exit code alone may be a rex without this command, which asking again does not change
					bad.Store(true)
				}
				if err == nil && exit == 0 {
					if ws, ok := parseWindows(out); ok {
						mu.Lock()
						win[s.ID] = ws
						mu.Unlock()
					}
				}
			}()
			defer inner.Wait()
			out, exit, err := m.run.Run(ctx, m.Bin(), blocksArgv(host, s.ID)...)
			if err != nil || exit != 0 {
				bad.Store(true)
				return
			}
			bs, ok := parseBlocks(out)
			if !ok {
				bad.Store(true)
				return
			}
			mu.Lock()
			by[s.ID] = bs
			mu.Unlock()
		}()
	}
	wg.Wait()
	return by, win, bad.Load()
}

// targetHost is the machine a write or terminal read for a placement goes to: this one (""), or a
// host in the configured list. Any other machine is never contacted.
func (m *Module) targetHost(host string) (string, error) {
	kind, h := m.classify(core.WorkspaceItem{Host: host})
	switch kind {
	case hostLocal, hostAllowed:
		return h, nil
	case hostNotAllowed:
		return "", errors.New("this machine is not in the configured list of machines abacus may contact")
	}
	return "", errors.New("this item's machine name is not safe to pass on")
}

// Capture reads the end of what a placement's terminal shows. It only reads: nothing is sent to
// the terminal. The text is cleaned by core before anyone sees it.
func (m *Module) Capture(ctx context.Context, p core.Placement) (core.WorkspaceCapture, error) {
	if p.Block == "" || p.Session == "" {
		return core.WorkspaceCapture{}, errors.New("this item has no terminal to read")
	}
	host, err := m.targetHost(p.Host)
	if err != nil {
		return core.WorkspaceCapture{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, m.o.CallTimeout)
	defer cancel()
	prefix := hostPrefix(host)
	out, stderr, exit, err := m.crun.RunSplit(ctx, m.Bin(), captureArgv(host, p.Session, p.Block)...)
	cut := false
	switch {
	case errors.Is(err, core.ErrOutputTruncated):
		cut, err = true, nil
	case err != nil:
		return core.WorkspaceCapture{}, fmt.Errorf("%sreading the terminal %s", prefix, runFailure(err))
	}
	switch exit {
	case 0:
	case exitNoServer:
		return core.WorkspaceCapture{}, errNoServer
	default:
		if hint := stderrHint(stderr); hint != "" {
			return core.WorkspaceCapture{}, fmt.Errorf("%sthe terminal could not be read (exit %d: %s)", prefix, exit, hint)
		}
		return core.WorkspaceCapture{}, fmt.Errorf("%sthe terminal could not be read (exit %d)", prefix, exit)
	}
	return core.CleanCapture(out, cut), nil
}
