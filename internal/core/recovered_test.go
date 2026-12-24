package core_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

func readyFake(id string) *modtest.Fake {
	return &modtest.Fake{IDStr: id, Det: core.Detection{State: core.Ready, Version: "1"}}
}

type panicBoard struct{ *modtest.Fake }

func (panicBoard) Board(context.Context) (core.BoardReport, error) { panic("secret task text") }

type panicFeed struct{ *modtest.Fake }

func (panicFeed) Agents(context.Context) ([]core.Agent, core.AgentsExtra, error) { panic("bug") }

type panicDetect struct{ *modtest.Fake }

func (panicDetect) Detect(context.Context) core.Detection { panic("bug") }

type panicDoctor struct{ *modtest.Fake }

func (panicDoctor) Doctor(context.Context) []core.Check { panic("bug") }

type okQueues struct{ *modtest.Fake }

func (okQueues) Queues(context.Context) (core.QueuesReport, error) {
	return core.QueuesReport{Header: core.Header{Source: core.SourceLive}}, nil
}

// A provider that panics in its own goroutine costs its area an error: the process and the other areas go on.
func TestAPanicInAProviderIsThatProvidersError(t *testing.T) {
	entries := core.NewRegistry(panicBoard{readyFake("board")}, panicFeed{readyFake("agents")}, panicDetect{readyFake("x")}, panicDoctor{readyFake("y")}, okQueues{readyFake("lambe")}).Detect(context.Background())
	if d := entries[2].Detection; d.State != core.Broken || !strings.Contains(d.Detail, "unexpectedly") {
		t.Errorf("detection: %+v", d)
	}
	r := core.ReadDomains(context.Background(), entries)
	if r.Board.State != core.Degraded || !strings.Contains(r.Board.Reason, "unexpectedly") || strings.Contains(r.Board.Reason, "secret") {
		t.Errorf("board: %+v", r.Board.Header)
	}
	if len(r.Agents.Notes) != 1 || !strings.Contains(r.Agents.Notes[0], "unexpectedly") {
		t.Errorf("agents: %+v", r.Agents.Notes)
	}
	if r.Queues.State != core.Connected {
		t.Errorf("queues: %+v", r.Queues.Header)
	}
	for _, m := range core.DoctorReport(context.Background(), "t", entries).Modules {
		if m.ID == "y" && (len(m.Checks) != 1 || m.Checks[0].Status != core.StatusFail) {
			t.Errorf("doctor: %+v", m.Checks)
		}
	}
}

type countBoard struct {
	*modtest.Fake
	reads int
}

func (b *countBoard) Board(context.Context) (core.BoardReport, error) {
	b.reads++
	return core.BoardReport{Header: core.Header{Source: core.SourceLive}, Channels: []core.BoardChannel{{Path: "dev"}}}, nil
}

// One status run reads the Board once: its module line comes from the domain read.
func TestStatusReadsTheBoardOnce(t *testing.T) {
	b := &countBoard{Fake: readyFake("board")}
	b.Stat = core.Status{Summary: "read a second time"}
	r := core.FleetStatusReport(context.Background(), "t", core.NewRegistry(b).Detect(context.Background()))
	if b.reads != 1 {
		t.Fatalf("%d reads", b.reads)
	}
	if st := r.Modules[0].Status; st == nil || st.Summary != r.Domains.Board.Summary || st.Source != core.SourceLive {
		t.Fatalf("%+v", st)
	}
}

type heldDetect struct {
	*modtest.Fake
	release chan struct{}
}

func (h heldDetect) Detect(ctx context.Context) core.Detection {
	select {
	case <-h.release:
	case <-ctx.Done():
	}
	return h.Det
}

func TestADetectRunGivesWhatHasAnsweredAndThenTheRest(t *testing.T) {
	h := heldDetect{readyFake("slow"), make(chan struct{})}
	run := core.NewRegistry(readyFake("fast"), h).StartDetect(context.Background())
	var en []core.Entry
	for limit := 50 * time.Millisecond; ; limit += 50 * time.Millisecond { // the fast one may need a moment on a busy machine
		var complete bool
		if en, complete = run.Wait(context.Background(), limit); complete {
			t.Fatal("complete while a tool is held")
		}
		if en[0].Detection.State == core.Ready || limit > 10*time.Second {
			break
		}
	}
	if en[0].Detection.State != core.Ready || en[1].Detection.State != core.Preparing {
		t.Fatalf("%+v", en)
	}
	close(h.release)
	if en, complete := run.Wait(context.Background(), time.Minute); !complete || en[1].Detection.State != core.Ready {
		t.Fatalf("%v %+v", complete, en)
	}
	if !run.Fresh(time.Minute) || run.Fresh(0) {
		t.Fatal("freshness counts from the end of the run")
	}
}

func TestForKeepsOnlyTheModulesOfOneDomain(t *testing.T) {
	other := readyFake("other")
	b := &countBoard{Fake: readyFake("board")}
	r := core.NewRegistryWithMeta(core.RegistryMeta{BoardSource: "default"}, other, b)
	en := r.For(core.DomainBoard).Detect(context.Background())
	if len(en) != 1 || en[0].Module.ID() != "board" || other.DetectCalls != 0 || r.For(core.DomainBoard).BoardSource() != "default" {
		t.Fatalf("%+v, other detected %d times", en, other.DetectCalls)
	}
}
