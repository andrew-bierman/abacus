package lambe

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func writePeerConfig(t *testing.T, body string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lambe-peers.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func peerConfigJSON(peers ...map[string]string) string {
	b, _ := json.Marshal(map[string]any{"schema_version": 1, "peers": peers})
	return string(b)
}

func TestLoadPeersAcceptsTailscaleEndpointsAndLoopbackFrom0600File(t *testing.T) {
	good := []struct{ name, addr string }{
		{"nucbox", "nucbox.tail1234.ts.net:5000"},
		{"nzxt", "100.64.0.5:5000"},
		{"macmini-andrew", "100.127.255.254:5000"},
		{"v6", "[fd7a:115c:a1e0::1]:5000"},
		{"local", "127.0.0.1:5000"},
	}
	var peers []map[string]string
	for _, g := range good {
		peers = append(peers, map[string]string{"name": g.name, "addr": g.addr, "bearer_token": secret})
	}
	path := writePeerConfig(t, peerConfigJSON(peers...), 0o600)
	got, err := LoadPeers(path)
	if err != nil || len(got) != len(good) {
		t.Fatalf("LoadPeers = %d peers, %v", len(got), err)
	}
	for i, g := range good {
		if got[i].Name != g.name || got[i].Addr != g.addr || got[i].BearerToken != secret {
			t.Fatalf("peer %d = %+v", i, got[i])
		}
	}
	if strings.Contains(fmt.Sprint(got[0]), secret) {
		t.Fatal("Peer formatting leaked its bearer token")
	}
}

func TestLoadPeersRefusesInsecureOrInvalidConfigsWithoutLeakingTokens(t *testing.T) {
	valid := peerConfigJSON(map[string]string{"name": "box", "addr": "100.64.0.5:5000", "bearer_token": secret})
	cases := map[string]struct {
		body string
		mode os.FileMode
	}{
		"world readable": {valid, 0o644},
		"group readable": {valid, 0o640},
		"executable":     {valid, 0o700},
		"invalid JSON":   {`{"bearer_token":"` + secret + `"`, 0o600},
		"wrong schema":   {`{"schema_version":2,"peers":[]}`, 0o600},
		"missing token":  {peerConfigJSON(map[string]string{"name": "box", "addr": "100.64.0.5:5000"}), 0o600},
		"bad token":      {peerConfigJSON(map[string]string{"name": "box", "addr": "100.64.0.5:5000", "bearer_token": "a\nb"}), 0o600},
		"public host":    {peerConfigJSON(map[string]string{"name": "box", "addr": "evil.example:5000", "bearer_token": secret}), 0o600},
		"non-tailnet IP": {peerConfigJSON(map[string]string{"name": "box", "addr": "10.0.0.5:5000", "bearer_token": secret}), 0o600},
		"lookalike name": {peerConfigJSON(map[string]string{"name": "box", "addr": "box.ts.net.evil.example:5000", "bearer_token": secret}), 0o600},
		"bare hostname":  {peerConfigJSON(map[string]string{"name": "box", "addr": "nucbox:5000", "bearer_token": secret}), 0o600},
		"port zero":      {peerConfigJSON(map[string]string{"name": "box", "addr": "100.64.0.5:0", "bearer_token": secret}), 0o600},
		"duplicate name": {peerConfigJSON(map[string]string{"name": "box", "addr": "100.64.0.5:5000", "bearer_token": secret}, map[string]string{"name": "box", "addr": "100.64.0.6:5000", "bearer_token": secret}), 0o600},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			path := writePeerConfig(t, c.body, c.mode)
			got, err := LoadPeers(path)
			if err == nil || len(got) != 0 {
				t.Fatalf("LoadPeers = %+v, %v; want refusal", got, err)
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error leaked bearer token: %v", err)
			}
		})
	}

	// A missing file is simply no peers; a symlink is not a regular 0600 file.
	if got, err := LoadPeers(filepath.Join(t.TempDir(), "missing.json")); err != nil || len(got) != 0 {
		t.Fatalf("missing file: %+v, %v", got, err)
	}
	target := writePeerConfig(t, valid, 0o600)
	link := filepath.Join(t.TempDir(), "link.json")
	if err := os.Symlink(target, link); err == nil {
		if _, err := LoadPeers(link); err == nil {
			t.Fatal("a symlinked peer config was accepted")
		}
	}
}

func TestTailscaleEndpointRules(t *testing.T) {
	ok := []string{
		"nucbox.tail1234.ts.net:5000", "[fd7a:115c:a1e0::1]:5000",
		"100.64.0.1:5000", "100.100.100.100:5000", "100.127.255.255:5000",
		"127.0.0.1:5000",
	}
	for _, a := range ok {
		if !peerEndpointAllowed(a) {
			t.Errorf("peerEndpointAllowed(%q) = false, want true", a)
		}
	}
	bad := []string{
		"100.63.255.255:5000", "100.128.0.1:5000", "10.0.0.1:5000", "127.0.0.2:5000",
		"localhost:5000", "nucbox:5000", "evil.ts.net.attacker.example:5000",
		"ts.net:5000", "a..ts.net:5000", "user@100.64.0.1:5000", "100.64.0.1:5000/path",
		"fd7a:115c:a1e1::1:5000", "100.64.0.1:0", "100.64.0.1:70000", "100.64.0.1:http",
	}
	for _, a := range bad {
		if peerEndpointAllowed(a) {
			t.Errorf("peerEndpointAllowed(%q) = true, want false", a)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// (a) An explicitly configured Tailscale peer is accepted, its token is attached only to that
// configured endpoint, and its state is decoded.
func TestConfiguredRemoteTailscalePeerIsAccepted(t *testing.T) {
	path := writePeerConfig(t, peerConfigJSON(map[string]string{
		"name": "nucbox", "addr": "100.64.1.2:5000", "bearer_token": secret,
	}), 0o600)
	peers, err := LoadPeers(path)
	if err != nil || len(peers) != 1 {
		t.Fatalf("LoadPeers = %+v, %v", peers, err)
	}
	var paths []string
	c, err := NewPeerClient(peers[0], time.Second)
	if err != nil {
		t.Fatalf("configured Tailscale peer refused: %v", err)
	}
	c.http.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "100.64.1.2:5000" {
			t.Errorf("request host = %q", req.URL.Host)
		}
		if req.Header.Get("Authorization") != "Bearer "+secret {
			t.Errorf("missing bearer token for configured peer: %q", req.Header.Get("Authorization"))
		}
		paths = append(paths, req.URL.Path)
		name := filepath.Base(req.URL.Path)
		body := fixture(t, map[string]string{"state": "snapshot.json", "queue": "queue.json", "history": "history.json"}[name])
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(body))), Header: make(http.Header)}, nil
	})
	v, err := c.View(context.Background())
	if err != nil || len(v.Snapshot.Runs) == 0 || len(v.Queue.Rows) == 0 {
		t.Fatalf("View = %+v, %v", v, err)
	}
	if len(paths) != 2 {
		t.Fatalf("paths = %v", paths)
	}
}

// (b) The loopback guard for auto-discovered descriptors is unchanged: even a Tailscale address
// in a live descriptor is refused, and Discover skips it.
func TestAutoDiscoveredNonLoopbackDescriptorIsStillRefused(t *testing.T) {
	dir := t.TempDir()
	d := baseDesc("lambe-remote", "")
	d.Addr = "100.64.1.2:5000"
	writeDescriptor(t, dir, "stateapi-remote.json", d)
	if got := DiscoverAll(discoverOpts(dir, Selector{})); len(got) != 0 {
		t.Fatalf("a non-loopback descriptor was discovered: %+v", got)
	}
	if _, err := Discover(discoverOpts(dir, Selector{})); err != ErrNoDaemon {
		t.Fatalf("Discover = %v, want ErrNoDaemon", err)
	}
	if _, err := NewClient(d, time.Second); err == nil {
		t.Fatal("NewClient accepted a non-loopback descriptor")
	}
}

func TestQueueReadAggregatesLocalAndConfiguredPeers(t *testing.T) {
	localSrv := apiServer(t, 200, nil)
	peerSrv := apiServer(t, 200, nil)
	dir := t.TempDir()
	d := baseDesc("lambe-local", "")
	d.Addr = strings.TrimPrefix(localSrv.URL, "http://")
	d.BearerToken = secret
	writeDescriptor(t, dir, "stateapi-local.json", d)
	path := writePeerConfig(t, peerConfigJSON(map[string]string{
		"name":         "nucbox",
		"addr":         strings.TrimPrefix(peerSrv.URL, "http://"),
		"bearer_token": secret,
	}), 0o600)
	m := New(Options{StateDir: dir, PeersPath: path, PidAlive: func(int) bool { return true },
		Identity: func(int) (string, error) { return "id-ok", nil }, Now: func() time.Time { return fixtureNow }})
	v, err := m.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v.Daemons != 2 || v.Skipped != 0 || len(v.Snapshot.Runs) != 6 || len(v.Queue.Rows) != 4 {
		t.Fatalf("view Daemons=%d Skipped=%d runs=%d rows=%d", v.Daemons, v.Skipped, len(v.Snapshot.Runs), len(v.Queue.Rows))
	}
	r := queuesHeader(t, m)
	if r.State != core.Connected || r.Reason != "" || !strings.Contains(r.Summarize(), "2 run daemons merged") {
		t.Fatalf("report = %+v", r.Header)
	}
	for _, s := range []string{r.Reason, fmt.Sprintf("%+v", r)} {
		if strings.Contains(s, secret) {
			t.Fatal("queues report leaked a peer token")
		}
	}
}

func TestPeerOnlyDeploymentReadsLivePeerWithoutTrackerFallback(t *testing.T) {
	peerSrv := apiServer(t, 200, nil)
	path := writePeerConfig(t, peerConfigJSON(map[string]string{
		"name":         "nucbox",
		"addr":         strings.TrimPrefix(peerSrv.URL, "http://"),
		"bearer_token": secret,
	}), 0o600)
	f := &fakeRunner{resp: map[string]result{}}
	m := New(Options{StateDir: t.TempDir(), PeersPath: path, Runner: f, Bin: "/fake/lambe",
		PidAlive: func(int) bool { return true }, Identity: func(int) (string, error) { return "id-ok", nil },
		Now: func() time.Time { return fixtureNow }})
	v, err := m.Read(context.Background())
	if err != nil || len(v.Snapshot.Runs) == 0 || v.Daemons != 1 || v.Source != "" {
		t.Fatalf("view = %+v, %v", v, err)
	}
	for _, c := range f.calls {
		if strings.Contains(c, "status") {
			t.Fatalf("remote peer read ran tracker fallback: %v", f.calls)
		}
	}
}

func TestUnreachablePeerDegradesGracefullyAndNeverLeaksToken(t *testing.T) {
	localSrv := apiServer(t, 200, nil)
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadAddr := strings.TrimPrefix(closed.URL, "http://")
	closed.Close()
	dir := t.TempDir()
	d := baseDesc("lambe-local", "")
	d.Addr = strings.TrimPrefix(localSrv.URL, "http://")
	d.BearerToken = secret
	writeDescriptor(t, dir, "stateapi-local.json", d)
	path := writePeerConfig(t, peerConfigJSON(
		map[string]string{"name": "dead", "addr": deadAddr, "bearer_token": secret},
		map[string]string{"name": "nucbox", "addr": strings.TrimPrefix(apiServer(t, 200, nil).URL, "http://"), "bearer_token": secret},
	), 0o600)
	m := New(Options{StateDir: dir, PeersPath: path, Timeout: time.Second, PidAlive: func(int) bool { return true },
		Identity: func(int) (string, error) { return "id-ok", nil }, Now: func() time.Time { return fixtureNow }})
	v, err := m.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v.Daemons != 2 || v.Skipped != 1 || v.SkippedErr == "" || len(v.Snapshot.Runs) != 6 {
		t.Fatalf("view Daemons=%d Skipped=%d err=%q runs=%d", v.Daemons, v.Skipped, v.SkippedErr, len(v.Snapshot.Runs))
	}
	r := queuesHeader(t, m)
	if r.State != core.Degraded || !strings.Contains(r.Reason, "1 of 3 run daemons could not be read") {
		t.Fatalf("report = %+v", r.Header)
	}
	if strings.Contains(r.Reason, secret) {
		t.Fatalf("reason leaked token: %q", r.Reason)
	}
}

func TestInsecurePeerConfigIsIgnoredWithANote(t *testing.T) {
	localSrv := apiServer(t, 200, nil)
	dir := t.TempDir()
	d := baseDesc("lambe-local", "")
	d.Addr = strings.TrimPrefix(localSrv.URL, "http://")
	d.BearerToken = secret
	writeDescriptor(t, dir, "stateapi-local.json", d)
	path := writePeerConfig(t, peerConfigJSON(map[string]string{
		"name": "nucbox", "addr": "100.64.0.5:5000", "bearer_token": secret,
	}), 0o644)
	m := New(Options{StateDir: dir, PeersPath: path, PidAlive: func(int) bool { return true },
		Identity: func(int) (string, error) { return "id-ok", nil }, Now: func() time.Time { return fixtureNow }})
	v, err := m.Read(context.Background())
	if err != nil || len(v.Snapshot.Runs) == 0 || v.Daemons != 0 {
		t.Fatalf("local read should still work: view=%+v err=%v", v, err)
	}
	r := queuesHeader(t, m)
	if r.State != core.Degraded || !strings.Contains(r.Reason, "0600") {
		t.Fatalf("report = %+v", r.Header)
	}
	if strings.Contains(r.Reason, secret) {
		t.Fatal("note leaked peer token")
	}
}

func TestDefaultPeersPathUsesEnvironment(t *testing.T) {
	want := filepath.Join(t.TempDir(), "peers.json")
	t.Setenv("ABACUS_LAMBE_PEERS", want)
	if got := DefaultPeersPath(); got != want {
		t.Fatalf("DefaultPeersPath() = %q, want %q", got, want)
	}
	// The explicit Module option wins over the environment.
	override := filepath.Join(t.TempDir(), "override.json")
	m := New(Options{PeersPath: override})
	if m.o.PeersPath != override {
		t.Fatal("PeersPath option lost")
	}
}

// A configured peer that fails with a 401 must not echo its token into the degraded reason.
func TestFailedPeerAuthIsSanitizedAndKeepsLocalData(t *testing.T) {
	localSrv := apiServer(t, 200, nil)
	dir := t.TempDir()
	d := baseDesc("lambe-local", "")
	d.Addr = strings.TrimPrefix(localSrv.URL, "http://")
	d.BearerToken = secret
	writeDescriptor(t, dir, "stateapi-local.json", d)
	unauth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"schema_version":1,"error":"unauthorized","message":"bad token"}`))
	}))
	t.Cleanup(unauth.Close)
	path := writePeerConfig(t, peerConfigJSON(map[string]string{
		"name": "wrong", "addr": strings.TrimPrefix(unauth.URL, "http://"), "bearer_token": secret,
	}), 0o600)
	m := New(Options{StateDir: dir, PeersPath: path, PidAlive: func(int) bool { return true },
		Identity: func(int) (string, error) { return "id-ok", nil }, Now: func() time.Time { return fixtureNow }})
	r := queuesHeader(t, m)
	if r.State != core.Degraded || len(r.Runs) == 0 || !strings.Contains(r.Reason, "401") {
		t.Fatalf("report = %+v", r.Header)
	}
	if strings.Contains(r.Reason, secret) {
		t.Fatalf("reason leaked token: %q", r.Reason)
	}
}

func TestLoopbackPeerStillNormalizesMalformedAddr(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:80@evil.example", "127.0.0.1:80/x", "127.0.0.1:", "127.0.0.1:0", "127.0.0.1:70000"} {
		p := Peer{Name: "local", Addr: addr, BearerToken: secret}
		if _, err := NewPeerClient(p, time.Second); err == nil {
			t.Errorf("NewPeerClient accepted %q", addr)
		}
	}
}

func TestReadSourceParallelizesQueueAndHistoryAndSkipsOnStateFailure(t *testing.T) {
	// A rendezvous barrier between /api/v1/queue and /api/v1/history proves both run concurrently
	// after /api/v1/state succeeds (a sequential implementation would deadlock until timeout).
	queueHit := make(chan struct{})
	historyHit := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/state":
			_, _ = w.Write(fixture(t, "snapshot.json"))
		case "/api/v1/queue":
			close(queueHit)
			select {
			case <-historyHit:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write(fixture(t, "queue.json"))
		case "/api/v1/history":
			close(historyHit)
			select {
			case <-queueHit:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write(fixture(t, "history.json"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	path := writePeerConfig(t, peerConfigJSON(map[string]string{
		"name": "macmini", "addr": strings.TrimPrefix(srv.URL, "http://"), "bearer_token": secret,
	}), 0o600)
	m := New(Options{StateDir: t.TempDir(), PeersPath: path, Timeout: 2 * time.Second, Now: func() time.Time { return fixtureNow }})
	v, err := m.Read(context.Background())
	if err != nil {
		t.Fatalf("parallel queue+history read failed: %v", err)
	}
	if len(v.Snapshot.Runs) == 0 || len(v.Queue.Rows) == 0 || len(v.History.Runs) == 0 {
		t.Fatalf("incomplete view: runs=%d queue=%d history=%d", len(v.Snapshot.Runs), len(v.Queue.Rows), len(v.History.Runs))
	}

	// When /api/v1/state fails, neither /api/v1/queue nor /api/v1/history should be dialed.
	var extraCalls atomic.Int32
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/state" {
			extraCalls.Add(1)
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(failing.Close)
	failPath := writePeerConfig(t, peerConfigJSON(map[string]string{
		"name": "offline", "addr": strings.TrimPrefix(failing.URL, "http://"), "bearer_token": secret,
	}), 0o600)
	mFail := New(Options{StateDir: t.TempDir(), PeersPath: failPath, Timeout: time.Second, Now: func() time.Time { return fixtureNow }})
	if _, err := mFail.Read(context.Background()); err == nil {
		t.Fatal("expected error from failing peer")
	}
	if got := extraCalls.Load(); got != 0 {
		t.Fatalf("failing /state still dialed /queue or /history %d times", got)
	}
}

func TestReadSourcesBoundsConcurrencyAndPreservesPerPeerAttribution(t *testing.T) {
	// 1. Concurrency cap: 14 peers must never exceed maxConcurrentSources simultaneous state reads.
	var inFlight, maxSeen atomic.Int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/state" {
			cur := inFlight.Add(1)
			for {
				prev := maxSeen.Load()
				if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(25 * time.Millisecond)
			inFlight.Add(-1)
			_, _ = w.Write(fixture(t, "snapshot.json"))
			return
		}
		if r.URL.Path == "/api/v1/queue" {
			_, _ = w.Write(fixture(t, "queue.json"))
			return
		}
		_, _ = w.Write(fixture(t, "history.json"))
	}))
	t.Cleanup(slow.Close)
	addr := strings.TrimPrefix(slow.URL, "http://")
	peerEntries := make([]map[string]string, 0, 14)
	for i := 0; i < 14; i++ {
		peerEntries = append(peerEntries, map[string]string{
			"name": fmt.Sprintf("peer-%02d", i), "addr": addr, "bearer_token": secret,
		})
	}
	capPath := writePeerConfig(t, peerConfigJSON(peerEntries...), 0o600)
	mCap := New(Options{StateDir: t.TempDir(), PeersPath: capPath, Timeout: 3 * time.Second, Now: func() time.Time { return fixtureNow }})
	vCap, err := mCap.Read(context.Background())
	if err != nil || vCap.Daemons != 14 {
		t.Fatalf("bounded read: daemons=%d err=%v", vCap.Daemons, err)
	}
	if peak := maxSeen.Load(); peak > maxConcurrentSources {
		t.Fatalf("peak concurrent source reads = %d, want <= %d", peak, maxConcurrentSources)
	}

	// 2. Per-peer attribution: runs omitting Machine inherit their peer/daemon machine,
	// remote peer health notes carry the peer prefix, and non-empty Queue.AsOf survives merge.
	peer1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/state":
			_, _ = w.Write([]byte(`{"schema_version":1,"daemon":{"machine":"nucbox"},"runs":[{"issue":"a-1","state":"running"}]}`))
		case "/api/v1/queue":
			// Unread queue on peer 1 (empty as_of + empty rows -> health note)
			_, _ = w.Write([]byte(`{"schema_version":1,"as_of":"","rows":[]}`))
		case "/api/v1/history":
			_, _ = w.Write([]byte(`{"schema_version":1,"as_of":"","runs":[]}`))
		}
	}))
	t.Cleanup(peer1.Close)
	peer2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/state":
			// Daemon omits machine -> falls back to peer name "macmini-andrew"
			_, _ = w.Write([]byte(`{"schema_version":1,"daemon":{},"runs":[{"issue":"b-1","state":"running"}]}`))
		case "/api/v1/queue":
			_, _ = w.Write([]byte(`{"schema_version":1,"as_of":"2026-12-28T19:00:00Z","rows":[{"id":"q-1","title":"Queued"}]}`))
		case "/api/v1/history":
			_, _ = w.Write([]byte(`{"schema_version":1,"as_of":"2026-12-28T19:00:00Z","runs":[]}`))
		}
	}))
	t.Cleanup(peer2.Close)

	mergePath := writePeerConfig(t, peerConfigJSON(
		map[string]string{"name": "nucbox", "addr": strings.TrimPrefix(peer1.URL, "http://"), "bearer_token": secret},
		map[string]string{"name": "macmini-andrew", "addr": strings.TrimPrefix(peer2.URL, "http://"), "bearer_token": secret},
	), 0o600)
	mMerge := New(Options{StateDir: t.TempDir(), PeersPath: mergePath, Timeout: 2 * time.Second, Now: func() time.Time { return fixtureNow }})
	v, err := mMerge.Read(context.Background())
	if err != nil {
		t.Fatalf("merged read: %v", err)
	}
	if len(v.Snapshot.Runs) != 2 || v.Snapshot.Runs[0].Machine != "nucbox" || v.Snapshot.Runs[1].Machine != "macmini-andrew" {
		t.Fatalf("merged run machines = %+v, want nucbox and macmini-andrew", v.Snapshot.Runs)
	}
	if v.Queue.AsOf != "2026-12-28T19:00:00Z" || v.History.AsOf != "2026-12-28T19:00:00Z" {
		t.Fatalf("merged AsOf lost: queue=%q history=%q", v.Queue.AsOf, v.History.AsOf)
	}
	foundPrefixedNote := false
	for _, n := range v.Notes {
		if strings.HasPrefix(n, "peer nucbox: ") {
			foundPrefixedNote = true
		}
	}
	if !foundPrefixedNote {
		t.Fatalf("remote peer health note missing peer prefix: %v", v.Notes)
	}
}
