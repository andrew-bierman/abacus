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
	m.inFlight = nil
	m.gen.Add(1)
	m.mu.Unlock()
}

// parseBlocks reads `block ls --json`: {"blocks": null | [{"block_id": string, "label": string}, ...]}.
// Unknown fields are ignored; anything else is not a pane list. A pane whose id is not a pane id
// is dropped, since the id ends up in a command.
func parseBlocks(out []byte) ([]block, bool) {
	var top struct {
		Blocks []struct {
			ID    string `json:"block_id"`
			Label string `json:"label"`
		} `json:"blocks"`
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(out, &raw) != nil || raw == nil {
		return nil, false
	}
	if _, ok := raw["blocks"]; !ok || json.Unmarshal(out, &top) != nil {
		return nil, false
	}
	var bs []block
	for _, b := range top.Blocks {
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
	var top struct {
		Windows []struct {
			Label   string `json:"label"`
			Focused string `json:"focused_block_id"`
		} `json:"windows"`
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(out, &raw) != nil || raw == nil {
		return nil, false
	}
	if _, ok := raw["windows"]; !ok || json.Unmarshal(out, &top) != nil {
		return nil, false
	}
	var ws []window
	for _, w := range top.Windows {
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
// one workspace read, and their windows (tabs) beside them. It is best effort: a session whose panes cannot be read, or that did not
// answer within blockReadTime, simply has none, and the read still stands on the session names.
func (m *Module) readBlocks(ctx context.Context, host string, ss []session) (map[string][]block, map[string][]window) {
	if m.o.CacheTTL > 0 {
		m.mu.Lock()
		c, ok := m.bcache[host]
		m.mu.Unlock()
		ttl := blockCacheTTL
		if host == "" && !c.partial && m.live.Load() { // as in read: only the local server is watched
			ttl = liveCacheTTL
		}
		if ok && m.o.Now().Sub(c.at) < ttl {
			return c.by, c.win
		}
	}
	g := m.gen.Load()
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
	if m.o.CacheTTL > 0 && ctx.Err() == nil { // a read that was cut short is not kept
		m.mu.Lock()
		if m.gen.Load() == g {
			if m.bcache == nil {
				m.bcache = map[string]cachedBlocks{}
			}
			m.bcache[host] = cachedBlocks{at: m.o.Now(), by: by, win: win, partial: bad.Load()}
		}
		m.mu.Unlock()
	}
	return by, win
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
