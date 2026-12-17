package bd

import (
	"context"
	"sync"

	"github.com/andrew-bierman/abacus/internal/core"
)

// exports are the tracker reads in flight, shared by every Module of the process: the engine's watcher and the
// client's first list read the same trackers at the same moment.
var exports = readGroup{by: map[string]*sharedRead{}}

type readGroup struct {
	mu sync.Mutex
	by map[string]*sharedRead
}

type sharedRead struct {
	done chan struct{}
	snap core.TaskSnapshot
	err  error
	cut  bool // the caller that ran it gave up (or panicked): its error is not the tracker's
}

// do runs read, or waits for the one already running under key. A waiter whose ctx ends stops waiting; when the
// caller that was running it is cancelled, a waiter runs it again. The snapshot is shared: callers must not
// change what its slices hold.
func (g *readGroup) do(ctx context.Context, key string, read func(context.Context) (core.TaskSnapshot, error)) (core.TaskSnapshot, error) {
	for {
		g.mu.Lock()
		r := g.by[key]
		if r == nil {
			r = &sharedRead{done: make(chan struct{}), cut: true}
			g.by[key] = r
			g.mu.Unlock()
			return g.run(ctx, key, r, read)
		}
		g.mu.Unlock()
		select {
		case <-r.done:
			if !r.cut {
				return r.snap, r.err
			}
		case <-ctx.Done():
			return core.TaskSnapshot{}, ctx.Err()
		}
	}
}

func (g *readGroup) run(ctx context.Context, key string, r *sharedRead, read func(context.Context) (core.TaskSnapshot, error)) (core.TaskSnapshot, error) {
	defer func() {
		g.mu.Lock()
		delete(g.by, key)
		g.mu.Unlock()
		close(r.done)
	}()
	r.snap, r.err = read(ctx)
	r.cut = r.err != nil && ctx.Err() != nil
	return r.snap, r.err
}
