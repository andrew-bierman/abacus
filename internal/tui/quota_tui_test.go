package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/agents"
	"github.com/andrew-bierman/abacus/internal/core"
)

func pct94() *float64 { v := 94.99; return &v }
func pct95() *float64 { v := 95.0; return &v }
func pct96() *float64 { v := 95.6; return &v }
func pct10() *float64 { v := 10.0; return &v }

func TestQuotaStripRendersAccountsAndWarnsAt95(t *testing.T) {
	s := newAgentsSection(nil)
	s.th = asciiTheme().WithASCII(false)
	s.report = core.AgentsReport{RateLimits: []core.RateLimit{
		{Harness: core.HarnessClaude, Account: "personal", FiveHourPct: pct94(), SevenDayPct: pct10()},
		{Harness: core.HarnessClaude, Account: "work", FiveHourPct: pct95(), SevenDayPct: pct10()},
		{Harness: core.HarnessClaude, Account: "team", FiveHourPct: pct10(), SevenDayPct: pct96()},
		{Harness: core.HarnessCodex}, // unknown windows: nothing drawn
	}}
	lines := s.strip(220)
	if len(lines) != 3 {
		t.Fatalf("want three account lines, got %d:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	if !strings.Contains(lines[0], "personal") || !strings.Contains(lines[0], "5h") || !strings.Contains(lines[0], "7d") {
		t.Errorf("personal line: %q", lines[0])
	}
	if strings.Contains(lines[0], agents.QuotaWarnBadge) {
		t.Errorf("94.99%% must not warn: %q", lines[0])
	}
	for i, line := range []string{lines[1], lines[2]} {
		if !strings.Contains(line, agents.QuotaWarnBadge) || !strings.Contains(line, "95%") && !strings.Contains(line, "96%") {
			t.Errorf("line %d at/above 95%% must carry the warning badge and share: %q", i+1, line)
		}
	}
	if !strings.Contains(lines[1], "work") || !strings.Contains(lines[2], "team") {
		t.Errorf("account names must label the bars: %q / %q", lines[1], lines[2])
	}
}

func TestQuotaStripRendersPaceProjection(t *testing.T) {
	expOK, expFast := 71.0, 40.0
	yes, no := true, false
	pct57, pct75 := 57.0, 75.0
	s := newAgentsSection(nil)
	s.th = asciiTheme().WithASCII(false)
	s.report = core.AgentsReport{RateLimits: []core.RateLimit{
		{Harness: core.HarnessClaude, Account: "personal", SevenDayPct: &pct57, SevenDayExpectedPct: &expOK, SevenDayWillLast: &yes},
		{Harness: core.HarnessClaude, Account: "work", FiveHourPct: &pct75, FiveHourExpectedPct: &expFast, FiveHourWillLast: &no},
		{Harness: core.HarnessClaude, Account: "old", SevenDayPct: &pct57, SevenDayExpectedPct: &expOK, SevenDayWillLast: &yes, Stale: true},
	}}
	lines := s.strip(220)
	if len(lines) != 3 {
		t.Fatalf("want 3 lines, got %d", len(lines))
	}
	if !strings.Contains(lines[0], "(exp 71%, ok)") {
		t.Errorf("personal pace missing: %q", lines[0])
	}
	if !strings.Contains(lines[1], "(exp 40%, fast)") {
		t.Errorf("work pace missing: %q", lines[1])
	}
	if strings.Contains(lines[2], "exp 71%") {
		t.Errorf("stale quota must not display pace projection: %q", lines[2])
	}
}

type handoverRecorder struct{ calls [][]string }

func (r *handoverRecorder) handoff(argv []string) tea.Cmd {
	r.calls = append(r.calls, append([]string(nil), argv...))
	return func() tea.Msg { return handoffDoneMsg{} }
}

func handoverSection(rec *handoverRecorder, harness string) *agentsSection {
	s := newAgentsSection(nil)
	s.th = asciiTheme()
	s.report = core.AgentsReport{Agents: []core.Agent{{
		ID: "a1", Harness: harness, PID: 123, Repo: "orchard", State: core.AgentRunning, Source: core.EvidenceMonitor, Task: "ship it",
	}}}
	s.handoff = rec.handoff
	s.machine = "nzxt"
	return s
}

func TestAgentsHandoverKeyDelegatesCswapThenAtuin(t *testing.T) {
	rec := &handoverRecorder{}
	s := handoverSection(rec, core.HarnessClaude)
	_, cmd := s.Update(runeKey("h"))
	if cmd == nil || len(rec.calls) != 1 || !slices.Equal(rec.calls[0], []string{"cswap", "switch", "work"}) {
		t.Fatalf("first command must be the plan preset account through cswap: calls=%v cmd=%v", rec.calls, cmd)
	}
	// first command finishes: the section queues the atuin handover
	msg := cmd()
	_, cmd = s.Update(msg)
	if cmd == nil || len(rec.calls) != 2 {
		t.Fatalf("second command must follow: calls=%v cmd=%v", rec.calls, cmd)
	}
	got := rec.calls[1]
	if got[0] != "env" || !slices.Contains(got, "ABACUS_HANDOVER_MODEL=opus") || slices.Contains(got, "ANTHROPIC_MODEL=opus") {
		t.Errorf("model env for codex target: %v", got)
	}
	// cross-harness (claude-code -> codex) and cross-machine (@nzxt)
	if !slices.Contains(got, "--in") || !slices.Contains(got, "codex") || !slices.Contains(got, "--branch") || !slices.Contains(got, "@nzxt") {
		t.Errorf("atuin argv missing cross-harness/cross-machine flags: %v", got)
	}
	if !slices.Contains(got, "atuin") || got[len(got)-1] != "@nzxt" || got[len(got)-3] != "codex" {
		t.Errorf("atuin argv order: %v", got)
	}
	_, cmd = s.Update(cmd()) // second finish
	if cmd != nil || s.handoverRunning || len(s.handoverQueue) != 0 {
		t.Errorf("handover must be finished after two commands: cmd=%v running=%v q=%v", cmd, s.handoverRunning, s.handoverQueue)
	}
	if !strings.Contains(s.notice, "handover launched") {
		t.Errorf("notice: %q", s.notice)
	}
}

func TestAgentsHandoverPresetCycleSwitchesAccountAndModel(t *testing.T) {
	rec := &handoverRecorder{}
	s := handoverSection(rec, core.HarnessCodex)
	if s.activePreset().Name != "plan" {
		t.Fatalf("default preset = %q", s.activePreset().Name)
	}
	s.Update(runeKey("p"))
	if got := s.activePreset(); got.Name != "quick" || got.Account != "personal" || got.Model != "haiku" {
		t.Fatalf("after p: %+v", got)
	}
	if !strings.Contains(s.notice, "quick") || !strings.Contains(s.notice, "personal/haiku") {
		t.Errorf("cycling the preset must be visible: %q", s.notice)
	}
	_, cmd := s.Update(runeKey("h"))
	if len(rec.calls) != 1 || !slices.Equal(rec.calls[0], []string{"cswap", "switch", "personal"}) {
		t.Fatalf("quick account command: %v", rec.calls)
	}
	_, cmd = s.Update(cmd())
	if len(rec.calls) != 2 {
		t.Fatalf("atuin not called: %v", rec.calls)
	}
	got := rec.calls[1]
	if !slices.Contains(got, "ANTHROPIC_MODEL=haiku") || !slices.Contains(got, "--in") || !slices.Contains(got, "claude-code") {
		// codex source -> claude-code target: model env is the Claude variable and --in is present
		t.Errorf("quick claude target argv: %v", got)
	}
	_, cmd = s.Update(cmd())
	if cmd != nil || !strings.Contains(s.notice, "handover launched") {
		t.Errorf("quick handover completion: cmd=%v notice=%q", cmd, s.notice)
	}
}

func TestAgentsHandoverFallsBackWhenToolMissingOrDemo(t *testing.T) {
	rec := &handoverRecorder{}
	s := handoverSection(rec, core.HarnessClaude)
	s.handoff = func(argv []string) tea.Cmd {
		rec.calls = append(rec.calls, argv)
		return func() tea.Msg {
			return handoffDoneMsg{err: errors.New("exec: \"cswap\": executable file not found\x1b[2J")}
		}
	}
	_, cmd := s.Update(runeKey("h"))
	_, cmd = s.Update(cmd())
	if cmd != nil || s.handoverRunning || len(s.handoverQueue) != 0 {
		t.Fatalf("a missing tool must stop the handover cleanly: cmd=%v running=%v q=%v", cmd, s.handoverRunning, s.handoverQueue)
	}
	if !strings.Contains(s.notice, "handover stopped") || !strings.Contains(s.notice, "cswap") || strings.Contains(s.notice, "\x1b") {
		t.Fatalf("notice must explain the failure sanitized: %q", s.notice)
	}

	// demo mode: shows the constructed plan and never calls the runner
	rec2 := &handoverRecorder{}
	d := handoverSection(rec2, core.HarnessClaude)
	d.demo = true
	_, cmd = d.Update(runeKey("h"))
	if cmd != nil || len(rec2.calls) != 0 {
		t.Fatalf("demo mode ran a command: cmd=%v calls=%v", cmd, rec2.calls)
	}
	if !strings.Contains(d.notice, "cswap switch work") || !strings.Contains(d.notice, "atuin resume --in codex --branch @nzxt") {
		t.Errorf("demo notice should show the plan: %q", d.notice)
	}
}

func TestAgentsHandoverWithoutSelectionSaysSo(t *testing.T) {
	rec := &handoverRecorder{}
	s := newAgentsSection(nil)
	s.handoff = rec.handoff
	_, cmd := s.Update(runeKey("h"))
	if cmd != nil || len(rec.calls) != 0 || !strings.Contains(s.notice, "no agent") {
		t.Fatalf("cmd=%v calls=%v notice=%q", cmd, rec.calls, s.notice)
	}
}

// TestAgentsTabHandoverDelegatesInProductionModel drives the same path `abacus tui` builds: the real
// Model with the Agents tab constructed by NewWithHandoff, not a hand-built section.
func TestAgentsTabHandoverDelegatesInProductionModel(t *testing.T) {
	t.Setenv("ABACUS_HANDOVER_MACHINE", "nzxt")
	rec := &handoverRecorder{}
	m := sized(NewWithHandoff(nil, rec.handoff, WithTheme(asciiTheme()), WithFullView(noFullView)), 120, 36)
	m, _ = m.Update(agentsMsg{report: core.AgentsReport{Agents: []core.Agent{{
		ID: "a1", Harness: core.HarnessClaude, PID: 321, Repo: "orchard", State: core.AgentRunning, Source: core.EvidenceMonitor, Task: "ship it",
	}}}})
	m = press(m, "5")
	next, cmd := m.Update(runeKey("h"))
	if cmd == nil || len(rec.calls) != 1 || !slices.Equal(rec.calls[0], []string{"cswap", "switch", "work"}) {
		t.Fatalf("the real Agents tab did not delegate to cswap: calls=%v cmd=%v", rec.calls, cmd)
	}
	_, cmd = next.Update(cmd())
	if len(rec.calls) != 2 || cmd == nil {
		t.Fatalf("the real Agents tab did not follow with atuin: calls=%v cmd=%v", rec.calls, cmd)
	}
	second := rec.calls[1]
	if !slices.Contains(second, "--in") || !slices.Contains(second, "codex") || !slices.Contains(second, "--branch") || !slices.Contains(second, "@nzxt") {
		t.Fatalf("machine/harness flags missing from production handover: %v", second)
	}
	if !slices.Contains(second, "ABACUS_HANDOVER_MODEL=opus") {
		t.Fatalf("preset model missing from production handover: %v", second)
	}
	_, _ = next.Update(cmd())
	if s := agentsSec(next); !strings.Contains(s.notice, "handover launched") {
		t.Fatalf("notice after both commands: %q", s.notice)
	}

	// WithHandoverMachine wins over the environment when a caller configures it.
	envRec := &handoverRecorder{}
	envModel := sized(NewWithHandoff(nil, envRec.handoff, WithTheme(asciiTheme()), WithFullView(noFullView), WithHandoverMachine("macmini")), 120, 36)
	envModel, _ = envModel.Update(agentsMsg{report: core.AgentsReport{Agents: []core.Agent{{
		ID: "a1", Harness: core.HarnessClaude, PID: 321, Repo: "orchard", State: core.AgentRunning, Source: core.EvidenceMonitor,
	}}}})
	envModel = press(envModel, "5")
	next, cmd = envModel.Update(runeKey("h"))
	if cmd == nil || len(envRec.calls) != 1 {
		t.Fatalf("option-configured handover did not start: calls=%v cmd=%v", envRec.calls, cmd)
	}
	_, cmd = next.Update(cmd())
	if len(envRec.calls) != 2 || cmd == nil || !slices.Contains(envRec.calls[1], "@macmini") || slices.Contains(envRec.calls[1], "@nzxt") {
		t.Fatalf("WithHandoverMachine did not override env: %v", envRec.calls)
	}
}

func TestAgentsTabHandoverInDemoModelShowsPlanOnly(t *testing.T) {
	rec := &handoverRecorder{}
	m := sized(NewWithHandoff(demoEntries(), rec.handoff, WithTheme(asciiTheme()), WithFullView(noFullView)), 120, 36)
	m, _ = m.Update(agentsMsg{report: core.AgentsReport{Agents: []core.Agent{{
		ID: "a1", Harness: core.HarnessClaude, PID: 321, Repo: "orchard", State: core.AgentRunning, Source: core.EvidenceMonitor,
	}}}})
	m = press(m, "5")
	_, cmd := m.Update(runeKey("h"))
	if cmd != nil || len(rec.calls) != 0 {
		t.Fatalf("demo model ran handover commands: cmd=%v calls=%v", cmd, rec.calls)
	}
	if s := agentsSec(m); !strings.Contains(s.notice, "cswap switch work") {
		t.Fatalf("demo handover should show its plan: %q", s.notice)
	}
}
