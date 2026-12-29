package cli

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
)

const initUsage = "usage: init [--out PATH] [--yes] [--dry-run] [--force] [--json]\n\n" +
	"Detects installed companion tools, optionally prompts for missing ones, and writes a version = 1 config.toml.\n"

type companionTool struct {
	Name        string `json:"name"`
	Role        string `json:"role"`
	InstallHint string `json:"install_hint"`
	Path        string `json:"path,omitempty"`
	Installed   bool   `json:"installed"`
}

var companionCatalog = []companionTool{
	{Name: "git", Role: "git repositories", InstallHint: "Install git via your package manager"},
	{Name: "gh", Role: "GitHub Issues & Projects", InstallHint: "brew install gh"},
	{Name: "ccswap", Role: "AI quota probe", InstallHint: "brew install andrew-bierman/tap/ccswap"},
	{Name: "cswap", Role: "AI quota probe", InstallHint: "brew install andrew-bierman/tap/cswap"},
	{Name: "ccusage", Role: "Claude Code spend probe", InstallHint: "npm i -g ccusage"},
	{Name: "codexbar", Role: "Codex/Claude quota probe", InstallHint: "brew install steipete/tap/codexbar"},
	{Name: "rex", Role: "terminal mux", InstallHint: "https://www.superlogical.com/rex"},
	{Name: "lambe", Role: "agent supervisor", InstallHint: "brew install andrew-bierman/tap/lambe"},
	{Name: "pigeon", Role: "agent messaging & approval", InstallHint: "brew install andrew-bierman/tap/pigeon"},
	{Name: "tk", Role: "local Markdown tickets", InstallHint: "brew install wedow/tools/ticket"},
}

type initOptions struct {
	LookPath func(string) (string, error)
	Cwd      func() (string, error)
}

func runInit(rest []string, d Deps) int {
	return runInitWith(rest, d, initOptions{})
}

func runInitWith(rest []string, d Deps, opts initOptions) int {
	fs := newFlagSet("init")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	outPath := fs.String("out", "", "path to write config.toml (default: ~/.config/"+brand.Name+"/config.toml)")
	yes := fs.Bool("yes", false, "write config.toml without prompting")
	dryRun := fs.Bool("dry-run", false, "print detected tools and generated config.toml without writing")
	force := fs.Bool("force", false, "overwrite an existing config.toml")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprint(d.Err, initUsage)
		return core.ExitUsage
	}

	lookPath := opts.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	cwdFn := opts.Cwd
	if cwdFn == nil {
		cwdFn = os.Getwd
	}

	targetPath := strings.TrimSpace(*outPath)
	if targetPath == "" {
		var err error
		targetPath, err = core.DefaultDeclarativeConfigPath()
		if err != nil {
			fmt.Fprintf(d.Err, "init: %v\n", err)
			return core.ExitFail
		}
	}

	detected, missing := detectCompanions(lookPath)
	cwd, _ := cwdFn()
	tomlText := renderDeclarativeConfigTOML(detected, cwd)

	// Always validate our generated config.toml before writing.
	cfg, err := core.ParseDeclarativeTOML([]byte(tomlText))
	if err == nil {
		err = cfg.Validate()
	}
	if err != nil {
		fmt.Fprintf(d.Err, "init: generated invalid config: %v\n", err)
		return core.ExitFail
	}

	written := false
	if !*dryRun {
		if _, statErr := os.Stat(targetPath); statErr == nil && !*force {
			if *asJSON {
				jsonOut(d.Out, initReport(targetPath, detected, missing, false, tomlText))
				return core.ExitOK
			}
			fmt.Fprintf(d.Out, "init: %s already exists (pass --force to overwrite)\n", core.Sanitize(targetPath))
			printCompanionSummary(d, detected, missing)
			return core.ExitOK
		}

		if !*yes {
			if !confirmWrite(d, targetPath, detected, missing) {
				fmt.Fprintln(d.Out, "init: canceled (nothing written)")
				return core.ExitOK
			}
		}

		if err := writeConfigAtomic(targetPath, []byte(tomlText)); err != nil {
			fmt.Fprintf(d.Err, "init: write %s: %v\n", core.Sanitize(targetPath), err)
			return core.ExitFail
		}
		written = true
	}

	if *asJSON {
		jsonOut(d.Out, initReport(targetPath, detected, missing, written, tomlText))
		return core.ExitOK
	}

	printCompanionSummary(d, detected, missing)
	if *dryRun {
		fmt.Fprintf(d.Out, "\n# Dry run (%s)\n%s", core.Sanitize(targetPath), tomlText)
	} else if written {
		fmt.Fprintf(d.Out, "\nWrote %s\nNext: run `%s up` or `%s config validate %s`\n",
			core.Sanitize(targetPath), brand.Name, brand.Name, core.Sanitize(targetPath))
	}
	return core.ExitOK
}

func detectCompanions(lookPath func(string) (string, error)) (detected []companionTool, missing []companionTool) {
	for _, tool := range companionCatalog {
		t := tool
		if p, err := lookPath(tool.Name); err == nil && p != "" {
			t.Installed = true
			t.Path = p
			detected = append(detected, t)
		} else {
			missing = append(missing, t)
		}
	}
	return detected, missing
}

func renderDeclarativeConfigTOML(detected []companionTool, cwd string) string {
	has := make(map[string]bool, len(detected))
	for _, t := range detected {
		has[t.Name] = true
	}

	var b strings.Builder
	b.WriteString("# Declarative configuration (~/.config/" + brand.Name + "/config.toml)\n")
	b.WriteString("# Never store raw secrets here; reference environment variable names.\n\n")
	b.WriteString("version = 1\n\n")
	b.WriteString("[hub]\n")
	b.WriteString("mode = \"local\"\n")
	b.WriteString("listen = \"127.0.0.1:8443\"\n")
	b.WriteString("token_env = \"ABACUS_HOST_TOKEN\"\n")

	if cwd != "" {
		baseName := strconv.Quote(filepath.Base(cwd))
		switch {
		case fileExists(filepath.Join(cwd, ".tickets")):
			b.WriteString("\n[[tasks.localtasks]]\n")
			b.WriteString("name = " + baseName + "\n")
			b.WriteString("path = " + strconv.Quote(cwd) + "\n")
			b.WriteString("kind = \"tickets\"\n")
		case fileExists(filepath.Join(cwd, "tasks.json")):
			b.WriteString("\n[[tasks.localtasks]]\n")
			b.WriteString("name = " + baseName + "\n")
			b.WriteString("path = " + strconv.Quote(filepath.Join(cwd, "tasks.json")) + "\n")
			b.WriteString("kind = \"json\"\n")
		case fileExists(filepath.Join(cwd, "tasks.jsonl")):
			b.WriteString("\n[[tasks.localtasks]]\n")
			b.WriteString("name = " + baseName + "\n")
			b.WriteString("path = " + strconv.Quote(filepath.Join(cwd, "tasks.jsonl")) + "\n")
			b.WriteString("kind = \"jsonl\"\n")
		case fileExists(filepath.Join(cwd, "TASKS.md")):
			b.WriteString("\n[[tasks.localtasks]]\n")
			b.WriteString("name = " + baseName + "\n")
			b.WriteString("path = " + strconv.Quote(filepath.Join(cwd, "TASKS.md")) + "\n")
			b.WriteString("kind = \"markdown\"\n")
		}
	}

	switch {
	case has["ccswap"]:
		b.WriteString("\n[[probes]]\n")
		b.WriteString("name = \"ccswap-quota\"\n")
		b.WriteString("preset = \"ccswap\"\n")
	case has["cswap"]:
		b.WriteString("\n[[probes]]\n")
		b.WriteString("name = \"cswap-quota\"\n")
		b.WriteString("preset = \"cswap\"\n")
	case has["codexbar"]:
		b.WriteString("\n[[probes]]\n")
		b.WriteString("name = \"codexbar-quota\"\n")
		b.WriteString("preset = \"codexbar\"\n")
	}

	if has["ccusage"] {
		b.WriteString("\n[[probes]]\n")
		b.WriteString("name = \"ccusage-spend\"\n")
		b.WriteString("preset = \"ccusage\"\n")
	}

	return b.String()
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func confirmWrite(d Deps, targetPath string, detected, missing []companionTool) bool {
	if d.In == nil {
		return false
	}
	printCompanionSummary(d, detected, missing)
	fmt.Fprintf(d.Out, "\nWrite config.toml to %s? [y/N]: ", core.Sanitize(targetPath))
	sc := bufio.NewScanner(d.In)
	if !sc.Scan() {
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(sc.Text()))
	return ans == "y" || ans == "yes"
}

func printCompanionSummary(d Deps, detected, missing []companionTool) {
	fmt.Fprintf(d.Out, "Detected tools (%d):", len(detected))
	for _, t := range detected {
		fmt.Fprintf(d.Out, " %s", t.Name)
	}
	fmt.Fprintln(d.Out)
	if len(missing) > 0 {
		fmt.Fprintf(d.Out, "Optional companions not found (%d):\n", len(missing))
		for _, t := range missing {
			fmt.Fprintf(d.Out, "  - %-10s (%s) -> %s\n", t.Name, t.Role, t.InstallHint)
		}
	}
}

func initReport(path string, detected, missing []companionTool, written bool, tomlText string) any {
	return struct {
		ConfigPath string          `json:"config_path"`
		Written    bool            `json:"written"`
		Detected   []companionTool `json:"detected"`
		Missing    []companionTool `json:"missing"`
		ConfigTOML string          `json:"config_toml"`
	}{
		ConfigPath: path,
		Written:    written,
		Detected:   detected,
		Missing:    missing,
		ConfigTOML: tomlText,
	}
}

func writeConfigAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.toml.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
