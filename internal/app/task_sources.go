package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/github"
	"github.com/andrew-bierman/abacus/internal/graph"
	"github.com/andrew-bierman/abacus/internal/localtasks"
)

const maxGitConfigBytes = 256 << 10 // 256 KiB safety cap for .git/config

// localTasksModule adapts localtasks.Provider to core.Module so Core, CLI, and TUI
// can load .tickets/, tasks.json, tasks.jsonl, or Markdown tasks out of the box.
type localTasksModule struct {
	*localtasks.Provider
	root string
	kind localtasks.SourceKind
}

var (
	_ core.Module            = (*localTasksModule)(nil)
	_ core.TaskSource        = (*localTasksModule)(nil)
	_ core.TaskProvider      = (*localTasksModule)(nil)
	_ core.TaskReader        = (*localTasksModule)(nil)
	_ core.TaskFingerprinter = (*localTasksModule)(nil)
)

func (m *localTasksModule) ID() string   { return "localtasks" }
func (m *localTasksModule) Name() string { return "Local tasks" }

func (m *localTasksModule) Detect(context.Context) core.Detection {
	return core.Detection{
		State:  core.Ready,
		Source: core.SourceBundled,
		Detail: fmt.Sprintf("%s (%s)", m.root, m.kind),
	}
}

func (m *localTasksModule) Doctor(ctx context.Context) []core.Check {
	rep, err := m.Tasks(ctx)
	if err != nil {
		return []core.Check{{Name: "local tasks", Status: core.StatusWarn, Detail: core.Sanitize(err.Error())}}
	}
	return []core.Check{{Name: "local tasks", Status: core.StatusOK, Detail: rep.Summary}}
}

func (m *localTasksModule) Status(ctx context.Context) core.Status {
	rep, err := m.Tasks(ctx)
	if err != nil {
		return core.Status{Summary: "error: " + core.Sanitize(err.Error())}
	}
	return core.Status{Summary: rep.Summary, Source: core.SourceTracker}
}

// githubTaskModule adapts github.Provider to core.Module so Core, CLI, and TUI
// can read GitHub Issues or Projects v2 directly over HTTPS without .beads or gh.
type githubTaskModule struct {
	*github.Provider
	source string
}

var (
	_ core.Module            = (*githubTaskModule)(nil)
	_ core.TaskSource        = (*githubTaskModule)(nil)
	_ core.TaskProvider      = (*githubTaskModule)(nil)
	_ core.TaskReader        = (*githubTaskModule)(nil)
	_ core.TaskFingerprinter = (*githubTaskModule)(nil)
)

func (m *githubTaskModule) ID() string   { return "github" }
func (m *githubTaskModule) Name() string { return "GitHub Issues" }

func (m *githubTaskModule) Detect(context.Context) core.Detection {
	return core.Detection{
		State:  core.Ready,
		Source: core.SourceBundled,
		Detail: fmt.Sprintf("%s (%s)", m.TrackerName(), m.source),
	}
}

func (m *githubTaskModule) Doctor(ctx context.Context) []core.Check {
	rep, err := m.Tasks(ctx)
	if err != nil {
		return []core.Check{{Name: "github issues", Status: core.StatusWarn, Detail: core.Sanitize(err.Error())}}
	}
	return []core.Check{{Name: "github issues", Status: core.StatusOK, Detail: rep.Summary}}
}

func (m *githubTaskModule) Status(ctx context.Context) core.Status {
	rep, err := m.Tasks(ctx)
	if err != nil {
		return core.Status{Summary: "error: " + core.Sanitize(err.Error())}
	}
	return core.Status{Summary: rep.Summary, Source: core.SourceLive}
}

// taskSourceGraphAdapter adapts any core.TaskSource to graph.IssueSource so
// Abacus's in-process dependency graph and insights engine work over localtasks
// and GitHub Issues just like Beads.
type taskSourceGraphAdapter struct {
	src core.TaskSource
}

func (a taskSourceGraphAdapter) Issues(ctx context.Context) ([]graph.Issue, error) {
	snap, err := a.src.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]graph.Issue, 0, len(snap.Issues))
	for _, it := range snap.Issues {
		deps := make([]graph.Dependency, 0, len(it.Deps))
		for _, d := range it.Deps {
			if strings.TrimSpace(d.DependsOn) != "" {
				deps = append(deps, graph.Dependency{ID: d.DependsOn, Type: graph.ParseDepType(d.Type), Gate: d.Gate})
			}
		}
		out = append(out, graph.Issue{
			ID:        it.ID,
			Title:     it.Title,
			Status:    graph.ParseStatus(it.Status),
			Priority:  it.Priority,
			Type:      it.Type,
			UpdatedAt: it.UpdatedAt,
			DependsOn: deps,
			Labels:    append([]string(nil), it.Labels...),
		})
	}
	return out, nil
}

// resolveVanillaTaskSource selects an out-of-the-box pure-Go task provider
// (GitHub Issues/Projects or local tk/JSON/Markdown tasks) according to:
//  1. Explicit --repo or ABACUS_GITHUB_REPO (always wins)
//  2. Existing .beads tracker or explicit --tracker / ABACUS_BD_DIR -> nil (keep bd)
//  3. Configured [[tasks.localtasks]] or [[tasks.github]] in declarative config.toml
//  4. Local tasks (.tickets/, tasks.json, tasks.jsonl, Markdown) in e.Cwd
//  5. GitHub remote detected from .git/config in e.Cwd (unless ABACUS_NO_GITHUB_AUTODETECT=1)
func resolveVanillaTaskSource(
	o cli.Options,
	e Env,
	decl core.DeclarativeConfig,
	hasDecl bool,
	beadsFound bool,
	beadsExplicit bool,
) (mod core.Module, src core.TaskSource, trackerSource string, warn string) {
	// 1. Explicit GitHub repository override (--repo or ABACUS_GITHUB_REPO).
	repoSlug := strings.TrimSpace(o.Repo)
	sourceLabel := "flag"
	if repoSlug == "" {
		repoSlug = strings.TrimSpace(e.Getenv("ABACUS_GITHUB_REPO"))
		sourceLabel = "ABACUS_GITHUB_REPO"
	}
	if repoSlug != "" {
		m, err := buildGitHubTaskModule(repoSlug, sourceLabel, e)
		if err != nil {
			return nil, nil, "", fmt.Sprintf("GitHub task provider (%s): %s", sourceLabel, core.Sanitize(err.Error()))
		}
		return m, m, sourceLabel, ""
	}

	// 2. Preserve existing Beads precedence whenever a .beads tracker was found or requested.
	if beadsFound || beadsExplicit {
		return nil, nil, "", ""
	}

	// 3. Declarative config.toml task sources ([[tasks.localtasks]], then [[tasks.github]]).
	if hasDecl {
		for _, lt := range decl.Tasks.LocalTasks {
			expanded, err := expandHomePath(lt.Path)
			if err != nil {
				continue
			}
			if disc, err := localtasks.Discover(expanded); err == nil {
				p := localtasks.NewProvider(expanded)
				m := &localTasksModule{Provider: p, root: disc.Root, kind: disc.Kind}
				return m, m, "config.toml (localtasks)", ""
			}
		}
		for _, gh := range decl.Tasks.GitHub {
			m, err := buildGitHubTaskModuleFromConfig(gh, e)
			if err != nil {
				return nil, nil, "", fmt.Sprintf("config.toml tasks.github (%s): %s", core.Sanitize(gh.Repo), core.Sanitize(err.Error()))
			}
			return m, m, "config.toml (github)", ""
		}
	}

	// 4. Local task files (.tickets/, tasks.json, tasks.jsonl, TASKS.md, TODO.md) in Cwd.
	if strings.TrimSpace(e.Cwd) != "" {
		if disc, err := localtasks.Discover(e.Cwd); err == nil {
			p := localtasks.NewProvider(e.Cwd)
			m := &localTasksModule{Provider: p, root: disc.Root, kind: disc.Kind}
			return m, m, "localtasks", ""
		}
	}

	// 5. Git remote fallback to GitHub Issues (pure-Go .git/config read, zero subprocesses).
	if strings.TrimSpace(e.Cwd) != "" && e.Getenv("ABACUS_NO_GITHUB_AUTODETECT") != "1" {
		if owner, repo, ok := detectGitHubRemote(e.Cwd); ok {
			m, err := buildGitHubTaskModule(owner+"/"+repo, "git-remote", e)
			if err == nil {
				return m, m, "github-remote", ""
			}
		}
	}

	return nil, nil, "", ""
}

func buildGitHubTaskModuleFromConfig(gh core.GitHubTaskSourceConfig, e Env) (*githubTaskModule, error) {
	owner, repo, err := github.ParseRepoSlug(gh.Repo)
	if err != nil {
		return nil, err
	}
	token := ""
	if gh.TokenEnv != "" && e.Getenv != nil {
		token = strings.TrimSpace(e.Getenv(gh.TokenEnv))
	}
	if token == "" {
		token = githubToken(e)
	}
	state := "open"
	if gh.IncludeClosed {
		state = "all"
	}
	cfg := github.Config{
		Owner:         owner,
		Repo:          repo,
		ProjectNumber: gh.ProjectNumber,
		Token:         token,
		State:         state,
		BaseURL:       strings.TrimSpace(e.Getenv("ABACUS_GITHUB_BASE_URL")),
	}
	prov, err := github.New(cfg)
	if err != nil {
		return nil, err
	}
	return &githubTaskModule{Provider: prov, source: "config.toml"}, nil
}

func buildGitHubTaskModule(slug, sourceLabel string, e Env) (*githubTaskModule, error) {
	owner, repo, err := github.ParseRepoSlug(slug)
	if err != nil {
		return nil, err
	}
	cfg := github.Config{
		Owner:   owner,
		Repo:    repo,
		Token:   githubToken(e),
		BaseURL: strings.TrimSpace(e.Getenv("ABACUS_GITHUB_BASE_URL")),
	}
	if rawProj := strings.TrimSpace(e.Getenv("ABACUS_GITHUB_PROJECT")); rawProj != "" {
		n, perr := strconv.Atoi(rawProj)
		if perr != nil || n <= 0 {
			return nil, fmt.Errorf("invalid ABACUS_GITHUB_PROJECT %q", rawProj)
		}
		cfg.ProjectNumber = n
	}
	prov, err := github.New(cfg)
	if err != nil {
		return nil, err
	}
	return &githubTaskModule{Provider: prov, source: sourceLabel}, nil
}

func githubToken(e Env) string {
	for _, k := range []string{"ABACUS_GITHUB_TOKEN", "GITHUB_TOKEN", "GH_TOKEN"} {
		if v := strings.TrimSpace(e.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// detectGitHubRemote walks upward from dir to locate a Git repository's config
// file (handling standard .git directories and worktree/submodule .git files)
// and parses a GitHub owner/repo slug from its remote URL without spawning git.
func detectGitHubRemote(dir string) (owner, repo string, ok bool) {
	cur, err := filepath.Abs(dir)
	if err != nil {
		return "", "", false
	}
	for {
		cfgPath := gitConfigPath(cur)
		if cfgPath != "" {
			if o, r, found := parseGitConfigGitHubRemote(cfgPath); found {
				return o, r, true
			}
			return "", "", false
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", "", false
		}
		cur = parent
	}
}

func gitConfigPath(dir string) string {
	dotGit := filepath.Join(dir, ".git")
	fi, err := os.Stat(dotGit)
	if err != nil {
		return ""
	}
	if fi.IsDir() {
		cfg := filepath.Join(dotGit, "config")
		if _, err := os.Stat(cfg); err == nil {
			return cfg
		}
		return ""
	}
	if !fi.Mode().IsRegular() {
		return ""
	}
	raw, err := readBounded(dotGit, 4096)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(raw))
	const prefix = "gitdir:"
	if len(line) < len(prefix) || !strings.EqualFold(line[:len(prefix)], prefix) {
		return ""
	}
	gitDir := strings.TrimSpace(line[len(prefix):])
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Clean(filepath.Join(dir, gitDir))
	}
	if cfg := filepath.Join(gitDir, "config"); fileExists(cfg) {
		return cfg
	}
	// Worktrees store shared config in the commondir referenced by <gitdir>/commondir.
	if commonRaw, err := readBounded(filepath.Join(gitDir, "commondir"), 4096); err == nil {
		commonDir := strings.TrimSpace(string(commonRaw))
		if commonDir != "" {
			if !filepath.IsAbs(commonDir) {
				commonDir = filepath.Clean(filepath.Join(gitDir, commonDir))
			}
			if cfg := filepath.Join(commonDir, "config"); fileExists(cfg) {
				return cfg
			}
		}
	}
	return ""
}

func parseGitConfigGitHubRemote(cfgPath string) (owner, repo string, ok bool) {
	data, err := readBounded(cfgPath, maxGitConfigBytes)
	if err != nil {
		return "", "", false
	}
	var (
		inRemote   bool
		isOrigin   bool
		firstOwner string
		firstRepo  string
	)
	rest := string(data)
	for {
		rawLine, after, hasNL := strings.Cut(rest, "\n")
		line := strings.TrimSpace(rawLine)
		if line != "" && line[0] != '#' && line[0] != ';' {
			if line[0] == '[' && line[len(line)-1] == ']' {
				sec := strings.TrimSpace(line[1 : len(line)-1])
				inRemote = len(sec) >= len("remote ") && strings.EqualFold(sec[:len("remote ")], "remote ")
				isOrigin = inRemote && strings.EqualFold(sec, `remote "origin"`)
			} else if inRemote {
				if k, v, hasEq := strings.Cut(line, "="); hasEq && strings.EqualFold(strings.TrimSpace(k), "url") {
					if o, r, perr := github.ParseRepoSlug(strings.TrimSpace(v)); perr == nil {
						if isOrigin {
							return o, r, true
						}
						if firstOwner == "" {
							firstOwner, firstRepo = o, r
						}
					}
				}
			}
		}
		if !hasNL {
			break
		}
		rest = after
	}
	if firstOwner != "" {
		return firstOwner, firstRepo, true
	}
	return "", "", false
}

func readBounded(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	capHint := 512
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 {
		if fi.Size() < maxBytes {
			capHint = int(fi.Size()) + 1
		} else {
			capHint = int(maxBytes)
		}
	}
	buf := make([]byte, 0, capHint)
	r := io.LimitReader(f, maxBytes)
	for {
		if len(buf) == cap(buf) {
			if int64(len(buf)) >= maxBytes {
				return buf, nil
			}
			nextCap := cap(buf) * 2
			if int64(nextCap) > maxBytes {
				nextCap = int(maxBytes)
			}
			grown := make([]byte, len(buf), nextCap)
			copy(grown, buf)
			buf = grown
		}
		n, err := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if err == io.EOF {
			return buf, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func fileExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}
