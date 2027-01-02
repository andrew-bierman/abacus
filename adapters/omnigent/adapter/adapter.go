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
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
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
	for len(args) > 0 && strings.HasPrefix(args[0], "--") {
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

// ServerURL is the Omnigent server to read, or "" when this machine has none:
// --server-url, then OMNIGENT_SERVER_URL, then the `server:` the person set in
// Omnigent's config, then the one the newest host daemon here is registered with.
// It reads small local files only, so abacus can ask it on every refresh.
func ServerURL() string {
	for _, v := range []string{flagServerURL, os.Getenv("OMNIGENT_SERVER_URL"), configServer(), daemonServer()} {
		if v = strings.TrimRight(strings.TrimSpace(v), "/"); v != "" {
			return v
		}
	}
	return ""
}

// stateDir is Omnigent's per-user directory, as its own CLI resolves it.
func stateDir(env string) string {
	if d := os.Getenv(env); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".omnigent")
}

// daemon is one of Omnigent's host daemon records (~/.omnigent/daemons/*.json).
type daemon struct {
	Mode      string `json:"mode"`
	ServerURL string `json:"server_url"`
	Resolved  string `json:"resolved_server_url"`
	HostID    string `json:"host_id"`
	PID       int    `json:"pid"`
	StartedAt int64  `json:"started_at"`
}

func daemons() []daemon {
	files, _ := filepath.Glob(filepath.Join(stateDir("OMNIGENT_DATA_DIR"), "daemons", "*.json"))
	var all []daemon
	for _, f := range files {
		b, err := os.ReadFile(f)
		var d daemon
		if err == nil && json.Unmarshal(b, &d) == nil {
			all = append(all, d)
		}
	}
	return all
}

// thisMachine is the lane of the machine abacus runs on, as it names it for everything else there.
const thisMachine = "local"

// localHosts names this machine's own host ids. A host's name says nothing: it is a setting, and two
// daemons of one machine can have two.
func localHosts() map[string]string {
	ids := map[string]string{}
	for _, d := range daemons() {
		if d.HostID != "" {
			ids[d.HostID] = thisMachine
		}
	}
	return ids
}

// daemonServer is the server of the newest host daemon record
// (~/.omnigent/daemons/*.json). A local-mode record outlives its server, so it
// counts only while its process is there.
func daemonServer() string {
	server, newest := "", int64(-1)
	for _, d := range daemons() {
		u := d.ServerURL
		if u == "" {
			u = d.Resolved
		}
		if !isHTTP(u) || d.Mode == "local" && !alive(d.PID) || d.StartedAt <= newest {
			continue
		}
		server, newest = u, d.StartedAt
	}
	return server
}

func alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	return err == nil && p.Signal(syscall.Signal(0)) == nil
}

// configServer is the top-level `server:` line of Omnigent's config.yaml.
func configServer() string {
	b, err := os.ReadFile(filepath.Join(stateDir("OMNIGENT_CONFIG_HOME"), "config.yaml"))
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(line, "server:"); ok {
			v, _, _ = strings.Cut(v, " #")
			if v = strings.Trim(strings.TrimSpace(v), `"'`); isHTTP(v) {
				return v
			}
		}
	}
	return ""
}

func isHTTP(u string) bool {
	return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")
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
			if len(bytes.TrimSpace(stdout.Bytes())) == 0 {
				return nil, ee.ExitCode(), fmt.Errorf("omnigent %s: exit %d: %s", strings.Join(args, " "), ee.ExitCode(), firstLine(stderr.String()))
			}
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
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return &statusError{base: req.URL.Scheme + "://" + req.URL.Host, path: req.URL.Path, code: resp.StatusCode, why: errorText(body)}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%s://%s%s did not answer JSON: %w", req.URL.Scheme, req.URL.Host, req.URL.Path, err)
	}
	return nil
}

// statusError is a request the server answered with something other than 200.
type statusError struct {
	base, path, why string
	code            int
}

func (e *statusError) refused() bool {
	return e.code == http.StatusUnauthorized || e.code == http.StatusForbidden
}

func (e *statusError) Error() string {
	msg := fmt.Sprintf("Omnigent at %s answered %d to %s", e.base, e.code, e.path)
	if e.why != "" {
		msg += ": " + e.why
	}
	if e.refused() {
		msg += " (use the address `omnigent host status` shows)"
	}
	return msg
}

// errorText is the server's own reason, from its {detail} or {error:{message}} body.
func errorText(body []byte) string {
	var d struct {
		Detail any `json:"detail"`
		Error  any `json:"error"`
	}
	if json.Unmarshal(body, &d) != nil {
		return ""
	}
	if s, ok := d.Detail.(string); ok {
		return firstLine(s)
	}
	if m, ok := d.Error.(map[string]any); ok {
		s, _ := m["message"].(string)
		return firstLine(s)
	}
	return ""
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	return s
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
	Workspace                string `json:"workspace,omitempty"`
	ViewerUnread             bool   `json:"viewer_unread,omitempty"`
	BackgroundWorkRunning    bool   `json:"background_work_running,omitempty"`

	machine string // the host's name
	url     string // the session's page in the web app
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
	// /v1/info answers without sign-in, so it says the server is up and
	// nothing about whether its sessions can be read.
	if base := ServerURL(); base != "" {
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
	// The read the lanes depend on, done for real.
	if sessions, err := readSessions(context.Background()); err != nil {
		checks = append(checks, map[string]any{"name": "sessions", "status": "fail", "detail": err.Error(),
			"fix": "check the address and sign-in with `omnigent host status`; unset OMNIGENT_SERVER_URL to use this machine's own server"})
	} else {
		checks = append(checks, map[string]any{"name": "sessions", "status": "ok", "detail": countStates(sessions)})
	}
	emit(checks)
	for _, c := range checks {
		if c["status"] == "fail" {
			return 1
		}
	}
	return 0
}

// countStates is "13 sessions (10 idle, 3 failed)".
func countStates(sessions []omnigentSession) string {
	n := map[string]int{}
	for _, s := range sessions {
		n[sessionState(s.Status)]++
	}
	var parts []string
	for _, st := range []string{"running", "waiting", "idle", "failed", "unknown"} {
		if n[st] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n[st], st))
		}
	}
	if len(parts) == 0 {
		return "0 sessions"
	}
	return fmt.Sprintf("%d sessions (%s)", len(sessions), strings.Join(parts, ", "))
}

// readSessions returns every session of the user's, on every machine, archived
// ones included, or why they could not be read. It never starts a server.
//
// The server's HTTP API answers for all machines. A server that wants a sign-in
// only Omnigent's CLI holds refuses that, so a refusal is asked again through
// `omnigent host status`, for that same server and never another one.
func readSessions(ctx context.Context) ([]omnigentSession, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	base := ServerURL()
	if base == "" {
		return readHostStatus(ctx, "")
	}
	sessions, err := readServer(ctx, base)
	var se *statusError
	if errors.As(err, &se) && se.refused() {
		if viaCLI, cliErr := readHostStatus(ctx, base); cliErr == nil {
			return viaCLI, nil
		}
	}
	return sessions, err
}

// readTimeout stays under the 10 s abacus gives one verb, so a slow server is
// reported with its address instead of as a killed adapter.
const readTimeout = 9 * time.Second

func readServer(ctx context.Context, base string) ([]omnigentSession, error) {
	// As `omnigent host status` does: an admin lists everything, anyone else their own.
	visibility := "all"
	var me struct {
		IsAdmin *bool `json:"is_admin"`
	}
	if httpGet(ctx, base+"/v1/me", &me) == nil && me.IsAdmin != nil && !*me.IsAdmin {
		visibility = "mine"
	}
	var all []omnigentSession
	after := ""
	for {
		u := base + "/v1/sessions?limit=1000&include_archived=true&visibility=" + visibility
		if after != "" {
			u += "&after=" + url.QueryEscape(after)
		}
		var page omnigentSessionList
		if err := httpGet(ctx, u, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Data...)
		if !page.HasMore || page.LastID == "" || page.LastID == after {
			break
		}
		after = page.LastID
	}
	var hosts struct {
		Hosts []struct {
			ID   string `json:"host_id"`
			Name string `json:"name"`
		} `json:"hosts"`
	}
	names := map[string]string{}
	if httpGet(ctx, base+"/v1/hosts", &hosts) == nil { // names only: without them a short id is shown
		for _, h := range hosts.Hosts {
			names[h.ID] = h.Name
		}
	}
	maps.Copy(names, localHosts())
	label(all, base, names)
	return all, nil
}

// readHostStatus reads `omnigent host status --sessions --json`: this machine's
// sessions only. base limits it to that server's daemon.
func readHostStatus(ctx context.Context, base string) ([]omnigentSession, error) {
	out, _, err := omnigentRun(ctx, "host", "status", "--sessions", "--json")
	if err != nil {
		return nil, err
	}
	var doc omnigentHostStatus
	if json.Unmarshal(out, &doc) != nil {
		return nil, errors.New("unreadable `omnigent host status` output")
	}
	var all []omnigentSession
	found := base == ""
	for _, d := range doc.Daemons {
		server := strings.TrimRight(d.ServerURL, "/")
		if base != "" && server != base {
			continue
		}
		found = true
		if d.Error != "" {
			return nil, errors.New("omnigent host status: " + firstLine(d.Error))
		}
		label(d.Sessions, server, map[string]string{d.HostID: thisMachine})
		all = append(all, d.Sessions...)
	}
	if !found {
		return nil, errors.New("this machine is not a host of " + base)
	}
	return all, nil
}

// label gives each session its machine's name and its page in the web app.
func label(sessions []omnigentSession, base string, names map[string]string) {
	for i := range sessions {
		s := &sessions[i]
		s.machine = strings.TrimSuffix(strings.TrimSpace(names[s.HostID]), ".local")
		switch {
		case s.machine != "":
		case s.HostID == "":
			s.machine = "omnigent"
		default:
			s.machine = "host " + s.HostID[:min(len(s.HostID), 8)]
		}
		if isHTTP(base) {
			s.url = base + "/c/" + url.PathEscape(s.ID)
		}
	}
}

// --- what a session is called, and when it needs someone ---------------------

func (s omnigentSession) title() string {
	if t := strings.TrimSpace(s.Title); t != "" {
		return t
	}
	if s.Workspace != "" {
		return "Untitled in " + filepath.Base(s.Workspace)
	}
	return "Untitled session"
}

// agent is the agent's name without Omnigent's wrapper suffix ("codex-native-ui" is codex).
func (s omnigentSession) agent() string {
	name := s.AgentName
	if name == "" {
		name = s.Harness
	}
	return strings.TrimSuffix(strings.TrimSuffix(name, "-ui"), "-native")
}

func (s omnigentSession) age() string {
	if s.UpdatedAt <= 0 {
		return ""
	}
	d := max(now().Sub(time.Unix(s.UpdatedAt, 0)), 0)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

var now = time.Now

// failedFor is how long a failed session asks for attention. An older one stays
// in its lane, marked failed, and stops asking.
const failedFor = 24 * time.Hour

// needs says whether a session asks for a person, and why. A prompt asks until
// it is answered. A failure asks for failedFor. An idle session has finished
// its turn and asks nothing, unless the user marked it unread. An archived
// session never asks: archiving is how the user says it is dealt with.
func (s omnigentSession) needs() (kind, reason string) {
	state := sessionState(s.Status)
	switch {
	case s.Archived:
		return "", ""
	case s.PendingElicitationsCount == 1:
		return "needs-input", "1 prompt waiting"
	case s.PendingElicitationsCount > 1:
		return "needs-input", fmt.Sprintf("%d prompts waiting", s.PendingElicitationsCount)
	case s.BlockedOn != "":
		return "needs-input", "waiting on " + s.BlockedOn
	case state == "failed" && now().Sub(time.Unix(s.UpdatedAt, 0)) < failedFor:
		return "failed", "failed " + s.age() + " ago"
	case state != "failed" && s.ViewerUnread:
		return "needs-input", "marked unread"
	}
	return "", ""
}

func (s omnigentSession) tone() string {
	switch kind, _ := s.needs(); {
	case kind == "failed":
		return "fail"
	case kind != "":
		return "warn"
	case s.working():
		return "ok"
	}
	return "muted"
}

// working: a turn is running, or work it started outlives it.
func (s omnigentSession) working() bool {
	st := sessionState(s.Status)
	return !s.Archived && (st == "running" || st == "waiting" || s.BackgroundWorkRunning)
}

func sessionState(s string) string {
	switch s = strings.ToLower(strings.TrimSpace(s)); s {
	case "idle", "running", "waiting", "failed":
		return s
	}
	return "unknown"
}

// rank puts what needs someone first, then live work, then the rest, archived last.
func (s omnigentSession) rank() int {
	kind, _ := s.needs()
	switch {
	case kind == "needs-input":
		return 0
	case kind != "":
		return 1
	case s.working():
		return 2
	case !s.Archived:
		return 3
	}
	return 4
}

func bySessionOrder(a, b omnigentSession) int {
	return cmp.Or(cmp.Compare(a.rank(), b.rank()), cmp.Compare(b.UpdatedAt, a.UpdatedAt), strings.Compare(a.ID, b.ID))
}

// --- verbs that list sessions ------------------------------------------------

// listSessions is the shared body of lanes, attention and runs. A failed read
// is an error document and exit 1, never an empty list: "could not look" and
// "nothing running" must not look the same.
func listSessions(verb string, args []string, build func([]omnigentSession) any) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter omnigent "+verb+" --json")
		return 2
	}
	sessions, err := readSessions(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		emit(map[string]any{"schema_version": 1, "error": map[string]any{"code": "failed", "message": err.Error()}})
		return 1
	}
	slices.SortStableFunc(sessions, bySessionOrder)
	emit(map[string]any{"schema_version": 1, verb: build(sessions)})
	return 0
}

type runDoc struct {
	ID             string `json:"id"`
	Title          string `json:"title,omitempty"`
	State          string `json:"state"`
	Workflow       string `json:"workflow,omitempty"`
	Machine        string `json:"machine,omitempty"`
	Actor          string `json:"actor,omitempty"`
	LastEventAge   string `json:"last_event_age,omitempty"`
	LastEventAt    string `json:"last_event_at,omitempty"`
	LastActivityAt string `json:"last_activity_at,omitempty"`
	URL            string `json:"url,omitempty"`
}

func (s omnigentSession) updated() string {
	if s.UpdatedAt <= 0 {
		return ""
	}
	return time.Unix(s.UpdatedAt, 0).UTC().Format(time.RFC3339)
}

func runRuns(args []string) int {
	return listSessions("runs", args, func(sessions []omnigentSession) any {
		runs := []runDoc{}
		for _, s := range sessions {
			runs = append(runs, runDoc{ID: s.ID, Title: s.title(), State: sessionState(s.Status), Workflow: "omnigent",
				Machine: s.machine, Actor: s.agent(), LastEventAge: s.age(), LastEventAt: s.updated(), LastActivityAt: s.updated(), URL: s.url})
		}
		return runs
	})
}

type laneItem struct {
	Key      string `json:"key"`
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Host     string `json:"host"`
	Step     string `json:"step,omitempty"`
	State    string `json:"state"`
	Workflow string `json:"workflow,omitempty"`
	Actor    string `json:"actor,omitempty"`
	Duration string `json:"duration,omitempty"`
	Tone     string `json:"tone"`
	Detail   string `json:"detail,omitempty"`
	URL      string `json:"url,omitempty"`
}

type lane struct {
	Host         string     `json:"host"`
	ActiveCount  int        `json:"active_count"`
	BlockedCount int        `json:"blocked_count"`
	StalledCount int        `json:"stalled_count"`
	Items        []laneItem `json:"items"`
}

func buildLanes(sessions []omnigentSession) []lane {
	lanes := []lane{}
	at := map[string]int{}
	for _, s := range sessions {
		i, ok := at[s.machine]
		if !ok {
			i = len(lanes)
			at[s.machine] = i
			lanes = append(lanes, lane{Host: s.machine, Items: []laneItem{}})
		}
		step := ""
		if s.Archived {
			step = "archived"
		}
		lanes[i].Items = append(lanes[i].Items, laneItem{
			Key: "session:" + s.machine + ":" + s.ID, Kind: "session", ID: s.ID, Title: s.title(), Host: s.machine,
			Step: step, State: sessionState(s.Status), Workflow: "omnigent", Actor: s.agent(), Duration: s.age(),
			Tone: s.tone(), Detail: s.Workspace, URL: s.url,
		})
		if kind, _ := s.needs(); kind != "" {
			lanes[i].BlockedCount++
		} else if s.working() {
			lanes[i].ActiveCount++
		}
	}
	slices.SortFunc(lanes, func(a, b lane) int {
		return cmp.Or(cmp.Compare(b.BlockedCount, a.BlockedCount), cmp.Compare(b.ActiveCount, a.ActiveCount), strings.Compare(a.Host, b.Host))
	})
	return lanes
}

func runLanes(args []string) int {
	return listSessions("lanes", args, func(s []omnigentSession) any { return buildLanes(s) })
}

type attentionItem struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Title  string `json:"title"`
	Host   string `json:"host,omitempty"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
	Since  string `json:"since,omitempty"`
	Tone   string `json:"tone"`
	URL    string `json:"url,omitempty"`
}

func runAttention(args []string) int {
	return listSessions("attention", args, func(sessions []omnigentSession) any {
		out := []attentionItem{}
		for _, s := range sessions {
			if kind, reason := s.needs(); kind != "" {
				out = append(out, attentionItem{Kind: kind, ID: s.ID, Title: s.title(), Host: s.machine, Reason: reason,
					Detail: s.agent(), Since: s.updated(), Tone: s.tone(), URL: s.url})
			}
		}
		return out
	})
}
