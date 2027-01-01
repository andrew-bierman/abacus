package lambe

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// apiServer serves the state API fixtures, with the named paths replaced by a fixed answer.
func apiServer(t *testing.T, code int, replaced map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.URL.Path)
		if body, ok := replaced[name]; ok {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(body))
			return
		}
		_, _ = w.Write(fixture(t, map[string]string{"state": "snapshot.json", "queue": "queue.json", "history": "history.json"}[name]))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// liveModule reads one daemon per server.
func liveModule(t *testing.T, srvs ...*httptest.Server) *Module {
	t.Helper()
	dir := t.TempDir()
	for i, srv := range srvs {
		d := baseDesc(fmt.Sprintf("lambe-%d", i), fmt.Sprintf("/%d.yaml", i))
		d.Addr, d.BearerToken = strings.TrimPrefix(srv.URL, "http://"), secret
		writeDescriptor(t, dir, fmt.Sprintf("stateapi-%d.json", i), d)
	}
	// The fixtures' loop heartbeat is from 2026-11-19: read them at that time, not as a wedged daemon.
	return New(Options{StateDir: dir, PidAlive: func(int) bool { return true }, Identity: func(int) (string, error) { return "id-ok", nil }, Now: func() time.Time { return fixtureNow }})
}

func queuesHeader(t *testing.T, m *Module) core.QueuesReport {
	t.Helper()
	return core.ReadDomain(context.Background(), []core.Entry{{Module: m, Detection: core.Detection{State: core.Ready}}}, core.DomainQueues).Queues
}

// Two healthy daemons are normal; one that cannot be read means runs are missing, and the header says so.
func TestMergedDaemonsAreHealthyUnlessOneWasSkipped(t *testing.T) {
	ok, bad := apiServer(t, 200, nil), apiServer(t, 500, map[string]string{"state": "{}"})
	r := queuesHeader(t, liveModule(t, ok, ok))
	if r.State != core.Connected || r.Reason != "" || !strings.Contains(r.Summary, "2 run daemons merged") {
		t.Errorf("both healthy: %+v", r.Header)
	}
	r = queuesHeader(t, liveModule(t, ok, bad))
	if r.State != core.Degraded || !strings.Contains(r.Reason, "1 of 2 run daemons could not be read") || len(r.Runs) == 0 {
		t.Errorf("one unreadable: %+v", r.Header)
	}
}

func TestAnUnknownStateAPISchemaIsRefused(t *testing.T) {
	for _, body := range []string{`{"schema_version":2,"runs":[]}`, `{"runs":[]}`} {
		_, err := liveModule(t, apiServer(t, 200, map[string]string{"state": body})).Read(context.Background())
		if err == nil || !strings.Contains(err.Error(), "unsupported schema_version") {
			t.Errorf("%s: %v", body, err)
		}
	}
}

// A queue that cannot be read (or read as version 1) keeps the runs, and says what is missing.
func TestAFailedQueueKeepsTheRuns(t *testing.T) {
	for name, srv := range map[string]*httptest.Server{
		"error":  apiServer(t, 500, map[string]string{"queue": `{"schema_version":1,"error":"boom","message":"no"}`}),
		"schema": apiServer(t, 200, map[string]string{"queue": `{"schema_version":2,"rows":[]}`}),
	} {
		r := queuesHeader(t, liveModule(t, srv))
		if r.State != core.Degraded || len(r.Runs) == 0 || !strings.Contains(r.Reason, "queue unavailable") {
			t.Errorf("%s: %+v, %d runs", name, r.Header, len(r.Runs))
		}
	}
}

// A doctor run that gives no report is not "nothing to set up": it is asked again after guideTTL, not on every read.
func TestAFailedGuideProbeIsAskedAgain(t *testing.T) {
	for name, failed := range map[string]result{"did not run": {err: errors.New("busy")}, "no report": {out: "oops"}, "null": {out: "null"}} {
		f := &fakeRunner{resp: map[string]result{"doctor -json": failed}}
		m := guideModule(t, f)
		if m.Guide(context.Background()) != nil {
			t.Fatalf("%s: nothing is known yet", name)
		}
		f.resp["doctor -json"] = result{out: doctorNoConfig, exit: 1}
		calls := len(f.calls)
		if m.Guide(context.Background()); len(f.calls) != calls {
			t.Errorf("%s: probed again at once", name)
		}
		m.mu.Lock()
		m.guideAt = m.guideAt.Add(-guideTTL - time.Second)
		m.mu.Unlock()
		if m.Guide(context.Background()) == nil {
			t.Errorf("%s: the setup step stays hidden after one failed probe", name)
		}
	}
}

type heldRunner struct{ calls atomic.Int32 }

func (h *heldRunner) Run(context.Context, string, ...string) ([]byte, int, error) {
	h.calls.Add(1)
	return nil, -1, exec.ErrWaitDelay
}

func TestAnInitWhoseOutputWasHeldOpenIsUnknown(t *testing.T) {
	h := &heldRunner{}
	m := newModule(&fakeRunner{resp: map[string]result{"version --json": {out: versionOK}}}, Options{InitRunner: func(string) core.Runner { return h }})
	m.Detect(context.Background())
	err := m.RunInit(context.Background(), t.TempDir(), filepath.Join(t.TempDir(), "lambe.yaml"))
	if h.calls.Load() != 1 || !errors.Is(err, core.ErrOutcomeUnknown) {
		t.Fatalf("%d calls, %v", h.calls.Load(), err)
	}
}
