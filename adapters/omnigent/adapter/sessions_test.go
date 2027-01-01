package omnigent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fixtureNow is the clock testdata/sessions.json is written against.
var fixtureNow = time.Unix(1767225600, 0)

func fixClock(t *testing.T) {
	t.Helper()
	now = func() time.Time { return fixtureNow }
	t.Cleanup(func() { now = time.Now })
}

// refusingServer answers /v1/info and refuses the rest, as a server behind a sign-in does.
func refusingServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/info" {
			b, _ := os.ReadFile("testdata/info.json")
			w.Write(b)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"code":"unauthorized","message":"Authentication required"}}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRefusedReadIsAnErrorNotAnEmptyList(t *testing.T) {
	fakeOmnigent(t)
	t.Setenv("OMNIGENT_SERVER_URL", refusingServer(t).URL)
	for _, verb := range []string{"lanes", "attention", "runs"} {
		code := -1
		out := captureStdout(t, func() { code = Run([]string{verb, "--json"}) })
		var doc struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("%s: %v\n%s", verb, err, out)
		}
		if code != 1 || doc.Error == nil || !strings.Contains(doc.Error.Message, "401") || !strings.Contains(doc.Error.Message, "Authentication required") {
			t.Errorf("%s: exit %d, %s; want exit 1 and the 401 as an error", verb, code, out)
		}
	}
}

func TestDoctorFailsWhenSessionsAreRefused(t *testing.T) {
	fakeOmnigent(t)
	t.Setenv("OMNIGENT_SERVER_URL", refusingServer(t).URL)
	code := -1
	out := captureStdout(t, func() { code = Run([]string{"doctor", "-json"}) })
	var checks []struct{ Name, Status, Detail string }
	if err := json.Unmarshal([]byte(out), &checks); err != nil {
		t.Fatal(err)
	}
	last := checks[len(checks)-1]
	if code != 1 || last.Name != "sessions" || last.Status != "fail" || !strings.Contains(last.Detail, "401") {
		t.Fatalf("exit %d, sessions check = %+v", code, last)
	}
}

// A server whose sign-in only Omnigent's CLI holds is read through the CLI.
func TestRefusedReadFallsBackToTheCLIForThatServerOnly(t *testing.T) {
	fakeOmnigent(t)
	srv := refusingServer(t)
	b, _ := os.ReadFile("testdata/host-status.json")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "host-status.json"), []byte(strings.ReplaceAll(string(b), "http://127.0.0.1:8000", srv.URL)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMNIGENT_FIXTURE_DIR", dir)
	t.Setenv("OMNIGENT_SERVER_URL", srv.URL)
	out := captureStdout(t, func() {
		if code := Run([]string{"runs", "--json"}); code != 0 {
			t.Errorf("exit %d", code)
		}
	})
	if n := strings.Count(out, `"id":`); n != 5 {
		t.Fatalf("%d runs, want the daemon's 5:\n%s", n, out)
	}
}

func TestHostStatusErrorIsAnError(t *testing.T) {
	fakeOmnigent(t)
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "host-status.json"), []byte(`{"daemons":[{"target":"local","sessions":[],"error":"session list failed (503): busy"}]}`), 0o600)
	t.Setenv("OMNIGENT_FIXTURE_DIR", dir)
	code := -1
	out := captureStdout(t, func() { code = Run([]string{"lanes", "--json"}) })
	if code != 1 || !strings.Contains(out, "503") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

type laneDoc struct {
	Lanes []lane `json:"lanes"`
}

func TestLanesNameMachinesTitlesAgentsAndPages(t *testing.T) {
	fixClock(t)
	fakeOmnigent(t)
	srv := apiServer(t)
	defer srv.Close()
	// The flag form: the usage named --server-url before it was parsed.
	out := captureStdout(t, func() {
		if code := Run([]string{"--server-url", srv.URL, "lanes", "--json"}); code != 0 {
			t.Errorf("exit %d", code)
		}
	})
	var doc laneDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Lanes) != 2 || doc.Lanes[0].Host != "bot-builder-01" || doc.Lanes[1].Host != "bot-laptop-02" {
		t.Fatalf("lanes = %+v", doc.Lanes)
	}
	// Every session is listed; only what needs someone counts as blocked.
	first := doc.Lanes[0]
	if len(first.Items) != 5 || first.ActiveCount != 1 || first.BlockedCount != 1 {
		t.Fatalf("first lane = %+v", first)
	}
	want := laneItem{Key: "session:bot-builder-01:conv_fail1", Kind: "session", ID: "conv_fail1", Title: "Build the search page",
		Host: "bot-builder-01", State: "failed", Workflow: "omnigent", Actor: "codex", Duration: "17h", Tone: "fail",
		Detail: "/home/fixture-user/code/demo-shop", URL: srv.URL + "/c/conv_fail1"}
	if first.Items[0] != want {
		t.Errorf("item = %+v\nwant   %+v", first.Items[0], want)
	}
	// An old failure keeps its state and stops asking; an archived one is listed last.
	if it := first.Items[3]; it.ID != "conv_oldfail" || it.State != "failed" || it.Tone != "muted" {
		t.Errorf("old failure = %+v", it)
	}
	if it := first.Items[4]; it.ID != "conv_archfail" || it.Step != "archived" || it.Tone != "muted" {
		t.Errorf("archived failure = %+v", it)
	}
	if it := doc.Lanes[1].Items[1]; it.Title != "Untitled in demo-shop" {
		t.Errorf("untitled session = %+v", it)
	}
}

// Whatever name this machine registered, and however often, its sessions are in the lane its other work is in.
func TestThisMachinesSessionsAreInTheLocalLane(t *testing.T) {
	fixClock(t)
	fakeOmnigent(t)
	srv := apiServer(t)
	defer srv.Close()
	dir := t.TempDir()
	t.Setenv("OMNIGENT_DATA_DIR", dir)
	_ = os.Mkdir(filepath.Join(dir, "daemons"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "daemons", "one.json"), []byte(`{"host_id":"a1a1a1a1b2b2b2b2"}`), 0o600)
	lanes := func() []string {
		out := captureStdout(t, func() { Run([]string{"--server-url", srv.URL, "lanes", "--json"}) })
		var doc laneDoc
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(err)
		}
		var hosts []string
		for _, l := range doc.Lanes {
			hosts = append(hosts, l.Host)
		}
		return hosts
	}
	if got := strings.Join(lanes(), " "); got != "local bot-laptop-02" {
		t.Errorf("lanes = %s", got)
	}
	_ = os.WriteFile(filepath.Join(dir, "daemons", "two.json"), []byte(`{"host_id":"c3c3c3c3d4d4d4d4"}`), 0o600)
	if got := strings.Join(lanes(), " "); got != "local" {
		t.Errorf("with two daemons here: lanes = %s", got)
	}
}

func TestNeeds(t *testing.T) {
	fixClock(t)
	at := func(ago time.Duration) int64 { return fixtureNow.Add(-ago).Unix() }
	for name, c := range map[string]struct {
		s    omnigentSession
		kind string
	}{
		"fresh failure":             {omnigentSession{Status: "failed", UpdatedAt: at(23 * time.Hour)}, "failed"},
		"failure past a day":        {omnigentSession{Status: "failed", UpdatedAt: at(25 * time.Hour)}, ""},
		"archived failure":          {omnigentSession{Status: "failed", UpdatedAt: at(time.Hour), Archived: true}, ""},
		"idle":                      {omnigentSession{Status: "idle", UpdatedAt: at(time.Minute)}, ""},
		"idle marked unread":        {omnigentSession{Status: "idle", UpdatedAt: at(time.Hour), ViewerUnread: true}, "needs-input"},
		"old prompt still waiting":  {omnigentSession{Status: "running", UpdatedAt: at(900 * time.Hour), PendingElicitationsCount: 1}, "needs-input"},
		"parked in its terminal":    {omnigentSession{Status: "running", UpdatedAt: at(time.Hour), BlockedOn: "permission prompt"}, "needs-input"},
		"background work remaining": {omnigentSession{Status: "waiting", UpdatedAt: at(time.Hour)}, ""},
	} {
		if kind, _ := c.s.needs(); kind != c.kind {
			t.Errorf("%s: %q, want %q", name, kind, c.kind)
		}
	}
}

func TestServerURLIsFoundWithoutSettings(t *testing.T) {
	flagServerURL = ""
	t.Setenv("OMNIGENT_SERVER_URL", "")
	dir := t.TempDir()
	t.Setenv("OMNIGENT_DATA_DIR", dir)
	t.Setenv("OMNIGENT_CONFIG_HOME", dir)
	if got := ServerURL(); got != "" {
		t.Fatalf("no Omnigent state: %q", got)
	}
	_ = os.Mkdir(filepath.Join(dir, "daemons"), 0o700)
	for f, body := range map[string]string{
		"old.json":  `{"mode":"server","server_url":"https://old.example","started_at":1}`,
		"new.json":  `{"mode":"server","server_url":"https://daemon.example","started_at":2}`,
		"dead.json": `{"mode":"local","resolved_server_url":"http://127.0.0.1:1","pid":-1,"started_at":3}`,
	} {
		_ = os.WriteFile(filepath.Join(dir, "daemons", f), []byte(body), 0o600)
	}
	if got := ServerURL(); got != "https://daemon.example" {
		t.Fatalf("daemon record: %q", got)
	}
	// The server the person set is theirs; a newer daemon can be one somebody started for a test.
	_ = os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("host:\n  server: http://nested.example\nserver: \"https://config.example/\" # default\n"), 0o600)
	if got := ServerURL(); got != "https://config.example" {
		t.Fatalf("config.yaml: %q", got)
	}
}
