package lambe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// fixtureNow is just after the contract fixtures' tick_at (2026-11-19T11:59:55Z).
var fixtureNow = time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)

// 1. A projection row (stopped, interrupted) has a phase and no outcome: the phase is its result.
func TestHistoryRowsWithoutAnOutcomeShowTheirPhase(t *testing.T) {
	var h History
	if err := json.Unmarshal(fixture(t, "history.json"), &h); err != nil {
		t.Fatal(err)
	}
	r := queuesReport(View{History: h}, false)
	if len(r.History) != len(h.Runs) || len(r.History) == 0 {
		t.Fatalf("history = %+v", r.History)
	}
	got := map[string]string{}
	for _, x := range r.History {
		if x.Outcome == "" {
			t.Errorf("%s has no outcome", x.Issue)
		}
		got[x.Issue] = x.Outcome
	}
	if got["H-2"] != "stopped: gate red" || got["H-1"] != "interrupted" || got["H-3"] != "completed" {
		t.Fatalf("outcomes = %v", got)
	}
}

// snapshotServer serves one daemon whose snapshot and queue bodies are given.
func snapshotServer(t *testing.T, state, queue string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "state":
			_, _ = w.Write([]byte(state))
		case "queue":
			_, _ = w.Write([]byte(queue))
		default:
			_, _ = w.Write(fixture(t, "history.json"))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func liveModuleAt(t *testing.T, now time.Time, srvs ...*httptest.Server) *Module {
	t.Helper()
	m := liveModule(t, srvs...)
	m.o.Now = func() time.Time { return now }
	return m
}

// 2. A stale loop heartbeat on a live daemon and a queue not read yet are reported, never shown healthy.
func TestAStaleLoopHeartbeatAndAnUnreadQueueAreReported(t *testing.T) {
	const tick = "2026-11-19T12:00:00Z"
	at := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	state := func(stall int) string {
		return fmt.Sprintf(`{"schema_version":1,"daemon":{"pid":1},"runs":[],"tick_at":%q,"stall_after_seconds":%d}`, tick, stall)
	}
	const queueRead = `{"schema_version":1,"as_of":"2026-11-19T12:00:00Z","rows":[]}`
	cases := []struct {
		name         string
		state, queue string
		age          time.Duration
		want         string // "" means a healthy read
	}{
		{"fresh", state(300), queueRead, 10 * time.Second, ""},
		{"at the bound", state(300), queueRead, 30 * time.Minute, ""},
		{"past the bound", state(300), queueRead, 30*time.Minute + time.Second, "last ticked 30m1s ago"},
		{"a long stall_after raises the bound", state(1800), queueRead, 2 * time.Hour, ""},
		{"past a raised bound", state(1800), queueRead, 3*time.Hour + time.Second, "last ticked 3h0m1s ago"},
		{"unknown stall_after uses the floor", state(0), queueRead, 31 * time.Minute, "last ticked 31m0s ago"},
		{"a clock behind the daemon", state(300), queueRead, -time.Hour, ""},
		{"no tick_at (older daemon)", `{"schema_version":1,"runs":[]}`, queueRead, 24 * time.Hour, ""},
		{"unreadable tick_at", `{"schema_version":1,"runs":[],"tick_at":"soon"}`, queueRead, 24 * time.Hour, ""},
		{"queue not read yet", state(300), `{"schema_version":1,"rows":[]}`, time.Second, "queue not read yet"},
		{"rows without as_of are a read queue", state(300), `{"schema_version":1,"rows":[{"id":"T-1"}]}`, time.Second, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := queuesHeader(t, liveModuleAt(t, at.Add(c.age), snapshotServer(t, c.state, c.queue)))
			if c.want == "" {
				if r.State != core.Connected || r.Reason != "" {
					t.Fatalf("want a healthy read, got %+v", r.Header)
				}
				return
			}
			if r.State != core.Degraded || !strings.Contains(r.Reason, c.want) {
				t.Fatalf("want degraded with %q, got %+v", c.want, r.Header)
			}
		})
	}
}

func TestMergedDaemonsReportAStaleHeartbeatOnce(t *testing.T) {
	stale := liveModuleAt(t, fixtureNow.Add(2*time.Hour), apiServer(t, 200, nil), apiServer(t, 200, nil))
	r := queuesHeader(t, stale)
	if r.State != core.Degraded || strings.Count(r.Reason, "last ticked") != 1 || len(r.Runs) == 0 {
		t.Fatalf("stale merged read: %+v", r.Header)
	}
}

// 3. An entry lambe could not read is not "0 queued".
func TestGlobalQueuesNeverCountsAnUnreadableQueueAsEmpty(t *testing.T) {
	dir := t.TempDir()
	key := "global --json --state-dir " + dir
	f := &fakeRunner{resp: map[string]result{
		"version --json": {out: versionOK},
		key:              {out: `[{"instance":"a","project_dir":"/p","rows":[],"error":"could not read queue"},{"instance":"b","project_dir":"/q","rows":[{"id":"T-1"}]}]`},
	}}
	m := newModule(f, Options{StateDir: dir})
	if d := m.Detect(context.Background()); d.State != core.Ready {
		t.Fatal(d)
	}
	qs, err := m.GlobalQueues(context.Background())
	if err != nil || len(qs) != 1 || qs[0].Instance != "b" || qs[0].Queued != 1 {
		t.Fatalf("qs = %+v err = %v", qs, err)
	}
	f.resp[key] = result{out: `[{"instance":"a","rows":[],"error":"could not read queue"}]`}
	if qs, err := m.GlobalQueues(context.Background()); err == nil || !strings.Contains(err.Error(), "could not read queue") || len(qs) != 0 {
		t.Fatalf("every queue unreadable: qs = %+v err = %v", qs, err)
	}
}

// 4. Lambe resolves LAMBE_STATE_DIR, else ~/.local/state/lambe, and never XDG_STATE_HOME.
func TestDefaultStateDirMirrorsLambe(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("LAMBE_STATE_DIR", "")
	if got, want := DefaultStateDir(), filepath.Join(home, ".local", "state", "lambe"); got != want {
		t.Fatalf("default = %q, want %q", got, want)
	}
	env := t.TempDir()
	t.Setenv("LAMBE_STATE_DIR", env)
	if got := DefaultStateDir(); got != env {
		t.Fatalf("LAMBE_STATE_DIR = %q, want %q", got, env)
	}
}

// 5. The config selector matches the absolute config_path however the caller spelled it.
func TestConfigSelectorIsNormalized(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(root, "dir")
	if err := os.Mkdir(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(cfgDir, "a.yaml")
	if err := os.WriteFile(cfg, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.yaml")
	if err := os.Symlink(cfg, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	state := t.TempDir()
	writeDescriptor(t, state, "stateapi-a.json", baseDesc("lambe-a", cfg))
	writeDescriptor(t, state, "stateapi-b.json", baseDesc("lambe-b", filepath.Join(cfgDir, "b.yaml")))
	writeDescriptor(t, state, "stateapi-c.json", baseDesc("lambe-c", "")) // no config_path: never matches a selector
	t.Chdir(root)
	for name, sel := range map[string]string{
		"exact":     cfg,
		"unclean":   cfgDir + "/./a.yaml",
		"relative":  "dir/./a.yaml",
		"dotdot":    filepath.Join(cfgDir, "..", "dir", "a.yaml"),
		"a symlink": link,
	} {
		d, err := Discover(discoverOpts(state, Selector{ConfigPath: sel}))
		if err != nil || d.Instance != "lambe-a" {
			t.Errorf("%s (%q): %+v %v", name, sel, d, err)
		}
	}
	if _, err := Discover(discoverOpts(state, Selector{ConfigPath: "."})); err != ErrNoDaemon {
		t.Fatalf("a selector naming the working directory matched something: %v", err)
	}
}

// 6. Daemons that exit between the two discoveries are no daemon, not an empty healthy view.
func TestMergedReadOfNoDaemonsIsErrNoDaemon(t *testing.T) {
	m := New(Options{StateDir: t.TempDir()})
	v, err := m.readMerged(context.Background(), nil)
	if !errors.Is(err, ErrNoDaemon) || v.Daemons != 0 {
		t.Fatalf("view = %+v err = %v", v, err)
	}
}

// seqRunner answers `status -json` from a list, one answer per call, and everything else like fakeRunner.
type seqRunner struct {
	fakeRunner
	status   []result
	n        int
	onStatus func() // called while a status command is "running", say to cancel the caller
}

func (s *seqRunner) Run(ctx context.Context, name string, args ...string) ([]byte, int, error) {
	if strings.Join(args, " ") != "status -json" {
		return s.fakeRunner.Run(ctx, name, args...)
	}
	r := s.status[min(s.n, len(s.status)-1)]
	s.n++
	if s.onStatus != nil {
		s.onStatus()
	}
	return []byte(r.out), r.exit, r.err
}

// 8. A probe the caller gave up on is not an answer: it is neither cached nor allowed to wipe the last good view.
func TestACutOffTrackerProbeIsNotCachedAndKeepsTheLastView(t *testing.T) {
	good := result{out: string(trackerFixture(t))}
	cutErr := fmt.Errorf("%w: %w", core.ErrCanceled, context.Canceled)
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	s := &seqRunner{fakeRunner: fakeRunner{resp: map[string]result{"version --json": {out: versionOK}}},
		status: []result{{exit: -1, err: cutErr}, good, {exit: -1, err: cutErr}, good}}
	m := New(Options{Now: func() time.Time { return now }, Runner: s, LookPath: found, StateDir: t.TempDir()})
	if d := m.Detect(context.Background()); d.State != core.Ready {
		t.Fatal(d)
	}
	// givenUp is a read whose caller cancels while the status command is running.
	givenUp := func() (View, error) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s.onStatus = cancel
		defer func() { s.onStatus = nil }()
		return m.Read(ctx)
	}
	if _, err := givenUp(); err == nil || s.n != 1 {
		t.Fatalf("a cut-off first probe has no view: err=%v probes=%d", err, s.n)
	}
	// Same instant: a settled failure would be served from the cache; this one is asked again.
	v, err := m.Read(context.Background())
	if err != nil || v.Source != SourceTracker || s.n != 2 {
		t.Fatalf("second read: source=%q err=%v probes=%d", v.Source, err, s.n)
	}
	// After the TTL the probe is cut off again: the last good view stays, and is asked again at once.
	now = now.Add(trackerTTL + time.Second)
	if _, _ = givenUp(); s.n != 3 {
		t.Fatalf("probes=%d", s.n)
	}
	v, err = m.Read(context.Background())
	if err != nil || v.Source != SourceTracker || len(v.Snapshot.Runs) == 0 || s.n != 4 {
		t.Fatalf("the cut-off probe was cached or wiped the view: source=%q err=%v probes=%d", v.Source, err, s.n)
	}
}

// 8b. A command that ran out its own time while the caller still waited keeps the last good view too, but
// is backed off for the TTL: a hung `lambe status` must not block every poll back to back.
func TestATimedOutTrackerProbeKeepsTheLastViewAndBacksOff(t *testing.T) {
	good := result{out: string(trackerFixture(t))}
	for name, cutErr := range map[string]error{
		"timed out":   fmt.Errorf("%w after 10s", core.ErrTimedOut),
		"not started": core.ErrNotStarted,
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
			s := &seqRunner{fakeRunner: fakeRunner{resp: map[string]result{"version --json": {out: versionOK}}},
				status: []result{{exit: -1, err: cutErr}, good, {exit: -1, err: cutErr}}}
			m := New(Options{Now: func() time.Time { return now }, Runner: s, LookPath: found, StateDir: t.TempDir()})
			if d := m.Detect(context.Background()); d.State != core.Ready {
				t.Fatal(d)
			}
			for range 2 { // the second read, at the same instant, must not run the command again
				if _, err := m.Read(context.Background()); !errors.Is(err, ErrNoDaemon) || s.n != 1 {
					t.Fatalf("first probe: err=%v probes=%d", err, s.n)
				}
			}
			now = now.Add(trackerTTL + time.Second)
			if v, err := m.Read(context.Background()); err != nil || v.Source != SourceTracker || s.n != 2 {
				t.Fatalf("after the TTL: source=%q err=%v probes=%d", v.Source, err, s.n)
			}
			now = now.Add(trackerTTL + time.Second)
			for range 2 { // timed out again: the good view is kept, and the command is not re-run at once
				v, err := m.Read(context.Background())
				if err != nil || v.Source != SourceTracker || len(v.Snapshot.Runs) == 0 || s.n != 3 {
					t.Fatalf("timed out after a good view: source=%q err=%v probes=%d", v.Source, err, s.n)
				}
			}
		})
	}
}

// 9. The state dir is a path, not a glob pattern.
func TestDiscoverReadsAStateDirWithGlobCharacters(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "st[1]*?")
	writeDescriptor(t, dir, "stateapi-a.json", baseDesc("lambe-a", ""))
	writeDescriptor(t, dir, "other-a.json", baseDesc("lambe-x", ""))
	writeDescriptor(t, dir, "stateapi-a.json.tmp", baseDesc("lambe-y", ""))
	got := DiscoverAll(discoverOpts(dir, Selector{}))
	if len(got) != 1 || got[0].Instance != "lambe-a" {
		t.Fatalf("got %+v", got)
	}
}

// 10. Only a small regular file is read as a descriptor.
func TestDiscoverSkipsOversizedAndNonRegularDescriptors(t *testing.T) {
	dir := t.TempDir()
	writeDescriptor(t, dir, "stateapi-b.json", baseDesc("lambe-ok", ""))
	live := filepath.Join(dir, "live")
	// Valid JSON that is too large: the padding is in a field the decoder ignores.
	big := baseDesc("lambe-big", "")
	b, _ := json.Marshal(struct {
		Descriptor
		Pad string `json:"pad"`
	}{big, strings.Repeat("x", maxDescriptor)})
	if err := os.WriteFile(filepath.Join(live, "stateapi-a.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(live, "stateapi-c.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A symlink to a valid descriptor is not a regular file either.
	target := filepath.Join(dir, "elsewhere.json")
	ok, _ := json.Marshal(baseDesc("lambe-link", ""))
	if err := os.WriteFile(target, ok, 0o600); err != nil {
		t.Fatal(err)
	}
	linked := os.Symlink(target, filepath.Join(live, "stateapi-d.json")) == nil
	got := DiscoverAll(discoverOpts(dir, Selector{}))
	if len(got) != 1 || got[0].Instance != "lambe-ok" {
		t.Fatalf("got %+v (symlink made: %v)", got, linked)
	}
	if _, ok := readDescriptor(filepath.Join(live, "stateapi-a.json")); ok {
		t.Fatal("an oversized descriptor was read")
	}
}

func TestTheDefaultRunnerCapsOutput(t *testing.T) {
	r, ok := New(Options{}).o.Runner.(readOnly)
	if !ok {
		t.Fatalf("runner = %T", New(Options{}).o.Runner)
	}
	if e, ok := r.inner.(core.ExecRunner); !ok || e.MaxOut != 4<<20 {
		t.Fatalf("default runner = %+v", r.inner)
	}
}

// 11. A descriptor without a bearer token is refused, as Lambe's own client refuses it.
func TestDiscoverSkipsADescriptorWithoutAToken(t *testing.T) {
	dir := t.TempDir()
	var d Descriptor
	if err := json.Unmarshal(fixture(t, "descriptor.json"), &d); err != nil {
		t.Fatal(err)
	}
	o := DiscoverOptions{StateDir: dir, PidAlive: func(int) bool { return true }, Identity: func(int) (string, error) { return d.Identity, nil }}
	writeDescriptor(t, dir, "stateapi-a.json", d)
	if got := DiscoverAll(o); len(got) != 1 {
		t.Fatalf("the fixture descriptor must be found: %+v", got)
	}
	d.BearerToken = ""
	writeDescriptor(t, dir, "stateapi-a.json", d)
	if _, err := Discover(o); err != ErrNoDaemon {
		t.Fatalf("a tokenless descriptor was accepted: %v", err)
	}
}
