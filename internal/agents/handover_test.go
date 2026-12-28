package agents

import (
	"slices"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestDefaultPresetsResolvePlanAndQuick(t *testing.T) {
	names := []string{}
	for _, p := range DefaultPresets() {
		names = append(names, p.Name)
		if p.Account == "" || p.Model == "" {
			t.Errorf("preset %q must name both account and model: %+v", p.Name, p)
		}
	}
	if !slices.Equal(names, []string{"plan", "quick"}) {
		t.Fatalf("default presets = %v, want plan and quick", names)
	}
	plan, err := ResolvePreset("PLAN", nil)
	if err != nil || plan.Name != "plan" || plan.Account != "work" || plan.Model != "opus" {
		t.Fatalf("plan: %+v err=%v", plan, err)
	}
	quick, err := ResolvePreset("quick", nil)
	if err != nil || quick.Name != "quick" || quick.Account != "personal" || quick.Model != "haiku" {
		t.Fatalf("quick: %+v err=%v", quick, err)
	}
	// A caller's preset overrides one default without losing the other.
	override := []Preset{{Name: "plan", Account: "acct-x", Model: "model-y", Harness: "codex"}}
	got, err := ResolvePreset("plan", override)
	if err != nil || got.Account != "acct-x" || got.Model != "model-y" || got.Harness != "codex" {
		t.Fatalf("override: %+v err=%v", got, err)
	}
	if got, err := ResolvePreset("quick", override); err != nil || got.Account != "personal" || got.Model != "haiku" {
		t.Fatalf("quick stays available beside an override: %+v err=%v", got, err)
	}
	if _, err := ResolvePreset("nope", nil); err == nil || !strings.Contains(err.Error(), "plan") {
		t.Fatalf("unknown preset error should list the known names: %v", err)
	}
	if _, err := ResolvePreset("", nil); err == nil {
		t.Fatal("empty preset name must fail")
	}
}

func TestPlanHandoverBuildsCswapAndAtuinCrossHarnessCrossMachine(t *testing.T) {
	plan, err := PlanHandover(HandoverRequest{
		Preset: "plan", FromHarness: core.HarnessClaude, TargetHarness: core.HarnessCodex,
		Machine: "nzxt", Thread: "fix the login bug",
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Preset != "plan" || plan.Account != "work" || plan.Model != "opus" || plan.Harness != "codex" || plan.FromHarness != "claude-code" || plan.Machine != "nzxt" {
		t.Fatalf("resolved selection: %+v", plan)
	}
	if len(plan.Commands) != 2 {
		t.Fatalf("want cswap then atuin, got %+v", plan.Commands)
	}
	cswap := plan.Commands[0]
	if !slices.Equal(cswap.Argv, []string{"cswap", "switch", "work"}) || len(cswap.Env) != 0 {
		t.Fatalf("cswap command: %+v", cswap)
	}
	atuin := plan.Commands[1]
	wantArgv := []string{"atuin", "resume", "--in", "codex", "--branch", "@nzxt", "fix the login bug"}
	if !slices.Equal(atuin.Argv, wantArgv) {
		t.Fatalf("atuin argv = %v, want %v", atuin.Argv, wantArgv)
	}
	if atuin.Env["ABACUS_HANDOVER_MODEL"] != "opus" {
		t.Errorf("model env: %v", atuin.Env)
	}
	if _, hasClaudeModel := atuin.Env["ANTHROPIC_MODEL"]; hasClaudeModel {
		t.Errorf("a codex target must not get the Claude model variable: %v", atuin.Env)
	}
	exec := atuin.ExecArgv()
	if len(exec) < 2 || exec[0] != "env" || !slices.Contains(exec, "ABACUS_HANDOVER_MODEL=opus") || exec[len(exec)-1] != "fix the login bug" {
		t.Fatalf("exec argv: %v", exec)
	}
	if !strings.Contains(plan.Display, "cswap switch work") || !strings.Contains(plan.Display, "atuin resume --in codex --branch @nzxt") {
		t.Fatalf("display: %q", plan.Display)
	}
}

func TestPlanHandoverSameHarnessCrossMachineAndQuickModel(t *testing.T) {
	plan, err := PlanPresetHandover("quick", core.HarnessClaude, core.HarnessClaude, "", "macmini-andrew", nil)
	if err != nil {
		t.Fatal(err)
	}
	// same harness: no --in, still cross-machine via --branch
	want := []string{"atuin", "resume", "--branch", "@macmini-andrew"}
	if got := plan.Commands[1].Argv; !slices.Equal(got, want) {
		t.Fatalf("atuin argv = %v, want %v", got, want)
	}
	if plan.Account != "personal" || plan.Model != "haiku" || plan.Commands[0].Argv[2] != "personal" {
		t.Fatalf("quick preset was not resolved: %+v", plan)
	}
	if plan.Commands[1].Env["ANTHROPIC_MODEL"] != "haiku" {
		t.Errorf("claude target model env: %v", plan.Commands[1].Env)
	}
	// leading @ is accepted and normalized off the machine name
	if plan.Machine != "macmini-andrew" {
		t.Errorf("machine=%q", plan.Machine)
	}
}

func TestNextTargetHarnessIsCrossHarness(t *testing.T) {
	if got := NextTargetHarness(core.HarnessClaude); got != "codex" {
		t.Errorf("claude -> %q, want codex", got)
	}
	if got := NextTargetHarness(core.HarnessCodex); got != "claude-code" {
		t.Errorf("codex -> %q, want claude-code", got)
	}
	if got := NextTargetHarness("unknown-agent"); got != "claude-code" {
		t.Errorf("unknown -> %q, want claude-code", got)
	}
	for _, h := range HandoverHarnesses {
		if NextTargetHarness(h) == h {
			t.Errorf("NextTargetHarness(%q) returned itself", h)
		}
	}
	mapping := map[string]string{
		"claude": "claude-code", "claude-code": "claude-code", "Claude Code": "claude-code",
		"codex": "codex", "gemini": "antigravity", "agy": "antigravity", "opencode": "opencode",
	}
	for in, want := range mapping {
		if got, ok := AtuinHarness(in); !ok || got != want {
			t.Errorf("AtuinHarness(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	if _, ok := AtuinHarness("not-a-harness"); ok {
		t.Error("unknown harness must be rejected")
	}
}

func TestPlanHandoverRejectsUnsafeValues(t *testing.T) {
	cases := map[string]HandoverRequest{
		"unknown preset":   {Preset: "nosuch"},
		"missing account":  {TargetHarness: "codex"},
		"flag account":     {Account: "--force", TargetHarness: "codex"},
		"space account":    {Account: "work personal", TargetHarness: "codex"},
		"flag model":       {Account: "work", Model: "-oops", TargetHarness: "codex"},
		"user@host":        {Account: "work", TargetHarness: "codex", Machine: "me@nzxt"},
		"url machine":      {Account: "work", TargetHarness: "codex", Machine: "https://evil.test"},
		"flag thread":      {Account: "work", TargetHarness: "codex", Thread: "--in"},
		"bad target":       {Account: "work", TargetHarness: "no-such-harness"},
		"no target":        {Account: "work"},
		"newline in model": {Account: "work", TargetHarness: "codex", Model: "opus\nrm"},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			if plan, err := PlanHandover(req); err == nil {
				t.Fatalf("want refusal, got plan %+v", plan)
			}
		})
	}
	// inline fields override the preset; custom binaries are honored
	plan, err := PlanHandover(HandoverRequest{
		Preset: "plan", Account: "custom@example.test", Model: "sonnet", FromHarness: "claude", TargetHarness: "claude",
		Fork: true, Thread: "ship it", CswapBin: "/opt/cswap", AtuinBin: "/opt/atuin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(plan.Commands[0].Argv, []string{"/opt/cswap", "switch", "custom@example.test"}) {
		t.Errorf("cswap argv: %v", plan.Commands[0].Argv)
	}
	// same harness -> no --in and no --fork (there is no cross-harness fork)
	if got := plan.Commands[1].Argv; !slices.Equal(got, []string{"/opt/atuin", "resume", "ship it"}) {
		t.Errorf("atuin argv: %v", got)
	}
	if plan.Model != "sonnet" || plan.Commands[1].Env["ANTHROPIC_MODEL"] != "sonnet" {
		t.Errorf("inline model override: %+v", plan)
	}
	// cross harness + fork adds --fork before the query
	fork, err := PlanHandover(HandoverRequest{Account: "work", FromHarness: "claude", TargetHarness: "codex", Fork: true, Thread: "ship it"})
	if err != nil {
		t.Fatal(err)
	}
	if got := fork.Commands[1].Argv; !slices.Equal(got, []string{"atuin", "resume", "--in", "codex", "--fork", "ship it"}) {
		t.Errorf("fork argv: %v", got)
	}
}
