package lambe

import (
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

var bridgeNow = time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) string { return bridgeNow.Add(-d).Format(time.RFC3339) }

func TestFactoryBridgeActiveRunAndHumanGate(t *testing.T) {
	v := View{Snapshot: Snapshot{
		Daemon: Daemon{Machine: "nucbox"}, TickAt: ago(time.Minute),
		Runs:       []Run{{Issue: "ac-1", State: "running", Phase: "build", Machine: "nucbox", Actor: "ada", LastEventAt: ago(time.Minute)}},
		NeedsHuman: []NeedsHuman{{Issue: "ac-2", Reason: "approval", Detail: "merge?", Since: ago(10 * time.Minute), Machine: "nucbox"}},
	}}
	res := BuildFactoryBridge(v, bridgeNow)
	if len(res.Steps) != 1 || res.Steps[0].State != "running" || res.Steps[0].Age != "1m" {
		t.Fatalf("steps: %+v", res.Steps)
	}
	if len(res.Transitions) != 1 || res.Transitions[0].To != "Running" {
		t.Fatalf("transitions: %+v", res.Transitions)
	}
	if len(res.Anomalies) != 1 || res.Anomalies[0].Kind != "needs_human" || res.Anomalies[0].Severity != SeverityHigh || res.Anomalies[0].Code != "human_gate" {
		t.Fatalf("anomalies: %+v", res.Anomalies)
	}
	if res.Input.RunActor["ac-1"] != "ada" || res.Input.AttentionSince["ac-2"] == "" {
		t.Fatalf("input maps: %+v %+v", res.Input.RunActor, res.Input.AttentionSince)
	}
	if res.Snapshot.TotalRuns != 1 || len(res.Snapshot.Lanes) != 1 || res.Snapshot.Lanes[0].Host != "nucbox" {
		t.Fatalf("snapshot: %+v", res.Snapshot)
	}
}

func TestFactoryBridgeStaleHeartbeatAndStaleRun(t *testing.T) {
	v := View{Snapshot: Snapshot{Daemon: Daemon{Machine: "mini"}, TickAt: ago(2 * time.Hour), StallAfterSeconds: 300,
		Runs: []Run{{Issue: "ac-9", State: "running", Phase: "test", Machine: "mini", LastEventAt: ago(10 * time.Minute)}}}}
	res := BuildFactoryBridge(v, bridgeNow)
	if len(res.Anomalies) != 2 {
		t.Fatalf("want heartbeat + stale run, got %+v", res.Anomalies)
	}
	if res.Anomalies[0].Kind != "stale_heartbeat" || res.Anomalies[0].Duration != "2h" {
		t.Fatalf("first anomaly should be heartbeat: %+v", res.Anomalies[0])
	}
	if res.Anomalies[1].Kind != "stale_run" || res.Anomalies[1].Code != "run_stale" {
		t.Fatalf("second anomaly: %+v", res.Anomalies[1])
	}
	// Fresh tick / fresh run: no anomalies.
	fresh := BuildFactoryBridge(View{Snapshot: Snapshot{TickAt: ago(time.Minute),
		Runs: []Run{{Issue: "ac-9", State: "running", LastEventAt: ago(time.Minute)}}}},
		bridgeNow)
	if len(fresh.Anomalies) != 0 {
		t.Fatalf("fresh view flagged: %+v", fresh.Anomalies)
	}
}

func TestFactoryBridgeCrashLoops(t *testing.T) {
	// Live run with many attempts, plus history-only crash loop.
	v := View{Snapshot: Snapshot{Runs: []Run{{Issue: "ac-3", State: "failed", Phase: "ci", Machine: "h1", Attempt: 3, LastEventAt: ago(time.Minute)}}},
		History: History{Runs: []HistoryRun{
			{Issue: "ac-4", State: "failed", UpdatedAt: ago(3 * time.Hour)},
			{Issue: "ac-4", State: "failed", UpdatedAt: ago(2 * time.Hour)},
			{Issue: "ac-4", State: "failed", UpdatedAt: ago(time.Hour)},
			{Issue: "ac-5", State: "failed", UpdatedAt: ago(time.Hour)},
		}}}
	res := BuildFactoryBridge(v, bridgeNow)
	var loops []FactoryAnomaly
	for _, a := range res.Anomalies {
		if a.Kind == "crash_loop" {
			loops = append(loops, a)
		}
	}
	if len(loops) != 2 || loops[0].Issue != "ac-4" || loops[1].Issue != "ac-3" {
		t.Fatalf("crash loops: %+v (all %+v)", loops, res.Anomalies)
	}
	if loops[0].Severity != SeverityCritical {
		t.Fatalf("crash loop severity: %+v", loops[0])
	}
}

func TestFactoryBridgeBlockedQueueAndMultiHostSorting(t *testing.T) {
	v := View{Queue: Queue{Rows: []QueueRow{
		{ID: "ac-7", Title: "blocked thing", Blocked: true, Machine: "zeta", Blockers: []Blocker{{ID: "ac-1"}}},
		{ID: "ac-8", Title: "free", Machine: "alpha"},
	}}}
	res := BuildFactoryBridge(v, bridgeNow)
	if len(res.Anomalies) != 1 || res.Anomalies[0].Kind != "blocked_queue" || !strings.Contains(res.Anomalies[0].Detail, "ac-1") {
		t.Fatalf("anomalies: %+v", res.Anomalies)
	}
	if res.Input.QueueBlockers["ac-7"][0] != "ac-1" {
		t.Fatalf("blockers map: %+v", res.Input.QueueBlockers)
	}
	// Steps/transitions sorted by host then issue regardless of input order.
	v2 := View{Snapshot: Snapshot{Runs: []Run{
		{Issue: "b", State: "running", Machine: "zeta"},
		{Issue: "a", State: "running", Machine: "alpha"},
		{Issue: "c", State: "running", Machine: "alpha"},
	}}}
	r2 := BuildFactoryBridge(v2, bridgeNow)
	if len(r2.Steps) != 3 || r2.Steps[0].Issue != "a" || r2.Steps[1].Issue != "c" || r2.Steps[2].Issue != "b" {
		t.Fatalf("steps not host/issue sorted: %+v", r2.Steps)
	}
}

func TestFactoryBridgeNilMalformedAndControlChars(t *testing.T) {
	empty := BuildFactoryBridge(View{}, bridgeNow)
	if len(empty.Anomalies) != 0 || len(empty.Steps) != 0 || len(empty.Transitions) != 0 || len(empty.Snapshot.Lanes) != 0 {
		t.Fatalf("empty view: %+v", empty)
	}
	v := View{Snapshot: Snapshot{
		TickAt: "not-a-time", StallAfterSeconds: -5,
		Runs: []Run{{Issue: "ac\x01-1\n", State: "WEIRD", Phase: "x\x7f", Machine: "h\x02", LastEventAt: "garbage", LastEventAge: "3m"}},
	}}
	res := BuildFactoryBridge(v, bridgeNow)
	if len(res.Steps) != 1 || res.Steps[0].Issue != "ac-1" || res.Steps[0].State != "weird" || res.Steps[0].Age != "3m" {
		t.Fatalf("malformed run: %+v", res.Steps)
	}
	if len(res.Transitions) != 1 || res.Transitions[0].To != "weird" {
		t.Fatalf("unknown state transition: %+v", res.Transitions)
	}
	if len(res.Anomalies) != 0 {
		t.Fatalf("malformed timestamps should not flag: %+v", res.Anomalies)
	}
	// Input View is not mutated.
	if v.Snapshot.Runs[0].Issue != "ac\x01-1\n" {
		t.Fatalf("input mutated: %q", v.Snapshot.Runs[0].Issue)
	}
}

func TestFactoryBridgeHostFallsBackToSSHHost(t *testing.T) {
	v := View{Snapshot: Snapshot{Runs: []Run{
		{Issue: "ac-1", State: "running", Origin: core.Origin{SSHHost: "peerhost"}},
		{Issue: "ac-2", State: "running", Machine: "", Origin: core.Origin{SSHHost: ""}},
	}}}
	res := BuildFactoryBridge(v, bridgeNow)
	byIssue := map[string]FactoryStep{}
	for _, s := range res.Steps {
		byIssue[s.Issue] = s
	}
	if byIssue["ac-1"].Host != "peerhost" || byIssue["ac-2"].Host != "local" {
		t.Fatalf("host fallback: %+v", res.Steps)
	}
	if len(res.Transitions) != 2 {
		t.Fatalf("transitions: %+v", res.Transitions)
	}
	for _, tr := range res.Transitions {
		if tr.Issue == "ac-1" && tr.Host != "peerhost" {
			t.Fatalf("transition host fallback: %+v", res.Transitions)
		}
	}
	if len(res.Snapshot.Lanes) != 2 {
		t.Fatalf("lanes should agree with steps: %+v", res.Snapshot.Lanes)
	}
}

func TestFactoryBridgeSanitizedKeysMatchRawLookups(t *testing.T) {
	v := View{Snapshot: Snapshot{Runs: []Run{
		{Issue: "ac\x01-1\n", State: "running", Machine: "h1", Actor: "ada", LastEventAt: ago(3 * time.Minute)},
	}}}
	res := BuildFactoryBridge(v, bridgeNow)
	if len(res.Snapshot.Lanes) != 1 || len(res.Snapshot.Lanes[0].Items) != 1 {
		t.Fatalf("lanes: %+v", res.Snapshot.Lanes)
	}
	item := res.Snapshot.Lanes[0].Items[0]
	if item.Duration != "3m" || item.Actor != "ada" {
		t.Fatalf("raw-key lookup missed sanitized map: %+v", item)
	}
}

func TestFactoryBridgeHistoryPhaseCrashLoop(t *testing.T) {
	v := View{History: History{Runs: []HistoryRun{
		{Issue: "ac-1", Phase: "stopped: gate red", Attempt: 1, UpdatedAt: ago(3 * time.Hour)},
		{Issue: "ac-1", Phase: "interrupted", Attempt: 2, UpdatedAt: ago(2 * time.Hour)},
		{Issue: "ac-1", Phase: "stopped: gate red", Attempt: 3, UpdatedAt: ago(time.Hour)},
		{Issue: "ac-2", Phase: "stopped: gate red", Attempt: 3, UpdatedAt: ago(time.Hour)}, // one row, attempt 3
		{Issue: "ac-3", Phase: "interrupted", Attempt: 1, UpdatedAt: ago(time.Hour)},       // only one failure
	}}}
	res := BuildFactoryBridge(v, bridgeNow)
	var loops []FactoryAnomaly
	for _, a := range res.Anomalies {
		if a.Kind == "crash_loop" {
			loops = append(loops, a)
		}
	}
	if len(loops) != 2 {
		t.Fatalf("want 2 crash loops, got %+v (all %+v)", loops, res.Anomalies)
	}
	for _, l := range loops {
		if l.Issue == "ac-1" && l.Duration != "2h" { // span first->last failure, not age since first
			t.Fatalf("ac-1 duration should be the loop span: %+v", l)
		}
	}
}

func TestFactoryBridgeHistoryNewestFirstDuration(t *testing.T) {
	// History is naturally newest-first: the span must still be first->last,
	// not the last row seen.
	v := View{History: History{Runs: []HistoryRun{
		{Issue: "ac-1", State: "failed", UpdatedAt: ago(time.Hour)},
		{Issue: "ac-1", State: "failed", UpdatedAt: ago(2 * time.Hour)},
		{Issue: "ac-1", State: "failed", UpdatedAt: ago(3 * time.Hour)},
	}}}
	res := BuildFactoryBridge(v, bridgeNow)
	if len(res.Anomalies) != 1 || res.Anomalies[0].Kind != "crash_loop" || res.Anomalies[0].Duration != "2h" || res.Anomalies[0].Since != ago(3*time.Hour) {
		t.Fatalf("newest-first history span: %+v", res.Anomalies)
	}
}

func TestFactoryBridgeRunVsHistoryCrashLoopDedupes(t *testing.T) {
	v := View{Snapshot: Snapshot{Runs: []Run{{Issue: "ac-1", State: "failed", Phase: "ci", Machine: "h1", Attempt: 3, LastEventAt: ago(time.Minute)}}},
		History: History{Runs: []HistoryRun{
			{Issue: "ac-1", State: "failed", UpdatedAt: ago(time.Hour)},
			{Issue: "ac-1", State: "failed", UpdatedAt: ago(2 * time.Hour)},
			{Issue: "ac-1", State: "failed", UpdatedAt: ago(3 * time.Hour)},
		}}}
	res := BuildFactoryBridge(v, bridgeNow)
	var loops []FactoryAnomaly
	for _, a := range res.Anomalies {
		if a.Kind == "crash_loop" {
			loops = append(loops, a)
		}
	}
	if len(loops) != 1 || loops[0].Host != "h1" {
		t.Fatalf("live + history crash loop should dedupe to one on h1: %+v (all %+v)", loops, res.Anomalies)
	}
}

func TestFactoryBridgeHistoryPhaseIsTerminalOnly(t *testing.T) {
	v := View{History: History{Runs: []HistoryRun{
		// Stage names containing fail/error words are not failures.
		{Issue: "ac-1", Phase: "error handling", Attempt: 1, UpdatedAt: ago(time.Hour)},
		{Issue: "ac-1", Phase: "failover", Attempt: 1, UpdatedAt: ago(2 * time.Hour)},
		{Issue: "ac-1", Phase: "terror", Attempt: 1, UpdatedAt: ago(3 * time.Hour)},
		// Terminal phases, newest first, do form a loop with the right span.
		{Issue: "ac-2", Phase: "failed: ci", Attempt: 1, UpdatedAt: ago(time.Hour)},
		{Issue: "ac-2", Phase: "failed: ci", Attempt: 2, UpdatedAt: ago(2 * time.Hour)},
		{Issue: "ac-2", Phase: "failed: ci", Attempt: 3, UpdatedAt: ago(3 * time.Hour)},
	}}}
	res := BuildFactoryBridge(v, bridgeNow)
	var loops []FactoryAnomaly
	for _, a := range res.Anomalies {
		if a.Kind == "crash_loop" {
			loops = append(loops, a)
		}
	}
	if len(loops) != 1 || loops[0].Issue != "ac-2" || loops[0].Duration != "2h" {
		t.Fatalf("only terminal phases should loop: %+v (all %+v)", loops, res.Anomalies)
	}
}

func TestFactoryBridgeFutureLastEventFallsBackToActivity(t *testing.T) {
	v := View{Snapshot: Snapshot{Runs: []Run{
		{Issue: "ac-1", State: "running", LastEventAt: bridgeNow.Add(10 * time.Minute).Format(time.RFC3339), LastActivityAt: ago(10 * time.Minute)},
	}}}
	res := BuildFactoryBridge(v, bridgeNow)
	if len(res.Steps) != 1 || res.Steps[0].Age != "10m" {
		t.Fatalf("future event should fall back to activity: %+v", res.Steps)
	}
	if len(res.Anomalies) != 1 || res.Anomalies[0].Kind != "stale_run" || res.Anomalies[0].Duration != "10m" {
		t.Fatalf("want stale_run from activity age: %+v", res.Anomalies)
	}
}

func TestFactoryBridgeDedupIncludesHost(t *testing.T) {
	v := View{Snapshot: Snapshot{Runs: []Run{
		{Issue: "ac-1", State: "failed", Machine: "h1"},
		{Issue: "ac-1", State: "failed", Machine: "h2"},
	}}}
	res := BuildFactoryBridge(v, bridgeNow)
	if len(res.Anomalies) != 2 {
		t.Fatalf("same issue on two hosts should give two anomalies: %+v", res.Anomalies)
	}
}

func TestFactoryBridgeStaleFromLastEventAgeString(t *testing.T) {
	stale := BuildFactoryBridge(View{Snapshot: Snapshot{Runs: []Run{
		{Issue: "ac-1", State: "running", LastEventAge: "10m"}}}}, bridgeNow)
	if len(stale.Anomalies) != 1 || stale.Anomalies[0].Kind != "stale_run" || stale.Anomalies[0].Duration != "10m" {
		t.Fatalf("age string past stall threshold should flag: %+v", stale.Anomalies)
	}
	fresh := BuildFactoryBridge(View{Snapshot: Snapshot{Runs: []Run{
		{Issue: "ac-1", State: "running", LastEventAge: "1m"}}}}, bridgeNow)
	if len(fresh.Anomalies) != 0 {
		t.Fatalf("fresh age string flagged: %+v", fresh.Anomalies)
	}
	unknown := BuildFactoryBridge(View{Snapshot: Snapshot{Runs: []Run{
		{Issue: "ac-1", State: "running", LastEventAge: "n/a"}}}}, bridgeNow)
	if len(unknown.Anomalies) != 0 {
		t.Fatalf("unparseable age flagged: %+v", unknown.Anomalies)
	}
}

func TestFactoryBridgeTransitionsCoverLifecycle(t *testing.T) {
	cases := []struct {
		state, wantFrom, wantTo string
	}{
		{"pending", "Backlog", "Queued"},
		{"running", "Queued", "Running"},
		{"failed", "Running", "Failed"},
		{"settled", "Running", "Succeeded"},
		{"canceled", "Running", "Canceled"},
		{"deferred", "Running", "Blocked"},
	}
	for _, tc := range cases {
		res := BuildFactoryBridge(View{Snapshot: Snapshot{Runs: []Run{{Issue: "x", State: tc.state}}}}, bridgeNow)
		if len(res.Transitions) != 1 || res.Transitions[0].From != tc.wantFrom || res.Transitions[0].To != tc.wantTo {
			t.Errorf("%s: got %+v want %s->%s", tc.state, res.Transitions, tc.wantFrom, tc.wantTo)
		}
	}
	stalled := BuildFactoryBridge(View{Snapshot: Snapshot{Runs: []Run{{Issue: "x", State: "running", Stalled: true}}}}, bridgeNow)
	if stalled.Transitions[0].To != "Needs input" {
		t.Fatalf("stalled transition: %+v", stalled.Transitions)
	}
}

// The home screen names a task by its title and repository, and lists the parts of one that is too big.
func TestAttentionCarriesTitleRepositoryAndParts(t *testing.T) {
	v := View{Snapshot: Snapshot{NeedsHuman: []NeedsHuman{{Issue: "shop-4", Title: "Rebuild the checkout", Reason: "split this: two parts\n1. Basket\n2. Address"}}, Runs: []Run{{Issue: "shop-7", Title: "Wish list"}}}}
	v.Snapshot.Daemon.Machine, v.Snapshot.Daemon.Actor = "demo", "lambe@demo/shop"
	stampOrigin(&v, core.Origin{}, "demo")
	sanitizeView(&v)
	q := QueuesReportOf(v, false)
	if a := q.Attention[0]; a.Title != "Rebuild the checkout" || a.Repo != "shop" || len(a.Parts) != 2 || a.Parts[1] != "2. Address" {
		t.Errorf("attention = %+v", a)
	}
	if r := q.Runs[0]; r.Title != "Wish list" || r.Repo != "shop" {
		t.Errorf("run = %+v", r)
	}
}

// The state document cuts a gate's words at 72 characters, which is before the number of the pull request.
func TestAnApprovalThatWasCutIsReadWhole(t *testing.T) {
	const all = "approved, ready to merge: https://github.com/demo-org/shop/pull/1268 at 0123456789abcdef0123456789abcdef01234567"
	state := func(detail string) string {
		return `{"schema_version":1,"daemon":{"actor":"lambe@demo/shop"},"runs":[],"needs_human":[{"issue":"T-9","reason":"attempt cap 3 reached with the gate still red","detail":"` + detail + `"}]}`
	}
	for _, c := range []struct{ name, detail, issue, want string }{
		{"whole", all[:60] + "…", `{"schema_version":1,"last_gate":"` + all + `"}`, all},
		{"another gate since", all[:60] + "…", `{"schema_version":1,"last_gate":"tests fail"}`, all[:60] + "…"},
		{"not readable", all[:60] + "…", `nonsense`, all[:60] + "…"},
		{"not an approval", "tests fail in …", `{"schema_version":1,"last_gate":"tests fail in shop"}`, "tests fail in …"},
	} {
		t.Run(c.name, func(t *testing.T) {
			v, err := liveModule(t, apiServer(t, 200, map[string]string{"state": state(c.detail), "T-9": c.issue})).Read(t.Context())
			if err != nil || len(v.Snapshot.NeedsHuman) != 1 || v.Snapshot.NeedsHuman[0].Detail != c.want {
				t.Fatalf("got %+v, %v", v.Snapshot.NeedsHuman, err)
			}
			if p := core.ApprovedPull(v.Snapshot.NeedsHuman[0].Detail); (p != nil) != (c.want == all) {
				t.Errorf("approved pull = %+v", p)
			}
		})
	}
}
