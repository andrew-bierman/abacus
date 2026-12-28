// Package repoaudit implements the offline, read-only repository contract audit used by
// `doctor --repo`. It only reads a bounded set of files inside the repository, never writes,
// never runs repository code, and uses no external program unless explicitly requested.
package repoaudit

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// Status is the outcome of one audit row. Only StatusFail makes the report broken.
type Status string

const (
	StatusOK   Status = "ok"
	StatusWarn Status = "warn"
	StatusFail Status = "fail"
	StatusSkip Status = "skip"
)

// Options configures Audit. Repo is the only required field.
type Options struct {
	// Repo is the folder to audit; relative paths are resolved against the current folder.
	Repo string
	// Now supplies the date used for 180-day answer expiry; zero means time.Now().
	Now time.Time
	// OpenFactory requests the optional `openfactory check --json` delegation. When false
	// (the default), all checks are built-in Go code and no external binary is needed.
	OpenFactory bool
	// OpenFactoryBin overrides the openfactory executable path; setting it also requests delegation.
	OpenFactoryBin string
	// LookPath is replaceable in tests; nil uses exec.LookPath.
	LookPath func(string) (string, error)
}

// Evidence points at a file and line supporting a finding.
type Evidence struct {
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	Note string `json:"note,omitempty"`
}

// Finding is one concrete problem found by a row; secret values are always redacted.
type Finding struct {
	Row     string `json:"row"`
	Level   string `json:"level"`
	ID      string `json:"id"`
	Message string `json:"message"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
}

// Row is one of the fixed nine audit rows.
type Row struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status Status `json:"status"`
	Broken bool   `json:"broken"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
	File   string `json:"file,omitempty"`
	Line   int    `json:"line,omitempty"`
}

// Report is the structured result of one repository audit.
type Report struct {
	Repo     string          `json:"repo"`
	OK       bool            `json:"ok"`
	Broken   bool            `json:"broken"`
	Meets    bool            `json:"meets"`
	Met      int             `json:"met"`
	Total    int             `json:"total"`
	Now      string          `json:"now"`
	Rows     []Row           `json:"rows"`
	Findings []Finding       `json:"findings,omitempty"`
	External *ExternalReport `json:"external,omitempty"`
}

// ExitCode is 0 only when no row failed.
func (r Report) ExitCode() int {
	if r.Broken {
		return 1
	}
	for _, row := range r.Rows {
		if row.Status == StatusFail {
			return 1
		}
	}
	return 0
}

type auditor struct {
	vault *vault
	opts  Options
	now   time.Time
}

func effectiveNow(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now()
	}
	return t
}

type rowSpec struct {
	id, title string
}

var auditRows = []rowSpec{
	{"contract-files", "Required repo contract files are present and readable"},
	{"standard", "Optional STANDARD.md is present and well-formed"},
	{"agents-commands", "Commands and imports in AGENTS.md are not dead or broken"},
	{"review-gate", "Second-agent review gate is required"},
	{"secrets", "No leaked keys or credentials in contract files"},
	{"limits", "limits.json (and optional watch limits) are valid"},
	{"answers", ".openfactory.json answers are valid and not expired"},
	{"expects", ".openfactory.json custom expects are valid"},
	{"openfactory", "Optional external openfactory check"},
}

func initialRows() []Row {
	rows := make([]Row, len(auditRows))
	for i, s := range auditRows {
		rows[i] = Row{ID: s.id, Title: s.title, Status: StatusOK}
	}
	return rows
}

// Audit runs the fixed nine-row contract audit against opts.Repo. It is strictly read-only,
// offline, and bounded on hostile input. Hostile file content is reported as a broken row;
// only an unusable repository root (missing folder, permission error) returns a non-nil error.
func Audit(opts Options) (Report, error) {
	now := effectiveNow(opts.Now)
	r := Report{
		Now:      now.UTC().Format(time.RFC3339),
		Rows:     initialRows(),
		Findings: []Finding{},
		Total:    len(auditRows),
	}
	v, err := newVault(opts.Repo)
	if err != nil {
		msg := "repository cannot be audited: " + cleanText(err.Error())
		r.Repo = cleanText(opts.Repo)
		r.Rows[0].Status = StatusFail
		r.Rows[0].Broken = true
		r.Rows[0].Detail = msg
		r.Rows[0].Fix = "pass an existing readable repository folder"
		for i := 1; i < len(r.Rows); i++ {
			r.Rows[i].Status = StatusSkip
			r.Rows[i].Detail = "not checked: repository root is unavailable"
		}
		r.Findings = append(r.Findings, Finding{Row: "contract-files", Level: "problem", ID: "repo-root", Message: msg})
		finalizeReport(&r)
		return r, fmt.Errorf("repo audit: %s", msg)
	}
	r.Repo = cleanText(v.root)
	a := &auditor{vault: v, opts: opts, now: now}

	// Shared reads: contracts and optional files.
	required := []string{"AGENTS.md", "REVIEW.md", "WORKFLOW.md"}
	contractData := map[string][]byte{}
	contractIssues := map[string]*readIssue{}
	for _, name := range required {
		data, issue := v.read(name)
		if issue != nil {
			contractIssues[name] = issue
		} else {
			contractData[name] = data
		}
	}
	var contractFindings []Finding
	var contractMissing []string
	var contractProblem []string
	for _, name := range required {
		if issue := contractIssues[name]; issue != nil {
			if issue.Code == "missing" {
				contractMissing = append(contractMissing, name)
				contractFindings = append(contractFindings, Finding{
					Row: "contract-files", Level: "missing", ID: "missing-contract",
					Message: name + " is required but not present", File: name,
				})
			} else {
				contractProblem = append(contractProblem, name+": "+issue.Detail)
				contractFindings = append(contractFindings, Finding{
					Row: "contract-files", Level: "problem", ID: "unsafe-contract",
					Message: name + ": " + issue.Detail, File: name,
				})
			}
			continue
		}
		if len(strings.TrimSpace(string(contractData[name]))) == 0 {
			contractProblem = append(contractProblem, name+" is empty")
			contractFindings = append(contractFindings, Finding{
				Row: "contract-files", Level: "problem", ID: "empty-contract",
				Message: name + " is empty", File: name,
			})
		}
	}
	if len(contractFindings) == 0 {
		setRow(&r, "contract-files", StatusOK, "AGENTS.md, REVIEW.md and WORKFLOW.md are present and readable", "")
	} else {
		r.Findings = append(r.Findings, contractFindings...)
		detail := summarizeProblems(len(contractFindings), contractFindings[0].Message)
		fix := "add the required plain-file contracts (AGENTS.md, REVIEW.md, WORKFLOW.md) as regular text files"
		if len(contractMissing) == 0 && len(contractProblem) > 0 {
			fix = "replace unsafe, binary, empty or oversized contracts with plain text files"
		}
		setRow(&r, "contract-files", StatusFail, detail, fix)
		r.Rows[0].File = contractFindings[0].File
	}

	// STANDARD.md is optional.
	standardData, standardIssue := v.read("STANDARD.md")
	switch {
	case standardIssue != nil && standardIssue.Code == "missing":
		setRow(&r, "standard", StatusOK, "optional STANDARD.md not present", "")
	case standardIssue != nil:
		msg := "STANDARD.md: " + standardIssue.Detail
		r.Findings = append(r.Findings, Finding{Row: "standard", Level: "problem", ID: "unsafe-standard", Message: msg, File: "STANDARD.md"})
		setRow(&r, "standard", StatusFail, msg, "keep STANDARD.md a small regular text file inside the repository")
		r.Rows[1].File = "STANDARD.md"
	case len(strings.TrimSpace(string(standardData))) == 0:
		r.Findings = append(r.Findings, Finding{Row: "standard", Level: "problem", ID: "empty-standard", Message: "STANDARD.md is empty", File: "STANDARD.md"})
		setRow(&r, "standard", StatusFail, "STANDARD.md is empty", "write the standard or remove the file")
		r.Rows[1].File = "STANDARD.md"
	default:
		setRow(&r, "standard", StatusOK, "STANDARD.md is present and readable", "")
	}

	// Dead commands and imports in AGENTS.md.
	agents, hasAgents := contractData["AGENTS.md"]
	if !hasAgents {
		msg := "AGENTS.md is not readable, so commands could not be checked"
		r.Findings = append(r.Findings, Finding{Row: "agents-commands", Level: "problem", ID: "no-agents", Message: msg, File: "AGENTS.md"})
		setRow(&r, "agents-commands", StatusFail, msg, "make AGENTS.md a readable plain text file")
		r.Rows[2].File = "AGENTS.md"
	} else {
		cmds := validateCommands(v, agents)
		if len(cmds) == 0 {
			setRow(&r, "agents-commands", StatusOK, "every referenced command, script and import resolves", "")
		} else {
			for _, f := range cmds {
				r.Findings = append(r.Findings, Finding{Row: "agents-commands", Level: "problem", ID: f.Code, Message: f.Detail, File: f.File, Line: f.Line})
			}
			setRow(&r, "agents-commands", StatusFail, summarizeProblems(len(cmds), cmds[0].Detail),
				"fix or remove commands and @imports in AGENTS.md that do not resolve in this repository")
			r.Rows[2].File = cmds[0].File
			r.Rows[2].Line = cmds[0].Line
		}
	}

	// Second-agent review gate.
	gateFile, gateLine, hasGate := findReviewGate(required, contractData, standardData)
	if hasGate {
		setRow(&r, "review-gate", StatusOK, "second-agent review gate found in "+cleanText(gateFile)+":"+fmt.Sprint(gateLine), "")
		r.Rows[3].File = gateFile
		r.Rows[3].Line = gateLine
	} else {
		msg := "no second-agent review gate found in AGENTS.md, REVIEW.md, WORKFLOW.md or STANDARD.md"
		r.Findings = append(r.Findings, Finding{Row: "review-gate", Level: "missing", ID: "missing-review-gate", Message: msg})
		setRow(&r, "review-gate", StatusFail, msg,
			"state that a second agent must review every change before it lands (for example in REVIEW.md)")
	}

	// Leaked keys in contracts and agent/tool config files.
	a.secretsRow(&r)

	// Openfactory configuration and limits share one bounded read.
	cfg := loadOFConfig(v)
	r.Findings = append(r.Findings, a.limitsRow(&r, cfg)...)
	r.Findings = append(r.Findings, a.answersRow(&r, cfg)...)
	r.Findings = append(r.Findings, a.expectsRow(&r, cfg)...)

	// Optional external delegation; built-in checks above never depend on it.
	extRow, ext, extFindings := a.runExternal()
	replaceRow(&r, extRow)
	if ext != nil && ext.Requested {
		r.External = ext
	}
	r.Findings = append(r.Findings, extFindings...)

	finalizeReport(&r)
	return r, nil
}

func replaceRow(r *Report, row Row) {
	for i := range r.Rows {
		if r.Rows[i].ID == row.ID {
			row.Title = r.Rows[i].Title
			r.Rows[i] = row
			return
		}
	}
}

func setRow(r *Report, id string, st Status, detail, fix string) {
	for i := range r.Rows {
		if r.Rows[i].ID == id {
			r.Rows[i].Status = st
			r.Rows[i].Broken = st == StatusFail
			r.Rows[i].Detail = detail
			r.Rows[i].Fix = fix
			return
		}
	}
}

func summarizeProblems(n int, first string) string {
	first = cleanText(first)
	if n <= 1 {
		return first
	}
	return fmt.Sprintf("%d problems: %s", n, truncate(first, 300))
}

func (a *auditor) secretsRow(r *Report) {
	candidates := []string{
		"AGENTS.md", "REVIEW.md", "WORKFLOW.md", "STANDARD.md", "limits.json", ".openfactory.json",
		".mcp.json", "mcp.json", ".claude/settings.json", ".claude/settings.local.json", ".claude.json",
		".cursor/mcp.json", ".codex/config.toml", ".gemini/settings.json", ".vscode/mcp.json",
		".env", ".env.local", "opencode.json", ".aider.conf.yml", "config.json",
	}
	seen := map[string]bool{}
	scanned := 0
	var hits []Finding
	for _, name := range candidates {
		if seen[name] {
			continue
		}
		seen[name] = true
		data, issue := a.vault.read(name)
		if issue != nil {
			if issue.Code == "missing" {
				continue
			}
			hits = append(hits, Finding{
				Row: "secrets", Level: "problem", ID: "unscanned-config",
				Message: name + ": " + issue.Detail, File: name,
			})
			continue
		}
		scanned++
		for _, h := range scanSecretsData(name, data) {
			hits = append(hits, Finding{
				Row: "secrets", Level: "problem", ID: "leaked-" + h.Kind,
				Message: fmt.Sprintf("possible %s detected (value redacted)", h.Kind),
				File:    h.File, Line: h.Line,
			})
		}
	}
	if len(hits) == 0 {
		setRow(r, "secrets", StatusOK, fmt.Sprintf("no leaked key patterns found in %d scanned file(s)", scanned), "")
		return
	}
	r.Findings = append(r.Findings, hits...)
	setRow(r, "secrets", StatusFail, summarizeProblems(len(hits), hits[0].Message),
		"remove the credential, rotate it if it was real, and reference an environment variable or secret store instead")
	r.Rows[4].File = hits[0].File
	r.Rows[4].Line = hits[0].Line
}

func (a *auditor) limitsRow(r *Report, cfg ofConfig) []Finding {
	var problems []string
	data, issue := a.vault.read("limits.json")
	if issue != nil {
		if issue.Code != "missing" {
			problems = append(problems, "limits.json: "+issue.Detail)
		}
	} else {
		problems = append(problems, validateLimitsFile(data)...)
	}
	problems = append(problems, validateOFWatch(cfg)...)
	if len(problems) == 0 {
		detail := "optional limits.json not present"
		if data != nil {
			detail = "limits.json thresholds are valid"
		}
		if cfg.hasWatch && cfg.readIssue == nil && cfg.parseErr == "" {
			detail = "limit thresholds are valid"
		}
		setRow(r, "limits", StatusOK, detail, "")
		return nil
	}
	var findings []Finding
	for _, p := range problems {
		findings = append(findings, Finding{Row: "limits", Level: "problem", ID: "bad-limit", Message: p, File: "limits.json"})
	}
	setRow(r, "limits", StatusFail, summarizeProblems(len(problems), problems[0]),
		"give every threshold a title, why, exactly one non-negative min or max, a positive hours value if present, and a known from source")
	r.Rows[5].File = "limits.json"
	return findings
}

func (a *auditor) answersRow(r *Report, cfg ofConfig) []Finding {
	if !cfg.present {
		setRow(r, "answers", StatusOK, "optional .openfactory.json not present", "")
		return nil
	}
	problems := validateAnswers(cfg, a.now)
	if len(problems) == 0 {
		n := len(cfg.answers)
		detail := "no answers to check in .openfactory.json"
		if n > 0 {
			detail = fmt.Sprintf("%d answer(s) are valid and within 180 days", n)
		}
		setRow(r, "answers", StatusOK, detail, "")
		return nil
	}
	var findings []Finding
	for _, p := range problems {
		findings = append(findings, Finding{Row: "answers", Level: "problem", ID: "bad-answer", Message: p, File: ".openfactory.json"})
	}
	setRow(r, "answers", StatusFail, summarizeProblems(len(problems), problems[0]),
		"fix .openfactory.json: use valid yes/skip answers with an on date no older than 180 days")
	r.Rows[6].File = ".openfactory.json"
	return findings
}

func (a *auditor) expectsRow(r *Report, cfg ofConfig) []Finding {
	if !cfg.present {
		setRow(r, "expects", StatusOK, "no custom expects (optional .openfactory.json not present)", "")
		return nil
	}
	problems := validateExpects(cfg, a.vault)
	if len(problems) == 0 {
		n := len(cfg.expects)
		detail := "no custom expects defined"
		if n > 0 {
			detail = fmt.Sprintf("%d custom expect(s) are valid", n)
		}
		setRow(r, "expects", StatusOK, detail, "")
		return nil
	}
	var findings []Finding
	for _, p := range problems {
		findings = append(findings, Finding{Row: "expects", Level: "problem", ID: "bad-expect", Message: p, File: ".openfactory.json"})
	}
	setRow(r, "expects", StatusFail, summarizeProblems(len(problems), problems[0]),
		"fix custom expects: lowercase slug id, valid station, title/why, a file inside the repository, and matching says text")
	r.Rows[7].File = ".openfactory.json"
	return findings
}

var (
	secondAgentRe = regexp.MustCompile(`(?i)\b(?:second|another|separate|different|fresh|independent)\s+(?:[\w-]+\s+){0,2}(?:agent|model|reviewer|session)\b|\b(?:second[- ]agent|second[- ]reviewer|code[- ]?reviewer|reviewer\s+(?:sub)?agent|peer[- ]review)\b`)
	reviewWordRe  = regexp.MustCompile(`(?i)\breview(?:ed|er|ers|ing)?\b|\bsign[- ]?off\b|\bgate\b|\bapprov(?:e|ed|al)\b`)
)

func negatedReviewLine(lower string) bool {
	if strings.Contains(lower, "not optional") || strings.Contains(lower, "required, not optional") {
		return false
	}
	for _, phrase := range []string{
		"no second", "no separate", "no independent", "no additional review", "no review",
		"not required", "isn't required", "is not required", "aren't required", "not mandatory",
		"review is optional", "review optional", "optional review", "is optional", "are optional",
		"may skip", "can skip", "without a second", "without another",
		"single agent is enough", "one agent is enough", "if possible", "when convenient",
		"nice to have", "recommended", "encouraged",
	} {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}

func findReviewGate(files []string, data map[string][]byte, standard []byte) (string, int, bool) {
	check := func(name string, content []byte) (int, bool) {
		if len(content) == 0 {
			return 0, false
		}
		for i, line := range lineText(content, 8000) {
			lower := strings.ToLower(line)
			if negatedReviewLine(lower) {
				continue
			}
			locations := secondAgentRe.FindAllStringIndex(line, -1)
			if len(locations) == 0 {
				continue
			}
			reviews := reviewWordRe.FindAllStringIndex(line, -1)
			if len(reviews) == 0 {
				continue
			}
			for _, a := range locations {
				phrase := strings.ToLower(line[a[0]:a[1]])
				if strings.Contains(phrase, "reviewer") || strings.Contains(phrase, "review") {
					return i + 1, true
				}
				for _, b := range reviews {
					distance := 0
					if a[1] < b[0] {
						distance = b[0] - a[1]
					} else if b[1] < a[0] {
						distance = a[0] - b[1]
					}
					if distance <= 160 {
						return i + 1, true
					}
				}
			}
		}
		return 0, false
	}
	for _, name := range files {
		if ln, ok := check(name, data[name]); ok {
			return name, ln, true
		}
	}
	if ln, ok := check("STANDARD.md", standard); ok {
		return "STANDARD.md", ln, true
	}
	return "", 0, false
}

func finalizeReport(r *Report) {
	r.Repo = cleanText(r.Repo)
	r.Now = cleanText(r.Now)
	r.Total = len(r.Rows)
	r.Met = 0
	r.Broken = false
	for i := range r.Rows {
		row := &r.Rows[i]
		row.ID = cleanText(row.ID)
		row.Title = cleanText(row.Title)
		row.Detail = truncate(cleanText(row.Detail), 1000)
		row.Fix = truncate(cleanText(row.Fix), 500)
		row.File = truncate(cleanText(row.File), 200)
		row.Broken = row.Status == StatusFail
		if row.Status == StatusFail {
			r.Broken = true
		}
		if row.Status == StatusOK {
			r.Met++
		}
	}
	for i := range r.Findings {
		f := &r.Findings[i]
		f.Row = cleanText(f.Row)
		f.Level = cleanText(f.Level)
		f.ID = cleanText(f.ID)
		f.Message = truncate(cleanText(f.Message), 1000)
		f.File = truncate(cleanText(f.File), 200)
	}
	if len(r.Findings) == 0 {
		r.Findings = nil
	}
	if r.External != nil {
		ext := r.External
		ext.Binary = truncate(cleanText(ext.Binary), 300)
		ext.Error = truncate(cleanText(ext.Error), 500)
		for i := range ext.Findings {
			ef := &ext.Findings[i]
			ef.Row = cleanText(ef.Row)
			ef.Level = cleanText(ef.Level)
			ef.ID = cleanText(ef.ID)
			ef.Message = truncate(cleanText(ef.Message), 500)
			ef.File = truncate(cleanText(ef.File), 200)
		}
	}
	r.OK = !r.Broken
	r.Meets = r.OK
}

// RenderText writes a plain, ANSI-free, TUI-ready text rendering of r. Every string is
// sanitized and secrets are redacted, even if the report was constructed by a caller.
func RenderText(w io.Writer, r Report) {
	_, _ = fmt.Fprintf(w, "repository contract audit: %s\n", cleanText(r.Repo))
	for _, row := range r.Rows {
		st := row.Status
		if st == "" {
			st = StatusWarn
		}
		detail := truncate(cleanText(row.Detail), 1000)
		_, _ = fmt.Fprintf(w, "%-4s %-17s %s\n", st, cleanText(row.ID), detail)
		if row.Fix != "" && row.Status == StatusFail {
			_, _ = fmt.Fprintf(w, "     fix: %s\n", truncate(cleanText(row.Fix), 500))
		}
	}
	if len(r.Findings) > 0 {
		_, _ = fmt.Fprintln(w, "findings:")
		for _, f := range r.Findings {
			loc := ""
			if f.File != "" {
				loc = " " + truncate(cleanText(f.File), 200)
				if f.Line > 0 {
					loc += fmt.Sprintf(":%d", f.Line)
				}
			}
			_, _ = fmt.Fprintf(w, "  %s %s %s: %s%s\n", cleanText(f.Level), cleanText(f.Row), cleanText(f.ID),
				truncate(cleanText(f.Message), 1000), loc)
		}
	}
	broken := 0
	for _, row := range r.Rows {
		if row.Status == StatusFail || row.Broken {
			broken++
		}
	}
	status := "ok"
	if broken > 0 || r.Broken {
		status = "broken"
	}
	_, _ = fmt.Fprintf(w, "summary: %d of %d rows met, %d broken (%s)\n", r.Met, len(r.Rows), broken, status)
}

// Render returns RenderText's output as a string.
func Render(r Report) string {
	var b bytes.Buffer
	RenderText(&b, r)
	return b.String()
}
