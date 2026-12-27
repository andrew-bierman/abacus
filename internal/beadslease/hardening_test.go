package beadslease

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The module's own deadline is shorter than the real runner's, so the runner reports a cancel: a list
// that ran out of time must still be called a timeout.
func TestAListCutOffByTheModulesDeadlineIsATimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	bin := filepath.Join(t.TempDir(), "beads-lease")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Bin: bin, Timeout: 300 * time.Millisecond})
	m.SetFound(core.Found{Bin: bin})
	_, err := m.readLeases(context.Background())
	if !errors.Is(err, core.ErrTimedOut) || errors.Is(err, core.ErrCanceled) || !strings.Contains(err.Error(), "beads-lease list timed out") {
		t.Fatalf("%v", err)
	}
}

// cutOff answers the way core.ExecRunner does when the context it was handed ends first.
type cutOff struct{}

func (cutOff) Run(ctx context.Context, _ string, _ ...string) ([]byte, int, error) {
	<-ctx.Done()
	return nil, -1, fmt.Errorf("%w: %w", core.ErrCanceled, ctx.Err())
}

// A caller that gave up is not a slow tool: its cancel, and its own deadline, stay a cancel.
func TestACallersCancelIsNotATimeout(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel2 := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel2()
	for name, ctx := range map[string]context.Context{"canceled": canceled, "caller deadline": expired} {
		m := New(Options{Runner: cutOff{}, LookPath: found})
		_, err := m.readLeases(ctx)
		if !errors.Is(err, core.ErrCanceled) || errors.Is(err, core.ErrTimedOut) || strings.Contains(err.Error(), "timed out") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// One lease whose expiry cannot be read loses its expiry, not the whole list.
func TestALeaseWithAnUnreadableExpiryKeepsTheOthers(t *testing.T) {
	list := `{"schemaVersion":1,"ok":true,"leases":[
		{"resource":"resource:a","holder":"one","state":"held","expiresAt":""},
		{"resource":"resource:b","holder":"two","state":"held","expiresAt":"2026-11-21T20:15:00+01:00"},
		{"resource":"resource:c","holder":"three","state":"held","expiresAt":"soon"},
		{"resource":"resource:d","holder":"four","state":"held","expiresAt":1795000000},
		{"resource":"resource:e","state":"free","expiresAt":null}]}`
	m := newMod(&fake{resp: map[string]result{"--json list": {out: list}}}, Options{})
	r, err := m.Leases(context.Background())
	if err != nil || len(r.Leases) != 5 {
		t.Fatalf("%+v %v", r, err)
	}
	want := []string{"", "2026-11-21T19:15:00Z", "", "", ""}
	for i, l := range r.Leases {
		if l.ExpiresAt != want[i] || l.Resource != "resource:"+string(rune('a'+i)) {
			t.Errorf("lease %d: %+v", i, l)
		}
	}
	if r.Leases[0].Holder != "one" || r.Leases[0].State != core.LeaseHeld {
		t.Errorf("the row with no expiry lost its other fields: %+v", r.Leases[0])
	}
}

// A failure that carries only a reason is reported by that reason, not as an unreadable answer.
func TestAnErrorWithOnlyAReasonIsReportedByIt(t *testing.T) {
	out := `{"schemaVersion":1,"ok":false,"error":{"reason":"hub-failure"}}`
	m := newMod(&fake{resp: map[string]result{"--json list": {out: out, exit: 1}}}, Options{})
	_, err := m.Leases(context.Background())
	if err == nil || !strings.Contains(err.Error(), "hub-failure") || strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("%v", err)
	}
	if st := m.Status(context.Background()); !strings.Contains(st.Unavailable, "hub-failure") {
		t.Errorf("status: %+v", st)
	}
}
