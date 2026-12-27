//go:build unix

package core

import (
	"context"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// A SIGINT caught by interruptContext is delivered again by done, whether the watcher goroutine had taken
// it already or it was still waiting in the channel when done ran. Before, the second case swallowed it.
func TestInterruptContextRedeliversSignal(t *testing.T) {
	var redelivered atomic.Int64
	old := killSelf
	killSelf = func(sg syscall.Signal) {
		if sg == syscall.SIGINT {
			redelivered.Add(1)
		}
	}
	t.Cleanup(func() { killSelf = old })

	const runs = 50
	for range runs {
		ctx, done := interruptContext(context.Background())
		if err := syscall.Kill(syscall.Getpid(), syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond) // let the runtime hand the signal to the channel
		done()                           // races with the watcher goroutine taking it
		if ctx.Err() == nil {
			t.Fatal("the context was not cancelled after the signal")
		}
	}
	if got := redelivered.Load(); got != runs {
		t.Fatalf("signal re-delivered %d of %d times", got, runs)
	}
}

func TestInterruptContextQuietWithoutSignal(t *testing.T) {
	var n atomic.Int64
	old := killSelf
	killSelf = func(syscall.Signal) { n.Add(1) }
	t.Cleanup(func() { killSelf = old })
	ctx, done := interruptContext(context.Background())
	done()
	if n.Load() != 0 || ctx.Err() == nil {
		t.Fatalf("redelivered=%d ctxErr=%v", n.Load(), ctx.Err())
	}
}
