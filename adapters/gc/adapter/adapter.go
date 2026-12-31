// Package gc is the factory.v1 adapter for Gas City (gastownhall/gascity):
// one out-of-process program, `abacus adapter gc`, that reads gc's CLI and
// supervisor HTTP API and answers the public contract verbs. Read-only:
// gc has no idempotent, previewable act verb, so capabilities claim
// lanes/attention/runs only and actions stays false.
//
// It imports only the standard library: the contract types are re-declared
// here in wire form, so nothing in internal/ can import this package and
// this package never reaches back into internal/.
package gc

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
// Leading flags name the gc abacus resolved: --gc-bin, --api-url and --city,
// in either "--flag value" or "--flag=value" form. They beat GC_BIN,
// GC_API_URL and GC_CITY, so the subprocess runs the same gc abacus found,
// not whatever PATH happens to give it.
func Run(args []string) int {
	flagGCBin, flagAPIURL, flagCity = "", "", ""
	for len(args) > 0 && strings.HasPrefix(args[0], "--gc-") {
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
		case "--gc-bin":
			flagGCBin = value
		case "--api-url":
			flagAPIURL = value
		case "--city":
			flagCity = value
		default:
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", name)
			return 2
		}
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter gc [--gc-bin BIN] [--api-url URL] [--city NAME] <version|doctor|lanes|attention|runs> ...")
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
		fmt.Fprintln(os.Stderr, "gc adapter is read-only: actions is not claimed (gc has no idempotent, previewable act verb)")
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

// --- gc access ---------------------------------------------------------------

var flagGCBin, flagAPIURL, flagCity string

func gcBin() string {
	if flagGCBin != "" {
		return flagGCBin
	}
	if v := os.Getenv("GC_BIN"); v != "" {
		return v
	}
	return "gc"
}

func apiURL() string {
	if flagAPIURL != "" {
		return strings.TrimRight(flagAPIURL, "/")
	}
	if v := os.Getenv("GC_API_URL"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return ""
}

func cityName() string {
	if flagCity != "" {
		return flagCity
	}
	return os.Getenv("GC_CITY")
}

// gcRun runs the gc CLI and returns stdout. A non-zero exit with stdout
// still counts as an answer (doctor reports failures that way).
func gcExec(ctx context.Context, args ...string) ([]byte, int, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, gcBin(), args...)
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

// gcVersion is `gc version --json` (cmd/gc/cmd_version.go): schema_version
// is a string "1", not the contract's integer.
type gcVersion struct {
	SchemaVersion string `json:"schema_version"`
	Version       string `json:"version"`
	Commit        string `json:"commit"`
	Date          string `json:"date"`
}

// gcDoctorResult is one entry of `gc doctor --json`'s results array
// (cmd/gc/cmd_doctor.go doctorJSONResult): status is ok/warning/error,
// detail lives in message, fix in fix_hint.
type gcDoctorResult struct {
	Name    string   `json:"name"`
	Status  string   `json:"status"`
	Message string   `json:"message"`
	FixHint string   `json:"fix_hint,omitempty"`
	Details []string `json:"details,omitempty"`
}

// gcDoctorReport is the `gc doctor --json` object (doctorJSONReport). A
// blocking failure wraps it in an envelope with the same fields plus
// schema_version/ok/error, so decoding the object either way works.
type gcDoctorReport struct {
	Results []gcDoctorResult `json:"results"`
}

// gcCity is one item of GET /v0/cities (internal/api/supervisor.go CityInfo).
type gcCity struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Running bool   `json:"running"`
	Status  string `json:"status,omitempty"`
	Error   string `json:"error,omitempty"`
}

type gcCities struct {
	Items []gcCity `json:"items"`
	Total int      `json:"total"`
}

// gcRun is one row of GET /v0/city/{city}/runs (internal/api/huma_types_runs.go Run).
type gcRunRow struct {
	RunID     string `json:"run_id"`
	Formula   string `json:"formula,omitempty"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Target    string `json:"target,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	LastError *struct {
		Code    string `json:"code"`
		Message string `json:"message,omitempty"`
	} `json:"last_error,omitempty"`
}

type gcRunsList struct {
	Runs []gcRunRow `json:"runs"`
}

// gcAgent is one row of `gc agent list --json` (cmd/gc/cmd_agent.go AgentListItem).
type gcAgent struct {
	Name      string `json:"name"`
	Qualified string `json:"qualified_name"`
	Dir       string `json:"dir,omitempty"`
	Scope     string `json:"scope,omitempty"`
	Suspended bool   `json:"suspended"`
}

type gcAgentList struct {
	SchemaVersion string    `json:"schema_version"`
	CityName      string    `json:"city_name"`
	Agents        []gcAgent `json:"agents"`
}

// gcReadyBead is one row of `gc ready --json` (internal/readywork/row.go ReadyBead):
// a bare JSON array in bd's row shape.
type gcReadyBead struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Status    string   `json:"status"`
	IsBlocked *bool    `json:"is_blocked,omitempty"`
	Needs     []string `json:"needs,omitempty"`
}

// --- verbs ------------------------------------------------------------------

func runVersion(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter gc version --json")
		return 2
	}
	version := "unknown"
	if out, _, err := gcExec(context.Background(), "version", "--json"); err == nil {
		var v gcVersion
		if json.Unmarshal(out, &v) == nil && v.Version != "" {
			version = v.Version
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
		fmt.Fprintln(os.Stderr, "usage: abacus adapter gc doctor -json")
		return 2
	}
	out, _, err := gcExec(context.Background(), "doctor", "--json")
	if err != nil {
		emit([]map[string]any{{"name": "gc", "status": "fail", "detail": err.Error()}})
		return 1
	}
	checks := mapDoctor(out)
	emit(checks)
	for _, c := range checks {
		if c["status"] == "fail" {
			return 1
		}
	}
	return 0
}

// mapDoctor translates gc's doctor object into the contract's bare array:
// ok->ok, warning->warn, error->fail; message (+details) becomes detail,
// fix_hint becomes fix. A bare array answer is passed through with the same
// status mapping.
func mapDoctor(out []byte) []map[string]any {
	var report gcDoctorReport
	var results []gcDoctorResult
	if json.Unmarshal(out, &report) == nil && report.Results != nil {
		results = report.Results
	} else if json.Unmarshal(out, &results) == nil {
		// bare array form
	} else {
		return []map[string]any{{"name": "gc", "status": "fail", "detail": "unreadable doctor output"}}
	}
	checks := make([]map[string]any, 0, len(results))
	for _, r := range results {
		status := "warn"
		switch r.Status {
		case "ok":
			status = "ok"
		case "error":
			status = "fail"
		}
		detail := strings.TrimSpace(r.Message)
		if len(r.Details) > 0 {
			if detail != "" {
				detail += "; "
			}
			detail += strings.Join(r.Details, "; ")
		}
		c := map[string]any{"name": r.Name, "status": status, "detail": detail}
		if r.FixHint != "" {
			c["fix"] = r.FixHint
		}
		checks = append(checks, c)
	}
	return checks
}

// readCities lists cities from the supervisor API. With --city set, it
// returns just that city (running unknown) without needing the list.
func readCities(ctx context.Context) ([]gcCity, error) {
	base := apiURL()
	if base == "" {
		return nil, fmt.Errorf("no GC_API_URL: gc runs live on the supervisor HTTP API")
	}
	if name := cityName(); name != "" {
		return []gcCity{{Name: name}}, nil
	}
	var doc gcCities
	if err := httpGet(ctx, base+"/v0/cities", &doc); err != nil {
		return nil, err
	}
	return doc.Items, nil
}

// readCityRuns fetches one city's runs from the HTTP API.
func readCityRuns(ctx context.Context, city string) ([]gcRunRow, error) {
	base := apiURL()
	if base == "" {
		return nil, fmt.Errorf("no GC_API_URL")
	}
	var doc gcRunsList
	if err := httpGet(ctx, base+"/v0/city/"+url.PathEscape(city)+"/runs", &doc); err != nil {
		return nil, err
	}
	return doc.Runs, nil
}

func runRuns(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter gc runs --json")
		return 2
	}
	ctx := context.Background()
	cities, err := readCities(ctx)
	if err != nil {
		emit(map[string]any{"schema_version": 1, "runs": []runDoc{}})
		return 0
	}
	runs := []runDoc{}
	for _, c := range cities {
		cityRuns, err := readCityRuns(ctx, c.Name)
		if err != nil {
			continue
		}
		for _, r := range cityRuns {
			runs = append(runs, runFromGC(r, c.Name))
		}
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

func runFromGC(r gcRunRow, city string) runDoc {
	return runDoc{
		ID: r.RunID, State: r.Status, Workflow: r.Formula,
		Machine: city, LastActivityAt: r.UpdatedAt, LastEventAt: r.UpdatedAt,
	}
}

func runState(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func toneOf(state string) string {
	switch runState(state) {
	case "active", "pending":
		return "ok"
	case "waiting", "canceling":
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

func buildLanes(cities []gcCity, runsByCity map[string][]gcRunRow) []lane {
	lanes := []lane{}
	for _, c := range cities {
		l := lane{Host: c.Name, Items: []laneItem{}}
		if !c.Running {
			l.Offline = true
		}
		for _, r := range runsByCity[c.Name] {
			state := runState(r.Status)
			if state == "" {
				state = "unknown"
			}
			l.Items = append(l.Items, laneItem{
				Key: "run:" + c.Name + ":" + r.RunID, Kind: "run", ID: r.RunID,
				Host: c.Name, State: state, Workflow: r.Formula, Tone: toneOf(state),
			})
			switch state {
			case "active", "pending":
				l.ActiveCount++
			case "waiting", "canceling":
				l.BlockedCount++
			case "failed":
				l.BlockedCount++
			}
		}
		lanes = append(lanes, l)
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
		fmt.Fprintln(os.Stderr, "usage: abacus adapter gc lanes --json")
		return 2
	}
	ctx := context.Background()
	if apiURL() != "" {
		cities, err := readCities(ctx)
		if err == nil {
			runsByCity := map[string][]gcRunRow{}
			for _, c := range cities {
				if runs, err := readCityRuns(ctx, c.Name); err == nil {
					runsByCity[c.Name] = runs
				}
			}
			emit(map[string]any{"schema_version": 1, "lanes": buildLanes(cities, runsByCity)})
			return 0
		}
	}
	// No supervisor API: fall back to the CLI agent list, one lane per city.
	out, _, err := gcExec(ctx, "agent", "list", "--json")
	if err != nil {
		emit(map[string]any{"schema_version": 1, "lanes": []lane{}})
		return 0
	}
	var doc gcAgentList
	if json.Unmarshal(out, &doc) != nil {
		emit(map[string]any{"schema_version": 1, "lanes": []lane{}})
		return 0
	}
	host := doc.CityName
	if host == "" {
		host = "local"
	}
	l := lane{Host: host, Items: []laneItem{}}
	for _, a := range doc.Agents {
		state := "running"
		if a.Suspended {
			state = "suspended"
		}
		l.Items = append(l.Items, laneItem{
			Key: "agent:" + host + ":" + a.Name, Kind: "agent", ID: a.Name,
			Host: host, State: state, Tone: toneOf(state),
		})
		if state == "running" {
			l.ActiveCount++
		} else {
			l.BlockedCount++
		}
	}
	emit(map[string]any{"schema_version": 1, "lanes": []lane{l}})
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

func runAttention(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter gc attention --json")
		return 2
	}
	ctx := context.Background()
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
	// gc has no needs-attention concept: derive from run states.
	if apiURL() != "" {
		if cities, err := readCities(ctx); err == nil {
			for _, c := range cities {
				runs, err := readCityRuns(ctx, c.Name)
				if err != nil {
					continue
				}
				for _, r := range runs {
					switch runState(r.Status) {
					case "failed":
						add(attentionItem{Kind: "failed", ID: r.RunID, Host: c.Name, Reason: "run failed", Detail: r.Title, Tone: "fail"})
					case "waiting":
						add(attentionItem{Kind: "blocked", ID: r.RunID, Host: c.Name, Reason: "waiting on a dependency", Detail: r.Title, Tone: "warn"})
					}
				}
			}
		}
	}
	// Blocked ready work, from the CLI (works with or without the API).
	if out2, _, err := gcExec(ctx, "ready", "--json"); err == nil {
		var beads []gcReadyBead
		if json.Unmarshal(out2, &beads) == nil {
			for _, b := range beads {
				if b.IsBlocked != nil && *b.IsBlocked {
					add(attentionItem{Kind: "blocked", ID: b.ID, Reason: "blocked", Detail: b.Title, Tone: "warn"})
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind == "failed"
		}
		return out[i].ID < out[j].ID
	})
	emit(map[string]any{"schema_version": 1, "attention": out})
	return 0
}
