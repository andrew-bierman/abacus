// Package lambeadapter is the factory.v1 adapter for lambe: one out-of-process
// program, `abacus adapter lambe`, that reads lambe's state API (or its CLI
// when no descriptor is live) and answers the public contract verbs. It
// imports only the standard library: the contract types are re-declared here
// in wire form, so nothing in internal/ can import this package and this
// package never reaches back into adapters/lambe/module.
package lambe

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Run dispatches one adapter verb: version, doctor, lanes, attention, runs,
// queue, history or act. Exit 1 for a failed check, read or command, 2 for
// usage.
//
// Leading flags name the lambe abacus resolved (see internal/app):
// --lambe-bin, --lambe-config and --lambe-state-dir, in either
// "--flag value" or "--flag=value" form. They beat LAMBE_BIN,
// LAMBE_CONFIG and LAMBE_STATE_DIR, so the subprocess runs the same lambe
// abacus found, not whatever PATH happens to give it.
func Run(args []string) int {
	flagLambeBin, flagLambeConfig, flagLambeStateDir = "", "", ""
	for len(args) > 0 && strings.HasPrefix(args[0], "--lambe-") {
		name, value, ok := strings.Cut(args[0], "=")
		if !ok {
			if len(args) < 2 {
				fmt.Fprintf(os.Stderr, "%s needs a value\n", name)
				return 2
			}
			value = args[1]
			args = args[1:]
		}
		switch name {
		case "--lambe-bin":
			flagLambeBin = value
		case "--lambe-config":
			flagLambeConfig = value
		case "--lambe-state-dir":
			flagLambeStateDir = value
		default:
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", name)
			return 2
		}
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter lambe [--lambe-bin BIN] [--lambe-config PATH] [--lambe-state-dir DIR] <version|doctor|lanes|attention|runs|queue|history|act> ...")
		return 2
	}
	switch args[0] {
	case "version":
		return runVersion(args[1:])
	case "doctor":
		return runDoctor(args[1:])
	case "lanes":
		return runLanes(args[1:])
	case "attention":
		return runAttention(args[1:])
	case "runs":
		return runRuns(args[1:])
	case "queue":
		return runQueue(args[1:])
	case "history":
		return runHistory(args[1:])
	case "act":
		return runAct(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown verb: %s\n", args[0])
		return 2
	}
}

func wantJSON(args []string) bool {
	for _, a := range args {
		if a == "--json" || a == "-json" {
			return true
		}
	}
	return false
}

func emit(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	fmt.Println(string(b))
}

// --- lambe access -----------------------------------------------------------

// flagLambeBin, flagLambeConfig and flagLambeStateDir are the --lambe-*
// flags Run parsed before the verb; they beat the LAMBE_* environment.
var flagLambeBin, flagLambeConfig, flagLambeStateDir string

func lambeBin() string {
	if flagLambeBin != "" {
		return flagLambeBin
	}
	if v := os.Getenv("LAMBE_BIN"); v != "" {
		return v
	}
	return "lambe"
}

func lambeConfig() string {
	if flagLambeConfig != "" {
		return flagLambeConfig
	}
	return os.Getenv("LAMBE_CONFIG")
}

// stateDir is lambe's documented default: $LAMBE_STATE_DIR, else
// ~/.local/state/lambe (lambe never reads XDG_STATE_HOME).
func stateDir() string {
	if flagLambeStateDir != "" {
		return flagLambeStateDir
	}
	if d := os.Getenv("LAMBE_STATE_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "state", "lambe")
}

type descriptor struct {
	SchemaVersion int    `json:"schema_version"`
	Instance      string `json:"instance"`
	Addr          string `json:"addr"`
	BearerToken   string `json:"bearer_token"`
	PID           int    `json:"pid"`
}

// findDescriptors returns every live-looking descriptor, in directory
// order: schema 1, a token, a loopback address. No liveness probe: a stale
// descriptor fails the GET and the caller tries the next one, then the CLI.
func findDescriptors() []descriptor {
	dir := stateDir()
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(dir, "live"))
	if err != nil {
		return nil
	}
	var out []descriptor
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "stateapi-") || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, "live", e.Name()))
		if err != nil {
			continue
		}
		var d descriptor
		if json.Unmarshal(b, &d) != nil || d.SchemaVersion != 1 || d.BearerToken == "" || d.Addr == "" {
			continue
		}
		host := d.Addr
		if i := strings.LastIndex(host, ":"); i >= 0 {
			host = host[:i]
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			continue
		}
		out = append(out, d)
	}
	return out
}

// tryDescriptors GETs path from each descriptor in turn, returning the first
// answer whose schema_version is 1.
func tryDescriptors(ctx context.Context, path string, out any) bool {
	for _, d := range findDescriptors() {
		if err := stateGet(ctx, d, path, out); err == nil {
			if s, ok := out.(interface{ schemaVersion() int }); ok && s.schemaVersion() == 1 {
				return true
			}
			// Fall through on a schema mismatch: a newer daemon may sit
			// behind a stale descriptor.
		}
	}
	return false
}

func stateGet(ctx context.Context, d descriptor, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+d.Addr+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+d.BearerToken)
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("state API %s: status %d", path, resp.StatusCode)
	}
	return json.Unmarshal(body, out)
}

// lambeRun runs the lambe CLI and returns stdout. A non-zero exit with
// stdout still counts as an answer (doctor reports failures that way).
func lambeRun(ctx context.Context, args ...string) ([]byte, int, error) {
	out, exit, _, err := lambeOutput(ctx, args...)
	return out, exit, err
}

// lambeOutput is lambeRun with what lambe said on stderr.
func lambeOutput(ctx context.Context, args ...string) ([]byte, int, string, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, lambeBin(), args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second // something lambe started may still hold its output
	err := cmd.Run()
	if ctx.Err() != nil { // killed: whatever it wrote is not an answer
		return nil, -1, stderr.String(), fmt.Errorf("lambe %s did not answer in time", args[0])
	}
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return stdout.Bytes(), ee.ExitCode(), stderr.String(), nil
		}
		if len(bytes.TrimSpace(stdout.Bytes())) == 0 {
			return nil, -1, stderr.String(), fmt.Errorf("%s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
		}
	}
	return stdout.Bytes(), 0, stderr.String(), nil
}

// --- wire types (factory.v1, re-declared; see docs/factory-contract.md) ----

type lambeRunDoc struct {
	Issue          string `json:"issue"`
	Session        string `json:"session"`
	Attempt        int    `json:"attempt"`
	State          string `json:"state"`
	LastEventAge   string `json:"last_event_age"`
	LastEventAt    string `json:"last_event_at"`
	Phase          string `json:"phase"`
	Workflow       string `json:"workflow"`
	Machine        string `json:"machine"`
	Actor          string `json:"actor"`
	LastActivityAt string `json:"last_activity_at"`
	Stalled        bool   `json:"stalled"`
}

type lambeNeedsHuman struct {
	Issue  string `json:"issue"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
	Since  string `json:"since"`
}

type lambeSnapshot struct {
	SchemaVersion int               `json:"schema_version"`
	Daemon        lambeDaemon       `json:"daemon"`
	Runs          []lambeRunDoc     `json:"runs"`
	NeedsHuman    []lambeNeedsHuman `json:"needs_human"`
	// stateAPI is true when read from a live state API, not the CLI
	// tracker subset: only then do runs/attention carry a daemon machine.
	stateAPI bool
	stores   []string // the stores the CLI answered for, when its config has several
}

func (s *lambeSnapshot) schemaVersion() int { return s.SchemaVersion }

type lambeDaemon struct {
	Machine string `json:"machine"`
}

type lambeBlocker struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type lambeQueueRow struct {
	ID       string         `json:"id"`
	Title    string         `json:"title"`
	Blocked  bool           `json:"blocked"`
	Blockers []lambeBlocker `json:"blockers"`
}

type lambeQueue struct {
	SchemaVersion int             `json:"schema_version"`
	Daemon        lambeDaemon     `json:"daemon"`
	Rows          []lambeQueueRow `json:"rows"`
	stateAPI      bool
}

func (q *lambeQueue) schemaVersion() int { return q.SchemaVersion }

type lambeHistoryRun struct {
	Issue     string `json:"issue"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Phase     string `json:"phase"`
	Outcome   string `json:"outcome"`
	Attempt   int    `json:"attempt"`
	UpdatedAt string `json:"updated_at"`
}

type lambeHistory struct {
	SchemaVersion int               `json:"schema_version"`
	Daemon        lambeDaemon       `json:"daemon"`
	Runs          []lambeHistoryRun `json:"runs"`
}

func (h *lambeHistory) schemaVersion() int { return h.SchemaVersion }

// fillDaemonMachine attributes runs with no machine of their own to the
// daemon that reported them, as the in-process read does.
func fillDaemonMachine(s *lambeSnapshot) {
	if s.Daemon.Machine == "" {
		return
	}
	for i := range s.Runs {
		if s.Runs[i].Machine == "" {
			s.Runs[i].Machine = s.Daemon.Machine
		}
	}
}

// readSnapshot prefers the state API, falls back to `lambe status -json`.
func readSnapshot(ctx context.Context) (lambeSnapshot, error) {
	var s lambeSnapshot
	if tryDescriptors(ctx, "/api/v1/state", &s) {
		s.stateAPI = true
		fillDaemonMachine(&s)
		return s, nil
	}
	var doc struct {
		lambeSnapshot
		Stores []struct {
			Name     string         `json:"name"`
			Error    string         `json:"error"`
			Snapshot *lambeSnapshot `json:"snapshot"`
		} `json:"stores"`
	}
	if err := lambeJSON(ctx, &doc, "status", "-json"); err != nil {
		return lambeSnapshot{}, err
	}
	if doc.SchemaVersion != 1 {
		return lambeSnapshot{}, fmt.Errorf("status: schema_version %d, want 1", doc.SchemaVersion)
	}
	// No fill here: the tracker subset has no machine on its runs, and the
	// in-process read leaves them on the local lane. Filling from the
	// daemon would split one run across two lanes when merged.
	s = doc.lambeSnapshot
	for _, st := range doc.Stores { // one config can supervise several stores: each has its own document
		if st.Error != "" || st.Snapshot == nil || st.Snapshot.SchemaVersion != 1 {
			return lambeSnapshot{}, fmt.Errorf("store %s could not be read: %s", st.Name, cmp.Or(st.Error, "no snapshot this adapter understands"))
		}
		s.Runs = append(s.Runs, st.Snapshot.Runs...)
		s.NeedsHuman = append(s.NeedsHuman, st.Snapshot.NeedsHuman...)
		s.stores = append(s.stores, st.Name)
	}
	return s, nil
}

// lambeJSON runs one read command with the resolved config and decodes its answer. An answer that is
// not JSON is an error that carries what lambe said on stderr.
func lambeJSON(ctx context.Context, out any, args ...string) error {
	if cfg := lambeConfig(); cfg != "" {
		args = append(args, "--config", cfg)
	}
	b, _, diag, err := lambeOutput(ctx, args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, out); err != nil {
		line, _, _ := strings.Cut(strings.TrimSpace(diag), "\n")
		return fmt.Errorf("lambe %s: %s", args[0], cmp.Or(line, "unreadable answer"))
	}
	return nil
}

// perStore reads a command that answers for one store: once, or once a store when the config has several.
func perStore(ctx context.Context, read func(extra ...string) error) error {
	first := read()
	if first == nil {
		return nil
	}
	s, err := readSnapshot(ctx)
	if err != nil || len(s.stores) == 0 {
		return first
	}
	for _, name := range s.stores {
		if err := read("--store", name); err != nil {
			return fmt.Errorf("store %s: %w", name, err)
		}
	}
	return nil
}

func readQueue(ctx context.Context) (lambeQueue, error) {
	var q lambeQueue
	if tryDescriptors(ctx, "/api/v1/queue", &q) {
		q.stateAPI = true
		return q, nil
	}
	err := perStore(ctx, func(extra ...string) error {
		var one lambeQueue
		if err := lambeJSON(ctx, &one, append([]string{"queue", "--json"}, extra...)...); err != nil {
			return err
		}
		if one.SchemaVersion != 1 {
			return fmt.Errorf("queue: schema_version %d, want 1", one.SchemaVersion)
		}
		q.Rows = append(q.Rows, one.Rows...)
		return nil
	})
	if err != nil {
		return lambeQueue{}, err
	}
	return q, nil
}

// readHistory prefers the state API, falls back to `lambe history --json`.
func readHistory(ctx context.Context) (lambeHistory, error) {
	var h lambeHistory
	if tryDescriptors(ctx, "/api/v1/history", &h) {
		return h, nil
	}
	err := perStore(ctx, func(extra ...string) error {
		var one lambeHistory
		if err := lambeJSON(ctx, &one, append([]string{"history", "--json"}, extra...)...); err != nil {
			return err
		}
		if one.SchemaVersion != 1 {
			return fmt.Errorf("history: schema_version %d, want 1", one.SchemaVersion)
		}
		h.Runs = append(h.Runs, one.Runs...)
		return nil
	})
	if err != nil {
		return lambeHistory{}, err
	}
	return h, nil
}

// readFailed answers a read that failed: an error document and exit 1, never an empty list. "Could not
// look" and "nothing running" must not look the same.
func readFailed(err error) int {
	fmt.Fprintln(os.Stderr, err)
	emit(map[string]any{"schema_version": 1, "error": map[string]any{"code": "failed", "message": err.Error()}})
	return 1
}

// --- verbs ------------------------------------------------------------------

func runVersion(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter lambe version --json")
		return 2
	}
	version := "unknown"
	if out, _, err := lambeRun(context.Background(), "version", "--json"); err == nil {
		var v struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(out, &v) == nil && v.Version != "" {
			version = v.Version
		}
	}
	emit(map[string]any{
		"version":     version,
		"api_version": 1,
		"capabilities": map[string]bool{
			"lanes": true, "attention": true, "runs": true, "queue": true,
			"history": true, "actions": true, "preview": true,
			"idempotency": true, "expect_state": true, "reason": true,
			"workflow": true, "read_only": false,
		},
	})
	return 0
}

func runDoctor(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter lambe doctor -json")
		return 2
	}
	argv := []string{"doctor", "-json"}
	if cfg := lambeConfig(); cfg != "" {
		argv = append(argv, "-config", cfg)
	}
	out, _, err := lambeRun(context.Background(), argv...)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Print(string(out))
	if !bytes.HasSuffix(out, []byte("\n")) {
		fmt.Println()
	}
	// Exit 1 iff any check fails, as the contract says.
	var checks []struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(out, &checks) == nil {
		for _, c := range checks {
			if c.Status == "fail" {
				return 1
			}
		}
	}
	return 0
}

func hostOf(machine string) string {
	if h := strings.TrimSpace(machine); h != "" {
		return h
	}
	return "local"
}

func runState(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func toneOf(state string, stalled bool) string {
	if stalled || state == "failed" {
		return "fail"
	}
	switch state {
	case "running":
		return "ok"
	case "deferred":
		return "warn"
	}
	return "muted"
}

type laneItem struct {
	Key      string `json:"key"`
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Host     string `json:"host"`
	Step     string `json:"step,omitempty"`
	State    string `json:"state"`
	Workflow string `json:"workflow,omitempty"`
	Actor    string `json:"actor,omitempty"`
	Duration string `json:"duration,omitempty"`
	Stalled  bool   `json:"stalled,omitempty"`
	Tone     string `json:"tone"`
}

type lane struct {
	Host         string     `json:"host"`
	ActiveCount  int        `json:"active_count"`
	BlockedCount int        `json:"blocked_count"`
	StalledCount int        `json:"stalled_count"`
	Items        []laneItem `json:"items"`
}

func laneFromRun(r lambeRunDoc) laneItem {
	host := hostOf(r.Machine)
	step := strings.TrimSpace(r.Phase)
	if step == "" {
		step = strings.TrimSpace(r.Workflow)
	}
	state := runState(r.State)
	if state == "" {
		state = "unknown"
	}
	return laneItem{
		Key: "run:" + host + ":" + strings.TrimSpace(r.Issue), Kind: "run",
		ID: strings.TrimSpace(r.Issue), Host: host, Step: step, State: state,
		Workflow: strings.TrimSpace(r.Workflow), Actor: strings.TrimSpace(r.Actor),
		Duration: strings.TrimSpace(r.LastEventAge), Stalled: r.Stalled, Tone: toneOf(state, r.Stalled),
	}
}

func buildLanes(snap lambeSnapshot) []lane {
	lanes := []lane{}
	byHost := map[string]*lane{}
	var order []string
	for _, r := range snap.Runs {
		host := hostOf(r.Machine)
		l, ok := byHost[host]
		if !ok {
			l = &lane{Host: host}
			byHost[host] = l
			order = append(order, host)
		}
		l.Items = append(l.Items, laneFromRun(r))
	}
	for _, l := range byHost {
		for _, it := range l.Items {
			switch {
			case it.Stalled:
				l.StalledCount++
			case it.State == "failed" || it.State == "deferred":
				l.BlockedCount++
			case it.State != "settled" && it.State != "canceled":
				l.ActiveCount++
			}
		}
	}
	lanes = make([]lane, 0, len(order))
	for _, h := range order {
		lanes = append(lanes, *byHost[h])
	}
	sort.Slice(lanes, func(i, j int) bool {
		if lanes[i].StalledCount != lanes[j].StalledCount {
			return lanes[i].StalledCount > lanes[j].StalledCount
		}
		if lanes[i].BlockedCount != lanes[j].BlockedCount {
			return lanes[i].BlockedCount > lanes[j].BlockedCount
		}
		if lanes[i].ActiveCount != lanes[j].ActiveCount {
			return lanes[i].ActiveCount > lanes[j].ActiveCount
		}
		return lanes[i].Host < lanes[j].Host
	})
	return lanes
}

func runLanes(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter lambe lanes --json")
		return 2
	}
	snap, err := readSnapshot(context.Background())
	if err != nil {
		return readFailed(err)
	}
	emit(map[string]any{"schema_version": 1, "lanes": buildLanes(snap)})
	return 0
}

type attentionItem struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Host   string `json:"host,omitempty"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
	Since  string `json:"since,omitempty"`
	Tone   string `json:"tone"`
}

func attentionPriority(kind string) int {
	switch kind {
	case "needs-input":
		return 0
	case "stalled":
		return 1
	case "failed":
		return 2
	case "blocked":
		return 3
	}
	return 5
}

func buildAttention(snap lambeSnapshot, q lambeQueue) []attentionItem {
	out := []attentionItem{}
	seen := map[string]bool{}
	add := func(it attentionItem) {
		k := it.Kind + "\x00" + strings.ToLower(it.ID) + "\x00" + strings.ToLower(it.Host)
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, it)
	}
	// A run's attention host is its machine, empty when it has none: the
	// in-process read does not invent "local" for attention, only for lanes.
	runHost := func(id string) string {
		for _, r := range snap.Runs {
			if strings.TrimSpace(r.Issue) == id && strings.TrimSpace(r.Machine) != "" {
				return strings.TrimSpace(r.Machine)
			}
		}
		return ""
	}
	for _, nh := range snap.NeedsHuman {
		reason := strings.TrimSpace(nh.Reason)
		if reason == "" {
			reason = "needs input"
		}
		host := ""
		if snap.stateAPI {
			host = strings.TrimSpace(snap.Daemon.Machine)
		}
		if host == "" {
			host = runHost(strings.TrimSpace(nh.Issue))
		}
		add(attentionItem{Kind: "needs-input", ID: strings.TrimSpace(nh.Issue), Host: host,
			Reason: reason, Detail: strings.TrimSpace(nh.Detail), Since: strings.TrimSpace(nh.Since), Tone: "fail"})
	}
	for _, r := range snap.Runs {
		host := strings.TrimSpace(r.Machine)
		if r.Stalled {
			add(attentionItem{Kind: "stalled", ID: strings.TrimSpace(r.Issue), Host: host,
				Reason: "stalled", Detail: strings.TrimSpace(r.Phase), Since: strings.TrimSpace(r.LastEventAge), Tone: "fail"})
		} else if runState(r.State) == "failed" {
			add(attentionItem{Kind: "failed", ID: strings.TrimSpace(r.Issue), Host: host,
				Reason: "failed", Detail: strings.TrimSpace(r.Phase), Since: strings.TrimSpace(r.LastEventAge), Tone: "fail"})
		}
	}
	for _, row := range q.Rows {
		if !row.Blocked {
			continue
		}
		detail := strings.TrimSpace(row.Title)
		if len(row.Blockers) > 0 {
			var ids []string
			for _, b := range row.Blockers {
				if id := strings.TrimSpace(b.ID); id != "" {
					ids = append(ids, id)
				}
			}
			if len(ids) > 0 {
				detail = "blocked by " + strings.Join(ids, ", ")
			}
		}
		blockedHost := ""
		if q.stateAPI {
			blockedHost = strings.TrimSpace(q.Daemon.Machine)
		}
		add(attentionItem{Kind: "blocked", ID: strings.TrimSpace(row.ID), Host: blockedHost, Reason: "blocked", Detail: detail, Tone: "warn"})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if pi, pj := attentionPriority(out[i].Kind), attentionPriority(out[j].Kind); pi != pj {
			return pi < pj
		}
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].Host < out[j].Host
	})
	return out
}

func runAttention(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter lambe attention --json")
		return 2
	}
	ctx := context.Background()
	snap, err := readSnapshot(ctx)
	if err != nil {
		return readFailed(err)
	}
	q, err := readQueue(ctx)
	if err != nil {
		return readFailed(err)
	}
	emit(map[string]any{"schema_version": 1, "attention": buildAttention(snap, q)})
	return 0
}

type runDoc struct {
	ID             string `json:"id"`
	Session        string `json:"session,omitempty"`
	Attempt        int    `json:"attempt,omitempty"`
	State          string `json:"state"`
	LastEventAge   string `json:"last_event_age,omitempty"`
	LastEventAt    string `json:"last_event_at,omitempty"`
	Phase          string `json:"phase,omitempty"`
	Workflow       string `json:"workflow,omitempty"`
	Machine        string `json:"machine,omitempty"`
	Actor          string `json:"actor,omitempty"`
	LastActivityAt string `json:"last_activity_at,omitempty"`
	Stalled        bool   `json:"stalled,omitempty"`
}

func runRuns(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter lambe runs --json")
		return 2
	}
	snap, err := readSnapshot(context.Background())
	if err != nil {
		return readFailed(err)
	}
	runs := make([]runDoc, 0, len(snap.Runs))
	for _, r := range snap.Runs {
		runs = append(runs, runDoc{
			ID: r.Issue, Session: r.Session, Attempt: r.Attempt, State: r.State,
			LastEventAge: r.LastEventAge, LastEventAt: r.LastEventAt, Phase: r.Phase,
			Workflow: r.Workflow, Machine: r.Machine, Actor: r.Actor,
			LastActivityAt: r.LastActivityAt, Stalled: r.Stalled,
		})
	}
	emit(map[string]any{"schema_version": 1, "runs": runs})
	return 0
}

func runQueue(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter lambe queue --json")
		return 2
	}
	q, err := readQueue(context.Background())
	if err != nil {
		return readFailed(err)
	}
	type blocker struct {
		ID    string `json:"id"`
		Title string `json:"title,omitempty"`
	}
	type item struct {
		ID       string    `json:"id"`
		Title    string    `json:"title,omitempty"`
		Blocked  bool      `json:"blocked,omitempty"`
		Machine  string    `json:"machine,omitempty"`
		Blockers []blocker `json:"blockers,omitempty"`
	}
	items := make([]item, 0, len(q.Rows))
	for _, row := range q.Rows {
		it := item{ID: row.ID, Title: row.Title, Blocked: row.Blocked}
		if q.stateAPI {
			it.Machine = strings.TrimSpace(q.Daemon.Machine)
		}
		for _, b := range row.Blockers {
			it.Blockers = append(it.Blockers, blocker{ID: b.ID, Title: b.Title})
		}
		items = append(items, it)
	}
	emit(map[string]any{"schema_version": 1, "queue": items})
	return 0
}

func runHistory(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter lambe history --json")
		return 2
	}
	type item struct {
		ID        string `json:"id"`
		Title     string `json:"title,omitempty"`
		State     string `json:"state,omitempty"`
		Phase     string `json:"phase,omitempty"`
		Outcome   string `json:"outcome,omitempty"`
		Attempt   int    `json:"attempt,omitempty"`
		UpdatedAt string `json:"updated_at,omitempty"`
	}
	items := []item{}
	h, err := readHistory(context.Background())
	if err != nil {
		return readFailed(err)
	}
	for _, r := range h.Runs {
		items = append(items, item{ID: r.Issue, Title: r.Title, State: r.State, Phase: r.Phase, Outcome: r.Outcome, Attempt: r.Attempt, UpdatedAt: r.UpdatedAt})
	}
	emit(map[string]any{"schema_version": 1, "history": items})
	return 0
}

func runAct(args []string) int {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter lambe act <add|retry|stop> ID [--json] [--apply] [--idempotency-key K] [--expect-state S] [--workflow W] [--reason R] [--host H] [--instance I] [--via V]")
		return 2
	}
	verb, id := args[0], args[1]
	switch verb {
	case "add", "retry", "stop":
	default:
		fmt.Fprintf(os.Stderr, "unknown act verb: %s\n", verb)
		return 2
	}
	argv := []string{"act", verb, id, "--json"}
	hasHost, hasStateDir, hasConfig := false, false, false
	for i := 2; i < len(args); i++ {
		switch args[i] {
		case "--apply", "--json":
			argv = append(argv, args[i])
		case "--idempotency-key", "--expect-state", "--workflow", "--reason", "--host", "--instance", "--via", "--timeout", "--state-dir", "--config":
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "%s needs a value\n", args[i])
				return 2
			}
			argv = append(argv, args[i], args[i+1])
			if args[i] == "--host" {
				hasHost = true
			}
			if args[i] == "--state-dir" {
				hasStateDir = true
			}
			if args[i] == "--config" {
				hasConfig = true
			}
			i++
		default:
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", args[i])
			return 2
		}
	}
	// The resolved config is the one abacus set up; pass it unless the
	// caller already named one.
	if !hasConfig {
		if cfg := lambeConfig(); cfg != "" {
			argv = append(argv, "--config", cfg)
		}
	}
	// On another machine lambe uses that host's configured state directories;
	// locally, honour $LAMBE_STATE_DIR when the caller did not say one.
	if !hasHost && !hasStateDir {
		if d := os.Getenv("LAMBE_STATE_DIR"); d != "" {
			argv = append(argv, "--state-dir", d)
		}
	}
	out, exit, err := lambeRun(context.Background(), argv...)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Print(string(out))
	if !bytes.HasSuffix(out, []byte("\n")) {
		fmt.Println()
	}
	return exit
}
