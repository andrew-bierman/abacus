package repoaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const maxExternalOutput = 4_000_000

type ExternalFinding struct {
	Row     string `json:"row,omitempty"`
	Level   string `json:"level,omitempty"`
	ID      string `json:"id,omitempty"`
	Message string `json:"message,omitempty"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
}

type ExternalReport struct {
	Requested bool              `json:"requested"`
	Ran       bool              `json:"ran"`
	Binary    string            `json:"binary,omitempty"`
	Meets     *bool             `json:"meets,omitempty"`
	Met       int               `json:"met,omitempty"`
	Total     int               `json:"total,omitempty"`
	Rows      int               `json:"rows,omitempty"`
	Findings  []ExternalFinding `json:"findings,omitempty"`
	Error     string            `json:"error,omitempty"`
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	remain := l.max - l.buf.Len()
	if remain > 0 {
		if len(p) > remain {
			l.buf.Write(p[:remain])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}

// externalRunner is replaceable in tests so the optional delegate can be exercised without
// any external program, while built-in checks never touch it.
var externalRunner = func(ctx context.Context, bin string, args []string, dir string, env []string) ([]byte, int, string, error) {
	out := &limitedBuffer{max: maxExternalOutput + 1}
	errOut := &limitedBuffer{max: 64 * 1024}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = out
	cmd.Stderr = errOut
	err := cmd.Run()
	exit := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exit = ee.ExitCode()
			err = nil
		} else if ctx.Err() != nil {
			err = errors.New("timed out")
		}
	}
	return out.buf.Bytes(), exit, errOut.buf.String(), err
}

func safeEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+4)
	for _, pair := range env {
		name, _, _ := strings.Cut(pair, "=")
		if strings.HasPrefix(name, "GIT_") || strings.HasPrefix(name, "NODE_OPTIONS") {
			continue
		}
		out = append(out, pair)
	}
	out = append(out,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ALLOW_PROTOCOL=none",
		"GIT_ASKPASS=false",
		"GIT_SSH_COMMAND=false",
	)
	return out
}

func (a *auditor) runExternal() (Row, *ExternalReport, []Finding) {
	ext := &ExternalReport{Requested: a.opts.OpenFactory || strings.TrimSpace(a.opts.OpenFactoryBin) != ""}
	row := Row{ID: "openfactory", Title: "Optional external openfactory check", Status: StatusOK}
	if !ext.Requested {
		row.Detail = "built-in Go checks used; external openfactory check not requested"
		return row, ext, nil
	}
	bin := strings.TrimSpace(a.opts.OpenFactoryBin)
	if bin == "" {
		look := a.opts.LookPath
		if look == nil {
			look = exec.LookPath
		}
		found, err := look("openfactory")
		if err != nil || found == "" {
			ext.Error = "openfactory check requested but the openfactory program was not found; built-in checks still ran"
			row.Status = StatusWarn
			row.Detail = ext.Error
			return row, ext, nil
		}
		bin = found
	}
	ext.Binary = cleanText(bin)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, exit, stderr, err := externalRunner(ctx, bin, []string{"check", "--json", a.vault.root}, a.vault.root, safeEnv())
	if err != nil {
		ext.Error = cleanText("openfactory check could not run: " + err.Error())
		row.Status = StatusFail
		row.Detail = ext.Error
		return row, ext, []Finding{{Row: "openfactory", Level: "problem", ID: "external-failed", Message: ext.Error}}
	}
	ext.Ran = true
	if len(out) > maxExternalOutput {
		ext.Error = "openfactory check output was too large to read safely"
		row.Status = StatusFail
		row.Detail = ext.Error
		return row, ext, []Finding{{Row: "openfactory", Level: "problem", ID: "external-output", Message: ext.Error}}
	}
	var doc struct {
		Meets    *bool            `json:"meets"`
		Met      int              `json:"met"`
		Total    int              `json:"total"`
		Rows     []map[string]any `json:"rows"`
		Findings []map[string]any `json:"findings"`
	}
	if len(bytes.TrimSpace(out)) == 0 {
		msg := fmt.Sprintf("openfactory check exited %d without JSON output", exit)
		if s := cleanText(strings.TrimSpace(stderr)); s != "" {
			msg += ": " + truncate(s, 200)
		}
		ext.Error = msg
		row.Status = StatusFail
		row.Detail = msg
		return row, ext, []Finding{{Row: "openfactory", Level: "problem", ID: "external-output", Message: msg}}
	}
	if err := json.Unmarshal(out, &doc); err != nil || doc.Meets == nil {
		ext.Error = "openfactory check did not return the expected JSON report"
		row.Status = StatusFail
		row.Detail = ext.Error
		return row, ext, []Finding{{Row: "openfactory", Level: "problem", ID: "external-output", Message: ext.Error}}
	}
	ext.Meets = doc.Meets
	ext.Met = doc.Met
	ext.Total = doc.Total
	ext.Rows = len(doc.Rows)
	var failedIDs []string
	for _, r := range doc.Rows {
		id := cleanText(stringField(r, "id"))
		state := strings.ToLower(stringField(r, "state"))
		met, hasMet := r["met"].(bool)
		if state == "fail" || (hasMet && !met) {
			if id == "" {
				id = "?"
			}
			failedIDs = append(failedIDs, id)
		}
	}
	var findings []Finding
	for i, f := range doc.Findings {
		if i >= 50 {
			break
		}
		msg := cleanText(stringField(f, "message"))
		if msg == "" {
			msg = cleanText(stringField(f, "why"))
		}
		ef := ExternalFinding{
			Row:     cleanText(stringField(f, "row")),
			Level:   cleanText(stringField(f, "level")),
			ID:      cleanText(stringField(f, "id")),
			Message: msg,
			File:    cleanText(stringField(f, "file")),
			Line:    intField(f, "line"),
		}
		ext.Findings = append(ext.Findings, ef)
		if ef.Message != "" || ef.ID != "" {
			findings = append(findings, Finding{
				Row: "openfactory", Level: ef.Level, ID: ef.ID, Message: ef.Message, File: ef.File, Line: ef.Line,
			})
		}
	}
	cleanStderr := cleanText(strings.TrimSpace(stderr))
	if !*doc.Meets {
		detail := "external openfactory check reports the repository does not meet its contract"
		if len(failedIDs) > 0 {
			detail += " (failing rows: " + strings.Join(failedIDs, ", ") + ")"
		}
		row.Status = StatusFail
		row.Detail = truncate(cleanText(detail), 500)
		findings = append(findings, Finding{Row: "openfactory", Level: "problem", ID: "external-not-met", Message: row.Detail})
		return row, ext, findings
	}
	if exit != 0 {
		msg := fmt.Sprintf("openfactory check exited %d even though its report says the contract is met", exit)
		if cleanStderr != "" {
			msg += ": " + truncate(cleanStderr, 200)
		}
		row.Status = StatusFail
		row.Detail = msg
		findings = append(findings, Finding{Row: "openfactory", Level: "problem", ID: "external-exit", Message: msg})
		return row, ext, findings
	}
	row.Detail = fmt.Sprintf("openfactory check passed (%d of %d rows met)", doc.Met, doc.Total)
	return row, ext, findings
}

func stringField(m map[string]any, key string) string {
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func intField(m map[string]any, key string) int {
	switch v := m[key].(type) {
	case float64:
		if v >= 0 && v <= 1e9 {
			return int(v)
		}
	case json.Number:
		if n, err := v.Int64(); err == nil && n >= 0 && n <= 1e9 {
			return int(n)
		}
	}
	return 0
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 3 {
		return s[:n]
	}
	return s[:n-3] + "..."
}
