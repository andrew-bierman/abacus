// Package omnigent is the factory.v1 adapter for Omnigent (omnigent-ai/omnigent):
// one out-of-process program, `abacus adapter omnigent`, that reads the
// Omnigent server's session list and answers the public contract verbs.
// Read-only: Omnigent has no idempotent, previewable act verb, so capabilities
// claim lanes/attention/runs only and actions stays false.
//
// It imports only the standard library: the contract types are re-declared
// here in wire form, so nothing in internal/ can import this package and
// this package never reaches back into internal/.
package omnigent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// Run dispatches one adapter verb: version, doctor, lanes, attention or runs.
// Exit 0 even for structured errors, 1 for a failed check or command, 2 for usage.
//
// Leading flags name the omnigent abacus resolved: --omnigent-bin and
// --server-url, in either "--flag value" or "--flag=value" form. They beat
// OMNIGENT_BIN and OMNIGENT_SERVER_URL, so the subprocess runs the same
// omnigent abacus found, not whatever PATH happens to give it.
func Run(args []string) int {
	flagOmnigentBin, flagServerURL = "", ""
	for len(args) > 0 && strings.HasPrefix(args[0], "--omnigent-") {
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
		case "--omnigent-bin":
			flagOmnigentBin = value
		case "--server-url":
			flagServerURL = value
		default:
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", name)
			return 2
		}
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter omnigent [--omnigent-bin BIN] [--server-url URL] <version|doctor|lanes|attention|runs> ...")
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
	case "act":
		fmt.Fprintln(os.Stderr, "omnigent adapter is read-only: actions is not claimed (omnigent has no idempotent, previewable act verb)")
		return 2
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

// --- omnigent access ---------------------------------------------------------

var flagOmnigentBin, flagServerURL string

func omnigentBin() string {
	if flagOmnigentBin != "" {
		return flagOmnigentBin
	}
	if v := os.Getenv("OMNIGENT_BIN"); v != "" {
		return v
	}
	return "omnigent"
}

func serverURL() string {
	if flagServerURL != "" {
		return strings.TrimRight(flagServerURL, "/")
	}
	if v := os.Getenv("OMNIGENT_SERVER_URL"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return ""
}

// omnigentRun runs the omnigent CLI and returns stdout. A non-zero exit with
// stdout still counts as an answer.
func omnigentRun(ctx context.Context, args ...string) ([]byte, int, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, omnigentBin(), args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return stdout.Bytes(), ee.ExitCode(), nil
		}
		if len(bytes.TrimSpace(stdout.Bytes())) == 0 {
			return nil, -1, fmt.Errorf("%s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
		}
	}
	return stdout.Bytes(), 0, nil
}

func httpGet(ctx context.Context, u string, out any) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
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
		return fmt.Errorf("GET %s: status %d", u, resp.StatusCode)
	}
	return json.Unmarshal(body, out)
}

// --- wire types (factory.v1, re-declared; see docs/factory-contract.md) ----

// omnigentSession is one SessionListItem of GET /v1/sessions
// (omnigent/server/schemas.py SessionListItem): id, status
// (idle|running|waiting|failed), epoch-second created_at/updated_at,
// title, agent_name, harness, host_id, runner_id and
// pending_elicitations_count. Only the fields the contract uses are decoded.
type omnigentSession struct {
	ID                       string `json:"id"`
	Status                   string `json:"status"`
	CreatedAt                int64  `json:"created_at"`
	UpdatedAt                int64  `json:"updated_at"`
	Title                    string `json:"title,omitempty"`
	AgentName                string `json:"agent_name,omitempty"`
	Harness                  string `json:"harness,omitempty"`
	HostID                   string `json:"host_id,omitempty"`
	RunnerID                 string `json:"runner_id,omitempty"`
	PendingElicitationsCount int    `json:"pending_elicitations_count"`
	BlockedOn                string `json:"blocked_on,omitempty"`
	Archived                 bool   `json:"archived,omitempty"`
}

// omnigentSessionList is the GET /v1/sessions page (SessionList):
// {object:"list", data:[...], first_id, last_id, has_more}.
type omnigentSessionList struct {
	Data    []omnigentSession `json:"data"`
	LastID  string            `json:"last_id,omitempty"`
	HasMore bool              `json:"has_more"`
}

// omnigentHostStatus is `omnigent host status --sessions --json`:
// {daemons:[{target, mode, server_url, pid, process, host_id, host_status,
// sessions:[SessionListItem], error}]} (omnigent/cli.py _base_daemon_status_payload).
type omnigentHostStatus struct {
	Daemons []omnigentDaemon `json:"daemons"`
}

type omnigentDaemon struct {
	Target     string            `json:"target"`
	Mode       string            `json:"mode,omitempty"`
	ServerURL  string            `json:"server_url,omitempty"`
	PID        int               `json:"pid,omitempty"`
	Process    string            `json:"process,omitempty"`
	HostID     string            `json:"host_id,omitempty"`
	HostStatus string            `json:"host_status,omitempty"`
	Sessions   []omnigentSession `json:"sessions"`
	Error      string            `json:"error,omitempty"`
}

// omnigentDiagnose is `omnigent diagnose --json` (omnigent/diagnostics.py
// collect_snapshot): cli_version, server_version, server_url, auth_source,
// auth_source_origin, os, python. Read-only; no server is started.
type omnigentDiagnose struct {
	CLIVersion    string `json:"cli_version"`
	ServerVersion string `json:"server_version,omitempty"`
	ServerURL     string `json:"server_url,omitempty"`
	AuthSource    string `json:"auth_source,omitempty"`
	OS            string `json:"os,omitempty"`
	Python        string `json:"python,omitempty"`
}

// omnigentInfo is the subset of GET /v1/info (ServerInfoResponse in
// omnigent/server/app.py) the adapter reads: server_version and
// factory_available.
type omnigentInfo struct {
	ServerVersion    string `json:"server_version"`
	FactoryAvailable bool   `json:"factory_available"`
}

// --- verbs ------------------------------------------------------------------

// isVersionToken reports whether f looks like a dotted numeric version
// ("0.27.0", "v1.2"), as printed by `omnigent --version`.
func isVersionToken(f string) bool {
	f = strings.TrimPrefix(f, "v")
	if f == "" {
		return false
	}
	for _, part := range strings.Split(f, ".") {
		if part == "" {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

func runVersion(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter omnigent version --json")
		return 2
	}
	version := "unknown"
	if out, _, err := omnigentRun(context.Background(), "--version"); err == nil {
		// `omnigent --version` prints e.g. "omnigent 0.27.0 (built ...)".
		for _, f := range strings.Fields(string(out)) {
			if isVersionToken(f) {
				version = strings.TrimPrefix(f, "v")
				break
			}
		}
	}
	emit(map[string]any{
		"version":     version,
		"api_version": 1,
		"capabilities": map[string]bool{
			"lanes": true, "attention": true, "runs": true, "read_only": true,
		},
	})
	return 0
}

func runDoctor(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter omnigent doctor -json")
		return 2
	}
	checks := []map[string]any{}
	out, _, err := omnigentRun(context.Background(), "diagnose", "--json")
	if err != nil {
		checks = append(checks, map[string]any{"name": "omnigent", "status": "fail", "detail": err.Error()})
	} else {
		var d omnigentDiagnose
		if json.Unmarshal(out, &d) != nil || d.CLIVersion == "" {
			checks = append(checks, map[string]any{"name": "omnigent", "status": "fail", "detail": "unreadable diagnose output"})
		} else {
			checks = append(checks, map[string]any{"name": "omnigent", "status": "ok", "detail": "cli " + d.CLIVersion})
			if d.ServerVersion != "" {
				checks = append(checks, map[string]any{"name": "server", "status": "ok", "detail": "server " + d.ServerVersion})
			} else {
				checks = append(checks, map[string]any{"name": "server", "status": "warn", "detail": "no server version reported by diagnose (no server configured or reachable)"})
			}
		}
	}
	// With a server URL, probe the unauthed /v1/info directly: it is the
	// only read that proves the server answers, without starting one.
	if base := serverURL(); base != "" {
		var info omnigentInfo
		if err := httpGet(context.Background(), base+"/v1/info", &info); err != nil {
			checks = append(checks, map[string]any{"name": "server-info", "status": "fail", "detail": err.Error()})
		} else {
			detail := "server " + info.ServerVersion
			if info.FactoryAvailable {
				detail += ", factory available"
			}
			checks = append(checks, map[string]any{"name": "server-info", "status": "ok", "detail": detail})
		}
	}
	emit(checks)
	for _, c := range checks {
		if c["status"] == "fail" {
			return 1
		}
	}
	return 0
}

// readSessions returns every session from the server HTTP API when a server
// URL is configured, else from `omnigent host status --sessions --json`.
// It never starts a server. The second return is the host id of the daemon
// that served the sessions ("" for the HTTP door).
func readSessions(ctx context.Context) ([]omnigentSession, string, error) {
	if base := serverURL(); base != "" {
		var all []omnigentSession
		after := ""
		for {
			u := base + "/v1/sessions?limit=1000&visibility=all&include_archived=false&kind=default"
			if after != "" {
				u += "&after=" + url.QueryEscape(after)
			}
			var page omnigentSessionList
			if err := httpGet(ctx, u, &page); err != nil {
				return nil, "", err
			}
			all = append(all, page.Data...)
			if !page.HasMore || page.LastID == "" {
				break
			}
			after = page.LastID
		}
		return all, "", nil
	}
	out, _, err := omnigentRun(ctx, "host", "status", "--sessions", "--json")
	if err != nil {
		return nil, "", err
	}
	var doc omnigentHostStatus
	if json.Unmarshal(out, &doc) != nil {
		return nil, "", fmt.Errorf("unreadable host status output")
	}
	var all []omnigentSession
	host := ""
	for _, d := range doc.Daemons {
		if len(d.Sessions) > 0 && host == "" {
			host = d.HostID
		}
		all = append(all, d.Sessions...)
	}
	return all, host, nil
}

func runRuns(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter omnigent runs --json")
		return 2
	}
	sessions, _, err := readSessions(context.Background())
	if err != nil {
		emit(map[string]any{"schema_version": 1, "runs": []runDoc{}})
		return 0
	}
	runs := []runDoc{}
	for _, s := range sessions {
		runs = append(runs, runFromSession(s))
	}
	emit(map[string]any{"schema_version": 1, "runs": runs})
	return 0
}

type runDoc struct {
	ID             string `json:"id"`
	State          string `json:"state"`
	Phase          string `json:"phase,omitempty"`
	Workflow       string `json:"workflow,omitempty"`
	Machine        string `json:"machine,omitempty"`
	LastActivityAt string `json:"last_activity_at,omitempty"`
	LastEventAt    string `json:"last_event_at,omitempty"`
}

func runFromSession(s omnigentSession) runDoc {
	r := runDoc{ID: s.ID, State: sessionState(s.Status)}
	if s.Harness != "" {
		r.Workflow = s.Harness
	} else if s.AgentName != "" {
		r.Workflow = s.AgentName
	}
	if s.HostID != "" {
		r.Machine = s.HostID
	}
	if s.UpdatedAt > 0 {
		ts := time.Unix(s.UpdatedAt, 0).UTC().Format(time.RFC3339)
		r.LastActivityAt, r.LastEventAt = ts, ts
	}
	return r
}

func sessionState(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "idle", "running", "waiting", "failed":
		return strings.ToLower(strings.TrimSpace(s))
	}
	return "unknown"
}

func toneOf(state string) string {
	switch sessionState(state) {
	case "running":
		return "ok"
	case "waiting":
		return "warn"
	case "failed":
		return "fail"
	}
	return "muted"
}

type laneItem struct {
	Key      string `json:"key"`
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Host     string `json:"host"`
	State    string `json:"state"`
	Workflow string `json:"workflow,omitempty"`
	Tone     string `json:"tone"`
}

type lane struct {
	Host         string     `json:"host"`
	ActiveCount  int        `json:"active_count"`
	BlockedCount int        `json:"blocked_count"`
	StalledCount int        `json:"stalled_count"`
	Items        []laneItem `json:"items"`
	Offline      bool       `json:"offline,omitempty"`
}

func buildLanes(sessions []omnigentSession, offlineHosts map[string]bool) []lane {
	byHost := map[string]*lane{}
	var order []string
	for _, s := range sessions {
		host := s.HostID
		if host == "" {
			host = "local"
		}
		l, ok := byHost[host]
		if !ok {
			l = &lane{Host: host, Items: []laneItem{}}
			byHost[host] = l
			order = append(order, host)
		}
		state := sessionState(s.Status)
		workflow := s.Harness
		if workflow == "" {
			workflow = s.AgentName
		}
		l.Items = append(l.Items, laneItem{
			Key: "session:" + host + ":" + s.ID, Kind: "session", ID: s.ID,
			Host: host, State: state, Workflow: workflow, Tone: toneOf(state),
		})
		switch state {
		case "running":
			l.ActiveCount++
		case "waiting", "failed":
			l.BlockedCount++
		}
	}
	lanes := []lane{}
	for _, host := range order {
		l := byHost[host]
		if offlineHosts[host] {
			l.Offline = true
		}
		lanes = append(lanes, *l)
	}
	sort.Slice(lanes, func(i, j int) bool {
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
		fmt.Fprintln(os.Stderr, "usage: abacus adapter omnigent lanes --json")
		return 2
	}
	sessions, _, err := readSessions(context.Background())
	if err != nil {
		emit(map[string]any{"schema_version": 1, "lanes": []lane{}})
		return 0
	}
	emit(map[string]any{"schema_version": 1, "lanes": buildLanes(sessions, nil)})
	return 0
}

type attentionItem struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Host   string `json:"host,omitempty"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
	Tone   string `json:"tone"`
}

func attentionPriority(kind string) int {
	switch kind {
	case "needs-input":
		return 0
	case "failed":
		return 1
	case "blocked":
		return 2
	}
	return 5
}

func runAttention(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter omnigent attention --json")
		return 2
	}
	sessions, _, err := readSessions(context.Background())
	if err != nil {
		emit(map[string]any{"schema_version": 1, "attention": []attentionItem{}})
		return 0
	}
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
	for _, s := range sessions {
		host := s.HostID
		switch sessionState(s.Status) {
		case "failed":
			add(attentionItem{Kind: "failed", ID: s.ID, Host: host, Reason: "session failed", Detail: s.Title, Tone: "fail"})
		case "waiting":
			if s.BlockedOn != "" {
				add(attentionItem{Kind: "blocked", ID: s.ID, Host: host, Reason: "waiting on " + s.BlockedOn, Detail: s.Title, Tone: "warn"})
			}
		}
		if s.PendingElicitationsCount > 0 {
			add(attentionItem{Kind: "needs-input", ID: s.ID, Host: host, Reason: fmt.Sprintf("%d approval prompt(s) waiting", s.PendingElicitationsCount), Detail: s.Title, Tone: "warn"})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if attentionPriority(out[i].Kind) != attentionPriority(out[j].Kind) {
			return attentionPriority(out[i].Kind) < attentionPriority(out[j].Kind)
		}
		return out[i].ID < out[j].ID
	})
	emit(map[string]any{"schema_version": 1, "attention": out})
	return 0
}
