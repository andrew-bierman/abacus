package cli

import (
	"bufio"
	"io"
	"os"
	"slices"
	"sync"
	"time"
)

// outFlushDelay bounds how long buffered output may sit unflushed, so a long-running command that
// prints a line now and then (serve, watch) still streams to a pipe.
const outFlushDelay = 50 * time.Millisecond

// bufOut batches a command's many small writes to a pipe or file into few syscalls. It is only used
// when the destination is not a terminal (a terminal stays line-live). Writes to the paired stderr
// flush it first, so interleaving on a shared 2>&1 pipe keeps its order.
type bufOut struct {
	mu    sync.Mutex
	w     io.Writer
	bw    *bufio.Writer
	timer *time.Timer
}

func newBufOut(w io.Writer) *bufOut {
	return &bufOut{w: w, bw: bufio.NewWriterSize(w, 32<<10)}
}

func (b *bufOut) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n, err := b.bw.Write(p)
	if b.bw.Buffered() > 0 && b.timer == nil {
		b.timer = time.AfterFunc(outFlushDelay, func() { _ = b.Flush() })
	}
	return n, err
}

// Flush writes out what is buffered.
func (b *bufOut) Flush() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	return b.bw.Flush()
}

// flushFirst is a writer that flushes b before every write to w (stderr ordering).
type flushFirst struct {
	b *bufOut
	w io.Writer
}

func (f flushFirst) Write(p []byte) (int, error) {
	_ = f.b.Flush()
	return f.w.Write(p)
}

// isPlainFile reports whether w is an *os.File that is not a terminal (a pipe or a regular file).
func isPlainFile(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice == 0
}

// batchCommands print a report and exit; streaming, interactive and protocol commands (serve, tui,
// monitor, tool, setup, ...) keep unbuffered output because a reader or a closed pipe must be seen at once.
var batchCommands = []string{"tasks", "board", "leases", "queues", "agents", "factory", "sessions", "workspaces", "where", "search", "rex", "schema", "doctor", "status"}

// bufferOutputs wraps a non-terminal Out (and orders Err behind it); the returned func flushes.
func bufferOutputs(d *Deps, args []string) func() {
	if len(args) == 0 || !slices.Contains(batchCommands, args[0]) || !isPlainFile(d.Out) {
		return func() {}
	}
	b := newBufOut(d.Out)
	if isPlainFile(d.Err) || d.Err == io.Writer(os.Stderr) {
		d.Err = flushFirst{b: b, w: d.Err}
	}
	d.Out = b
	return func() { _ = b.Flush() }
}
