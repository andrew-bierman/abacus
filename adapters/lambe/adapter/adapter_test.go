package lambe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuildLanesGroupsByMachine(t *testing.T) {
	snap := lambeSnapshot{Runs: []lambeRunDoc{
		{Issue: "ISS-1", State: "running", Phase: "implement", Workflow: "default", Machine: "nucbox", Actor: "pi", LastEventAge: "2m"},
		{Issue: "ISS-2", State: "failed", Machine: "nucbox"},
		{Issue: "ISS-3", State: "running", Stalled: true},
	}}
	lanes := buildLanes(snap)
	if len(lanes) != 2 {
		t.Fatalf("lanes = %+v", lanes)
	}
	var nucbox *lane
	for i := range lanes {
		if lanes[i].Host == "nucbox" {
			nucbox = &lanes[i]
		}
	}
	if nucbox == nil || nucbox.ActiveCount != 1 || nucbox.BlockedCount != 1 {
		t.Fatalf("nucbox counts = %+v", nucbox)
	}
	if nucbox.Items[0].Key != "run:nucbox:ISS-1" || nucbox.Items[0].Step != "implement" {
		t.Fatalf("first item = %+v", nucbox.Items[0])
	}
}

func TestBuildAttentionDerivesFromRunsAndQueue(t *testing.T) {
	snap := lambeSnapshot{
		NeedsHuman: []lambeNeedsHuman{{Issue: "ISS-2", Reason: "needs input", Detail: "pick a branch"}},
		Runs:       []lambeRunDoc{{Issue: "ISS-1", State: "running", Stalled: true, Machine: "nucbox"}},
	}
	q := lambeQueue{Rows: []lambeQueueRow{{ID: "ISS-3", Title: "blocked task", Blocked: true, Blockers: []lambeBlocker{{ID: "ISS-1"}}}}}
	got := buildAttention(snap, q)
	if len(got) != 3 {
		t.Fatalf("attention = %+v", got)
	}
	if got[0].Kind != "needs-input" || got[1].Kind != "stalled" || got[2].Kind != "blocked" {
		t.Fatalf("order = %+v", got)
	}
	if got[2].Detail != "blocked by ISS-1" {
		t.Fatalf("blocked detail = %q", got[2].Detail)
	}
}

// A state-API queue answer carries the daemon's machine on its rows, as
// the in-process read did; a CLI answer has no machine to invent.
func TestRunQueueCarriesDaemonMachineFromStateAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/queue" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"schema_version":1,"daemon":{"machine":"nucbox"},"rows":[{"id":"ISS-2","title":"blocked task","blocked":true}]}`))
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	dir := t.TempDir()
	live := filepath.Join(dir, "live")
	if err := os.MkdirAll(live, 0o700); err != nil {
		t.Fatal(err)
	}
	desc := `{"schema_version":1,"instance":"lambe-live","addr":"` + addr + `","bearer_token":"tok","pid":4242}`
	if err := os.WriteFile(filepath.Join(live, "stateapi-live.json"), []byte(desc), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAMBE_STATE_DIR", dir)
	out := captureStdout(t, func() {
		if code := Run([]string{"queue", "--json"}); code != 0 {
			t.Fatalf("queue exit = %d", code)
		}
	})
	if !strings.Contains(out, `"machine":"nucbox"`) {
		t.Fatalf("queue = %s", out)
	}
}

func TestRunLanesFallsBackToCLI(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$1\" in\nstatus) printf '%s\\n' '{\"schema_version\":1,\"runs\":[{\"issue\":\"ISS-1\",\"state\":\"running\",\"machine\":\"nucbox\"}],\"needs_human\":[]}' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "lambe"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAMBE_BIN", filepath.Join(dir, "lambe"))
	t.Setenv("LAMBE_STATE_DIR", filepath.Join(dir, "state"))
	out := captureStdout(t, func() { Run([]string{"lanes", "--json"}) })
	if !strings.Contains(out, `"host":"nucbox"`) || !strings.Contains(out, `"schema_version":1`) {
		t.Fatalf("lanes = %s", out)
	}
}

func TestRunHistoryFallsBackToCLI(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$1\" in\nhistory) printf '%s\\n' '{\"schema_version\":1,\"runs\":[{\"issue\":\"ISS-9\",\"title\":\"done\",\"state\":\"settled\",\"outcome\":\"ok\",\"attempt\":1,\"updated_at\":\"2026-12-31T00:00:00Z\"}]}' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "lambe"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAMBE_BIN", filepath.Join(dir, "lambe"))
	t.Setenv("LAMBE_STATE_DIR", filepath.Join(dir, "state"))
	out := captureStdout(t, func() { Run([]string{"history", "--json"}) })
	if !strings.Contains(out, `"id":"ISS-9"`) || !strings.Contains(out, `"outcome":"ok"`) {
		t.Fatalf("history = %s", out)
	}
}

// The adapter passes scripts/factory-conformance.sh against a fake lambe:
// version, doctor, lanes, attention, runs, queue, history and act preview +
// apply + same-key replay. The fake answers act with a deterministic receipt
// per key, so replay is exact.
func TestFactoryConformanceWithFakeLambe(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	dir := t.TempDir()
	fake := `#!/bin/sh
case "$1" in
version) printf '%s\n' '{"version":"v0.25.1","api_version":1}' ;;
status) printf '%s\n' '{"schema_version":1,"daemon":{"machine":"nucbox"},"runs":[{"issue":"ISS-1","state":"running","machine":"nucbox","actor":"pi"}],"needs_human":[]}' ;;
queue) printf '%s\n' '{"schema_version":1,"rows":[{"id":"ISS-2","title":"blocked task","blocked":true,"blockers":[{"id":"ISS-1"}]}]}' ;;
history) printf '%s\n' '{"schema_version":1,"runs":[{"issue":"ISS-9","title":"done","state":"settled","outcome":"ok","attempt":1}]}' ;;
doctor) printf '%s\n' '[]' ;;
act)
  key=""; apply=0
  while [ $# -gt 0 ]; do case "$1" in --apply) apply=1;; --idempotency-key) shift; key="$1";; esac; shift; done
  if [ "$apply" = 1 ]; then printf '%s\n' "{\"schema\":\"abacus.action.v1\",\"action\":\"stop\",\"issue\":\"conformance-probe\",\"dry_run\":false,\"applied\":true,\"receipt_id\":\"receipt-$key\",\"at\":\"2026-12-31T00:00:00Z\"}"
  else printf '%s\n' '{"schema":"abacus.action.v1","action":"stop","issue":"conformance-probe","dry_run":true,"applied":false}'
  fi ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "lambe"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "abacus-adapter")
	if out, err := exec.Command("go", "build", "-o", bin, "..").CombinedOutput(); err != nil {
		t.Fatalf("go build adapter: %v\n%s", err, out)
	}
	script := filepath.Join("..", "..", "..", "scripts", "factory-conformance.sh")
	cmd := exec.Command("sh", script, bin)
	cmd.Env = append(os.Environ(), "LAMBE_BIN="+filepath.Join(dir, "lambe"), "LAMBE_STATE_DIR="+filepath.Join(dir, "state"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("factory-conformance.sh: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "ok   act resend") {
		t.Fatalf("conformance output missing act replay:\n%s", out)
	}
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	fn()
	w.Close()
	os.Stdout = old
	buf := make([]byte, 1<<16)
	n, _ := r.Read(buf)
	return string(buf[:n])
}

func TestRunActForwardsAllFlags(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$FAKE_LAMBE_LOG\"\nprintf '%s\\n' '{\"schema\":\"abacus.action.v1\",\"action\":\"stop\",\"issue\":\"ISS-1\",\"dry_run\":false,\"applied\":true,\"receipt_id\":\"r1\"}'\n"
	if err := os.WriteFile(filepath.Join(dir, "lambe"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "argv.log")
	t.Setenv("LAMBE_BIN", filepath.Join(dir, "lambe"))
	t.Setenv("LAMBE_STATE_DIR", filepath.Join(dir, "state"))
	t.Setenv("FAKE_LAMBE_LOG", log)
	out := captureStdout(t, func() {
		if code := Run([]string{"act", "stop", "ISS-1", "--json", "--apply", "--idempotency-key", "k1", "--expect-state", "running", "--reason", "done", "--host", "nucbox", "--instance", "i1", "--via", "cli", "--timeout", "30s"}); code != 0 {
			t.Fatalf("act exit = %d", code)
		}
	})
	if !strings.Contains(out, `"receipt_id":"r1"`) {
		t.Fatalf("act output = %s", out)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"act stop ISS-1 --json", "--apply", "--idempotency-key k1", "--expect-state running", "--reason done", "--host nucbox", "--instance i1", "--via cli", "--timeout 30s"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("argv missing %q:\n%s", want, raw)
		}
	}
	if strings.Contains(string(raw), "--state-dir") {
		t.Fatalf("host given, --state-dir should not be added:\n%s", raw)
	}
}

// The resolved binary and config arrive as leading flags, so the adapter
// runs the same lambe abacus resolved even when it is not on PATH.
func TestRunUsesLambeBinAndConfigFlags(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "argv.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$LAMBE_LOG\"\ncase \"$1\" in\nstatus) printf '%s\\n' '{\"schema_version\":1,\"runs\":[],\"needs_human\":[]}' ;;\nact) printf '%s\\n' '{\"schema\":\"abacus.action.v1\",\"action\":\"stop\",\"issue\":\"ISS-1\",\"dry_run\":true,\"applied\":false}' ;;\nesac\n"
	bin := filepath.Join(dir, "lambe")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAMBE_LOG", log)
	t.Setenv("LAMBE_STATE_DIR", filepath.Join(dir, "state"))
	cfg := filepath.Join(dir, "queues.yaml")
	if err := os.WriteFile(cfg, []byte("queues: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, func() {
		if code := Run([]string{"--lambe-bin", bin, "--lambe-config", cfg, "lanes", "--json"}); code != 0 {
			t.Fatalf("lanes exit = %d", code)
		}
	})
	if !strings.Contains(out, `"schema_version":1`) {
		t.Fatalf("lanes = %s", out)
	}
	out = captureStdout(t, func() {
		if code := Run([]string{"--lambe-bin=" + bin, "--lambe-config=" + cfg, "act", "stop", "ISS-1", "--json"}); code != 0 {
			t.Fatalf("act exit = %d", code)
		}
	})
	if !strings.Contains(out, `"dry_run":true`) {
		t.Fatalf("act = %s", out)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "status -json") {
		t.Fatalf("lanes did not run the flagged binary:\n%s", raw)
	}
	if !strings.Contains(string(raw), "act stop ISS-1 --json") || !strings.Contains(string(raw), "--config "+cfg) {
		t.Fatalf("act did not forward the flagged config:\n%s", raw)
	}
}

// A flagged state dir wins over LAMBE_STATE_DIR for descriptor lookup.
func TestRunLambeStateDirFlag(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "lambe")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s\\n' '{\"schema_version\":1,\"runs\":[],\"needs_human\":[]}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAMBE_STATE_DIR", filepath.Join(dir, "env-state"))
	t.Setenv("LAMBE_BIN", bin)
	out := captureStdout(t, func() {
		if code := Run([]string{"--lambe-state-dir", filepath.Join(dir, "flag-state"), "lanes", "--json"}); code != 0 {
			t.Fatalf("lanes exit = %d", code)
		}
	})
	if !strings.Contains(out, `"lanes":[]`) {
		t.Fatalf("lanes = %s", out)
	}
}

// fakeLambe puts a lambe on LAMBE_BIN whose answers are the cases of a shell script, and no live daemon.
func fakeLambe(t *testing.T, cases string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lambe"), []byte("#!/bin/sh\ncase \"$*\" in\n"+cases+"\n*) echo 'lambe: choose one with --store NAME' >&2; exit 2 ;;\nesac\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAMBE_BIN", filepath.Join(dir, "lambe"))
	t.Setenv("LAMBE_CONFIG", "")
	t.Setenv("LAMBE_STATE_DIR", filepath.Join(dir, "state"))
}

// A lambe that was stopped at the deadline did not answer, whatever it had written by then.
func TestALambeThatIsTooSlowIsNamed(t *testing.T) {
	fakeLambe(t, "status*) echo '{\"schema_version\":1}'; sleep 20 ;;")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := readSnapshot(ctx); err == nil || !strings.Contains(err.Error(), "did not answer in time") {
		t.Errorf("err = %v", err)
	}
}

// "Could not look" and "nothing running" must not look the same.
func TestAFailedReadIsAnErrorNotAnEmptyList(t *testing.T) {
	for _, verb := range []string{"lanes", "attention", "runs", "queue", "history"} {
		fakeLambe(t, "") // every command fails
		out := captureStdout(t, func() {
			if code := Run([]string{verb, "--json"}); code != 1 {
				t.Errorf("%s exit = %d, want 1", verb, code)
			}
		})
		if !strings.Contains(out, `"error"`) || !strings.Contains(out, "choose one") || strings.Contains(out, "[]") {
			t.Errorf("%s = %s", verb, out)
		}
	}
	// The runs can be read and the queue cannot: attention would miss the blocked tasks.
	fakeLambe(t, `"status -json") echo '{"schema_version":1,"runs":[]}' ;;`)
	captureStdout(t, func() {
		if code := Run([]string{"attention", "--json"}); code != 1 {
			t.Errorf("attention without a queue: exit = %d", code)
		}
	})
}

func TestReadsCoverEveryStore(t *testing.T) {
	fakeLambe(t, `"status -json") echo '{"schema_version":1,"stores":[{"name":"shop","snapshot":{"schema_version":1,"runs":[{"issue":"shop-1","state":"running"}]}},{"name":"api","snapshot":{"schema_version":1,"needs_human":[{"issue":"api-1","reason":"which one?"}]}}]}' ;;
"queue --json --store shop") echo '{"schema_version":1,"rows":[{"id":"shop-2"}]}' ;;
"queue --json --store api") echo '{"schema_version":1,"rows":[{"id":"api-2","blocked":true}]}' ;;
"history --json --store shop") echo '{"schema_version":1,"runs":[{"issue":"shop-3"}]}' ;;
"history --json --store api") echo '{"schema_version":1,"runs":[{"issue":"api-3"}]}' ;;`)
	for verb, want := range map[string][]string{"runs": {"shop-1"}, "attention": {"api-1", "api-2"}, "queue": {"shop-2", "api-2"}, "history": {"shop-3", "api-3"}} {
		out := captureStdout(t, func() {
			if code := Run([]string{verb, "--json"}); code != 0 {
				t.Errorf("%s exit = %d", verb, code)
			}
		})
		for _, id := range want {
			if !strings.Contains(out, `"`+id+`"`) {
				t.Errorf("%s lacks %s: %s", verb, id, out)
			}
		}
	}
	fakeLambe(t, `"status -json") echo '{"schema_version":1,"stores":[{"name":"shop","snapshot":{"schema_version":1}},{"name":"api","error":"database is locked"}]}'; exit 1 ;;`)
	if out := captureStdout(t, func() { Run([]string{"runs", "--json"}) }); !strings.Contains(out, "api could not be read: database is locked") {
		t.Errorf("a broken store = %s", out)
	}
}
