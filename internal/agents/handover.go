package agents

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Handover is the one-key continuation of a session in another harness (and optionally another
// machine, through Atuin's synced branches) under a named account+model preset. Abacus only builds
// and delegates the commands: cswap owns account switching and Atuin owns thread history/sync and
// launching the target harness. Nothing here reads credential stores, auth files or PTYs.

// Preset names one account and model to use for a handover. Harness is the default target harness
// (empty means keep the source harness); Machine is an optional Atuin branch host (e.g. "nzxt").
type Preset struct {
	Name    string `json:"name"`
	Account string `json:"account"`
	Model   string `json:"model"`
	Harness string `json:"harness,omitempty"`
	Machine string `json:"machine,omitempty"`
	Note    string `json:"note,omitempty"`
}

// DefaultPresets are the two built-in account+model presets: "plan" for deliberate work (the work
// account on a strong model) and "quick" for fast, cheap turns (the personal account on a small
// model). Accounts match the aliases cswap commonly holds; callers may override them.
func DefaultPresets() []Preset {
	return []Preset{
		{Name: "plan", Account: "work", Model: "opus", Harness: core.HarnessClaude, Note: "work/opus"},
		{Name: "quick", Account: "personal", Model: "haiku", Harness: core.HarnessClaude, Note: "personal/haiku"},
	}
}

// ResolvePreset looks up a preset by name (case-insensitive). Presets in the passed slice win over
// the built-in defaults, so callers can override just one of plan/quick and keep the other.
func ResolvePreset(name string, presets []Preset) (Preset, error) {
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" {
		return Preset{}, fmt.Errorf("handover: a preset name is required")
	}
	for _, pool := range [][]Preset{presets, DefaultPresets()} {
		for _, p := range pool {
			if strings.EqualFold(strings.TrimSpace(p.Name), want) {
				p.Name = want
				if p.Note == "" {
					if p.Model != "" {
						p.Note = p.Account + "/" + p.Model
					} else {
						p.Note = p.Account
					}
				}
				return p, nil
			}
		}
	}
	names := []string{}
	for _, p := range append(append([]Preset{}, presets...), DefaultPresets()...) {
		if p.Name != "" {
			names = append(names, p.Name)
		}
	}
	return Preset{}, fmt.Errorf("handover: unknown preset %q (known: %s)", name, strings.Join(uniqueStrings(names), ", "))
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		k := strings.ToLower(s)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, s)
	}
	return out
}

// HandoverHarnesses is the target harness order used when one key picks the next harness: the names
// in the form Atuin's `--in` accepts.
var HandoverHarnesses = []string{
	"claude-code", "codex", "opencode", "pi", "copilot", "grok", "hermes", "antigravity", "kiro", "omp", "vibe",
}

// AtuinHarness maps an abacus/Rex harness name to the name `atuin resume --in` accepts. Names that
// Atuin uses unchanged are returned as-is; unknown names are not accepted (never put arbitrary text in
// an argv).
func AtuinHarness(name string) (string, bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	switch n {
	case "claude", "claude-code", "claude code":
		return "claude-code", true
	case "codex":
		return "codex", true
	case "copilot", "github-copilot", "github copilot":
		return "copilot", true
	case "grok":
		return "grok", true
	case "hermes":
		return "hermes", true
	case "kiro":
		return "kiro", true
	case "opencode", "open-code":
		return "opencode", true
	case "pi":
		return "pi", true
	case "omp":
		return "omp", true
	case "vibe":
		return "vibe", true
	case "gemini", "agy", "antigravity":
		return "antigravity", true
	}
	return "", false
}

// NextTargetHarness picks the next harness in HandoverHarnesses that differs from source, so one key
// hands a session across harnesses. source may be empty or unknown; then claude-code is chosen.
func NextTargetHarness(source string) string {
	src, ok := AtuinHarness(source)
	if !ok {
		return HandoverHarnesses[0]
	}
	for _, h := range HandoverHarnesses {
		if h != src {
			return h
		}
	}
	return HandoverHarnesses[0]
}

// HandoverRequest describes the handover to build. Preset and inline fields may be mixed: a preset
// supplies account, model, harness and machine, and non-empty inline fields override them.
type HandoverRequest struct {
	Preset        string
	Presets       []Preset
	Account       string
	Model         string
	FromHarness   string
	TargetHarness string
	Thread        string
	Machine       string
	Note          string
	Fork          bool
	CswapBin      string
	AtuinBin      string
}

// HandoverCommand is one command in a handover plan. Env is applied to the command (and folded into
// ExecArgv as `env K=V ...` so the TUI's terminal handoff carries it too).
type HandoverCommand struct {
	Argv []string          `json:"argv"`
	Env  map[string]string `json:"env,omitempty"`
}

// ExecArgv is the argv to exec: an `env K=V` prefix when Env is non-empty, then Argv. Keys are sorted
// so the command is deterministic.
func (c HandoverCommand) ExecArgv() []string {
	if len(c.Env) == 0 {
		return append([]string(nil), c.Argv...)
	}
	keys := make([]string, 0, len(c.Env))
	for k := range c.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := []string{"env"}
	for _, k := range keys {
		out = append(out, k+"="+c.Env[k])
	}
	return append(out, c.Argv...)
}

// String renders the command for a notice or log, shell-quoted for readability only.
func (c HandoverCommand) String() string {
	args := c.ExecArgv()
	for i := range args {
		args[i] = shellQuote(args[i])
	}
	return strings.Join(args, " ")
}

func shellQuote(s string) string {
	safe := s != ""
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_@%+=:,./-", r)) {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// HandoverPlan is the resolved selection plus the commands to run, in order: cswap switches the
// account, then atuin resumes the thread in the target harness/machine.
type HandoverPlan struct {
	Preset      string            `json:"preset,omitempty"`
	Account     string            `json:"account,omitempty"`
	Model       string            `json:"model,omitempty"`
	Harness     string            `json:"harness,omitempty"`      // Atuin harness name
	FromHarness string            `json:"from_harness,omitempty"` // Atuin harness name when known
	Machine     string            `json:"machine,omitempty"`      // Atuin branch host, no leading @
	Thread      string            `json:"thread,omitempty"`
	Note        string            `json:"note,omitempty"`
	Commands    []HandoverCommand `json:"commands"`
	Display     string            `json:"display"`
}

// Argvs returns the executable argvs (Env folded in) for callers that run commands directly.
func (p HandoverPlan) Argvs() [][]string {
	out := make([][]string, 0, len(p.Commands))
	for _, c := range p.Commands {
		out = append(out, c.ExecArgv())
	}
	return out
}

var (
	handoverAccountRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@+-]{0,127}$`)
	handoverModelRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	handoverMachineRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

// handoverModelEnv maps a target harness to the environment variable its CLI reads for a model
// override, when there is a known one. ABACUS_HANDOVER_MODEL is always set so wrappers can see it.
func handoverModelEnv(atuinHarness string) string {
	switch atuinHarness {
	case "claude-code":
		return "ANTHROPIC_MODEL"
	case "opencode":
		return "OPENCODE_MODEL"
	case "pi", "omp":
		return "PI_MODEL"
	case "antigravity":
		return "GEMINI_MODEL"
	}
	return ""
}

// PlanHandover resolves the preset/request and constructs the cswap + atuin commands. It is pure:
// absent tools fail later at execution time (gracefully, with a notice), never here. It rejects
// values that could be read as flags or shell metacharacters because they go into an argv.
func PlanHandover(req HandoverRequest) (HandoverPlan, error) {
	var plan HandoverPlan
	var preset Preset
	if strings.TrimSpace(req.Preset) != "" {
		p, err := ResolvePreset(req.Preset, req.Presets)
		if err != nil {
			return plan, err
		}
		preset = p
		plan.Preset = p.Name
	}
	first := func(vs ...string) string {
		for _, v := range vs {
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		}
		return ""
	}
	account := first(req.Account, preset.Account)
	model := first(req.Model, preset.Model)
	machineRaw := first(req.Machine, preset.Machine)
	thread := strings.TrimSpace(req.Thread)
	note := first(req.Note, preset.Note)

	sourceHarness := first(req.FromHarness)
	sourceCanon, sourceOK := AtuinHarness(sourceHarness)
	if sourceHarness != "" && !sourceOK {
		sourceCanon = strings.ToLower(sourceHarness)
	}
	target := first(req.TargetHarness, preset.Harness, sourceHarness)
	if target == "" {
		return plan, fmt.Errorf("handover: no target harness and no source harness to keep")
	}
	targetCanon, ok := AtuinHarness(target)
	if !ok {
		return plan, fmt.Errorf("handover: unsupported target harness %q (Atuin accepts: %s)", target, strings.Join(HandoverHarnesses, ", "))
	}
	if account == "" {
		return plan, fmt.Errorf("handover: no account selected (name a preset or pass an account)")
	}
	if !handoverAccountRE.MatchString(account) {
		return plan, fmt.Errorf("handover: account %q is not a safe cswap account name", account)
	}
	if model != "" && !handoverModelRE.MatchString(model) {
		return plan, fmt.Errorf("handover: model %q is not a safe model name", model)
	}
	machine := ""
	if machineRaw != "" {
		machineRaw = strings.TrimPrefix(strings.TrimSpace(machineRaw), "@")
		if !handoverMachineRE.MatchString(machineRaw) {
			return plan, fmt.Errorf("handover: machine %q is not a safe host name (use a name, not user@host or a URL)", machineRaw)
		}
		machine = machineRaw
	}
	if thread != "" {
		if strings.HasPrefix(thread, "-") || strings.ContainsAny(thread, "\x00\r\n\t") || len([]rune(thread)) > 256 {
			return plan, fmt.Errorf("handover: thread query is not a safe argument")
		}
	}

	cswapBin := first(req.CswapBin, "cswap")
	atuinBin := first(req.AtuinBin, "atuin")
	plan.Account, plan.Model, plan.Harness, plan.Machine, plan.Thread, plan.Note = account, model, targetCanon, machine, thread, note
	if sourceOK {
		plan.FromHarness = sourceCanon
	}

	// 1) cswap selects the account (delegated: cswap owns auth/credential stores).
	plan.Commands = append(plan.Commands, HandoverCommand{
		Argv: []string{cswapBin, "switch", account},
	})

	// 2) atuin resumes/continues the thread, across harnesses with --in and across machines with
	// --branch @host (Atuin sync owns moving the history between machines).
	argv := []string{atuinBin, "resume"}
	crossHarness := sourceCanon != targetCanon
	if crossHarness {
		argv = append(argv, "--in", targetCanon)
	}
	if req.Fork && crossHarness {
		argv = append(argv, "--fork")
	}
	if machine != "" {
		argv = append(argv, "--branch", "@"+machine)
	}
	if thread != "" {
		argv = append(argv, thread)
	}
	env := map[string]string{}
	if model != "" {
		env["ABACUS_HANDOVER_MODEL"] = model
		if k := handoverModelEnv(targetCanon); k != "" {
			env[k] = model
		}
	}
	plan.Commands = append(plan.Commands, HandoverCommand{Argv: argv, Env: env})

	displays := make([]string, 0, len(plan.Commands))
	for _, c := range plan.Commands {
		displays = append(displays, c.String())
	}
	plan.Display = strings.Join(displays, " && ")
	return plan, nil
}

// PlanPresetHandover is the one-key convenience: it resolves preset by name, hands sourceHarness to
// the next harness (unless targetHarness is given), and builds the plan.
func PlanPresetHandover(preset, sourceHarness, targetHarness, thread, machine string, presets []Preset) (HandoverPlan, error) {
	if strings.TrimSpace(targetHarness) == "" && strings.TrimSpace(sourceHarness) != "" {
		targetHarness = NextTargetHarness(sourceHarness)
	}
	return PlanHandover(HandoverRequest{
		Preset: preset, Presets: presets, FromHarness: sourceHarness,
		TargetHarness: targetHarness, Thread: thread, Machine: machine,
	})
}
