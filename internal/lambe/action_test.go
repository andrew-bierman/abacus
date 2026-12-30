package lambe

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

type scriptRunner struct {
	argv  [][]string
	reply func(args []string) (string, int, error)
}

func (r *scriptRunner) Run(_ context.Context, _ string, args ...string) ([]byte, int, error) {
	r.argv = append(r.argv, args)
	out, exit, err := r.reply(args)
	return []byte(out), exit, err
}

func actModule(reply func([]string) (string, int, error)) (*Module, *scriptRunner) {
	r := &scriptRunner{reply: reply}
	m := New(Options{Runner: r, Bin: "/x/lambe"})
	m.SetFound(core.Found{Bin: "/x/lambe"})
	return m, r
}

const applied = `{"schema":"abacus.action.v1","action":"stop","issue":"proj-42","instance":"i","machine":"mini","dry_run":false,"applied":true,"replayed":true,"state_before":"in_progress","state_after":"needs-human","effects":["park"],"receipt_id":"ab","at":"2026-12-29T12:00:00Z"}`

func TestActRunsLambeActWithArgvOnly(t *testing.T) {
	m, r := actModule(func(a []string) (string, int, error) {
		if a[0] == "help" {
			return "", 0, nil
		}
		return applied, 0, nil
	})
	req := core.ActionRequest{Action: core.ActionStop, Issue: "proj-42", Reason: "wrong; $(rm)", Host: "mini", ExpectState: "in_progress", Key: "abacus-1", Via: "abacus:cli@nzxt"}
	res, err := m.Act(context.Background(), req)
	if err != nil || !res.Replayed {
		t.Fatal(res, err)
	}
	want := []string{"act", "stop", "proj-42", "--reason", "wrong; $(rm)", "--host", "mini", "--apply", "--idempotency-key", "abacus-1", "--expect-state", "in_progress", "--via", "abacus:cli@nzxt", "--timeout", "30s", "--json"}
	if got := r.argv[len(r.argv)-1]; !slices.Equal(got, want) {
		t.Errorf("argv %q", got)
	}
}

func TestActFailures(t *testing.T) {
	stop := core.ActionRequest{Action: core.ActionStop, Issue: "proj-42", Key: "k"}
	for name, c := range map[string]struct {
		out     string
		exit    int
		err     error
		unknown bool
		code    core.ErrorCode
	}{
		"refused":       {`{"schema":"abacus.action.v1","error":"not_stoppable","message":"m","outcome":"not_applied"}`, 1, nil, false, core.CodeRefused},
		"changed":       {`{"schema":"abacus.action.v1","error":"state_changed","message":"m","outcome":"not_applied"}`, 1, nil, false, core.CodeChanged},
		"actions off":   {`{"schema":"abacus.action.v1","error":"unsupported","message":"operator actions are off; set stateapi.actions: true","outcome":"not_applied"}`, 1, nil, false, core.CodeUnsupported},
		"host timeout":  {`{"schema":"abacus.action.v1","error":"host_timeout","message":"m","outcome":"unknown"}`, 1, nil, true, core.CodeUnknownOutcome},
		"no outcome":    {`{"schema":"abacus.action.v1","error":"tracker_unavailable","message":"m"}`, 1, nil, true, core.CodeUnknownOutcome},
		"garbage":       {"boom", 1, nil, true, core.CodeUnknownOutcome},
		"timeout":       {"", -1, core.ErrTimedOut, true, core.CodeUnknownOutcome},
		"usage":         {"", 2, nil, false, core.CodeUnsupported},
		"other issue":   {strings.Replace(applied, "proj-42", "proj-43", 1), 0, nil, true, core.CodeUnknownOutcome},
		"never started": {"", -1, core.ErrNotStarted, false, core.CodeNotConnected},
	} {
		m, _ := actModule(func(a []string) (string, int, error) {
			if a[0] == "help" {
				return "", 0, nil
			}
			return c.out, c.exit, c.err
		})
		_, err := m.Act(context.Background(), stop)
		if errors.Is(err, core.ErrOutcomeUnknown) != c.unknown || core.CodeFor(err) != c.code {
			t.Errorf("%s: %v (%s)", name, err, core.CodeFor(err))
		}
	}
}

func TestActionsOffTellsTheOperatorWhichSetting(t *testing.T) {
	const lambeSays = `{"schema":"abacus.action.v1","error":"unsupported","message":"operator actions are off; set stateapi.actions: true","outcome":"not_applied"}`
	const want = "operator actions are off; set stateapi.actions: true"
	for name, c := range map[string]struct {
		out string
		req core.ActionRequest
	}{
		"lambe preview": {lambeSays, core.ActionRequest{Action: core.ActionAdd, Issue: "proj-42", Workflow: "build", DryRun: true}},
		"lambe apply":   {lambeSays, core.ActionRequest{Action: core.ActionAdd, Issue: "proj-42", Workflow: "build", Key: "k"}},
		"reworded": {
			`{"schema":"abacus.action.v1","error":"unsupported","message":"operator actions are off.","outcome":"not_applied"}`,
			core.ActionRequest{Action: core.ActionStop, Issue: "proj-42", Key: "k"},
		},
	} {
		m, _ := actModule(func(a []string) (string, int, error) {
			if a[0] == "help" {
				return "", 0, nil
			}
			return c.out, 1, nil
		})
		_, err := m.Act(context.Background(), c.req)
		var ae *core.ActionError
		if !errors.As(err, &ae) {
			t.Fatalf("%s: not a refusal: %v", name, err)
		}
		if ae.Code != "unsupported" || ae.Outcome != core.OutcomeNotApplied || ae.Message != want {
			t.Errorf("%s: %+v", name, ae)
		}
		if core.CodeFor(err) != core.CodeUnsupported || errors.Is(err, core.ErrOutcomeUnknown) {
			t.Errorf("%s: code %s, unknown %v", name, core.CodeFor(err), errors.Is(err, core.ErrOutcomeUnknown))
		}
	}
}

func TestOldLambeHasNoActions(t *testing.T) {
	m, r := actModule(func([]string) (string, int, error) { return "", 2, nil })
	if err := m.ActionsSupported(context.Background()); core.CodeFor(err) != core.CodeUnsupported {
		t.Fatal(err)
	}
	if _, err := m.Act(context.Background(), core.ActionRequest{Action: core.ActionRetry, Issue: "a", DryRun: true}); err == nil || len(r.argv) != 2 {
		t.Fatalf("act must not run: %v %q", err, r.argv)
	}
}

func TestMergeHostsDeduplicatesAndMarksPeersReadOnly(t *testing.T) {
	peer := core.Origin{ReadOnly: ReadOnlyPeer}
	v := View{Snapshot: Snapshot{
		Runs: []Run{
			{Issue: "a", Machine: "studio", Origin: core.Origin{Instance: "local"}},
			{Issue: "b", Machine: "macmini-andrew", Origin: peer},
			{Issue: "c", Machine: "stranger", Origin: peer},
		},
		NeedsHuman: []NeedsHuman{{Issue: "d", Machine: "macmini-andrew", Origin: peer}},
	}}
	var self, mini hostQueue
	self.Host, self.Machine, self.Instance = "me", "studio", "local"
	self.Runs = append(self.Runs, struct {
		ID       string `json:"id"`
		Phase    string `json:"phase"`
		Workflow string `json:"workflow"`
	}{ID: "a"})
	mini.Host, mini.Machine, mini.Instance = "mini", "macmini-andrew", "lambe-ab12"
	mini.Runs = append(mini.Runs, self.Runs[0], self.Runs[0])
	mini.Runs[0].ID, mini.Runs[1].ID = "b", "e"
	mergeHosts(&v, []hostQueue{self, mini, {Host: "down", Error: "unreachable", ErrorKind: "offline"}})
	got := map[string]core.Origin{}
	for _, r := range v.Snapshot.Runs {
		got[r.Issue] = r.Origin
	}
	viaMini := core.Origin{Instance: "lambe-ab12", SSHHost: "mini"}
	if len(v.Snapshot.Runs) != 4 || got["a"] != (core.Origin{Instance: "local"}) || got["b"] != viaMini || got["e"] != viaMini || got["c"] != peer {
		t.Errorf("runs %+v", got)
	}
	if v.Snapshot.NeedsHuman[0].Origin != viaMini || !slices.Equal(v.Offline, []string{"down"}) {
		t.Errorf("needs human %+v, offline %v", v.Snapshot.NeedsHuman[0].Origin, v.Offline)
	}
}

// lambe's global output names a parked task "id", not "issue".
func TestMergeHostsReadsParkedTasks(t *testing.T) {
	var qs []hostQueue
	if err := json.Unmarshal([]byte(`[{"host":"mini","state_dir":"/s","machine":"m","instance":"i","needs_human":[{"id":"N-1","reason":"stopped"}]}]`), &qs); err != nil {
		t.Fatal(err)
	}
	var v View
	mergeHosts(&v, qs)
	if n := v.Snapshot.NeedsHuman; len(n) != 1 || n[0].Issue != "N-1" || n[0].SSHHost != "mini" {
		t.Errorf("%+v", n)
	}
}

func TestHostsReadArgvIsAllowedAndPeersAreNotHosts(t *testing.T) {
	if !allowedArgv(hostsArgv("")) || !allowedArgv(hostsArgv("/c.yaml")) || allowedArgv([]string{"act", "stop", "a"}) {
		t.Error("argv allow list")
	}
	if (hostQueue{Host: "p", StateDir: "https://p:1"}).remote() || !(hostQueue{Host: "mini", StateDir: "/s"}).remote() {
		t.Error("remote")
	}
}
