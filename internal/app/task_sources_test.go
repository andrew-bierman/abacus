package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

func TestBuildAutoDetectsLocalTasksWithoutBeadsOrExternalTools(t *testing.T) {
	e := env(t, nil)
	tasksFile := filepath.Join(e.Cwd, "tasks.json")
	payload := `[
		{"id":"LT-1","title":"Ship vanilla mode","status":"open","priority":1},
		{"id":"LT-2","title":"Wire docs","status":"open","priority":2,"depends_on":["LT-1"]}
	]`
	if err := os.WriteFile(tasksFile, []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := Build(cli.Options{}, e)
	entries := reg.Detect(context.Background())
	prov := core.ResolveProviders(entries)

	if prov.Tasks == nil || prov.Source == nil || prov.Reader == nil || prov.Fingerprint == nil {
		t.Fatalf("expected localtasks to wire Tasks/Source/Reader/Fingerprint: %+v", prov)
	}
	if prov.Guiders[core.DomainTasks] != nil {
		t.Errorf("localtasks must not attach a Beads setup guider: %+v", prov.Guiders[core.DomainTasks])
	}
	snap, err := prov.Source.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Issues) != 2 || snap.Issues[0].ID != "LT-1" {
		t.Fatalf("unexpected localtasks snapshot: %+v", snap.Issues)
	}
	if prov.Insights == nil {
		t.Fatal("expected in-process graph Insights to be wired for localtasks")
	}
	ins := core.ReadInsights(context.Background(), prov.Insights, prov.InsightsWhy)
	if ins.State != core.Connected || ins.Empty {
		t.Fatalf("expected connected non-empty insights over localtasks, got %+v", ins)
	}
}

func TestBuildAutoDetectsTicketsDirAndMarkdownTasks(t *testing.T) {
	t.Run("tk .tickets directory", func(t *testing.T) {
		e := env(t, nil)
		tkDir := filepath.Join(e.Cwd, ".tickets")
		if err := os.MkdirAll(tkDir, 0o755); err != nil {
			t.Fatal(err)
		}
		ticket := "---\nid: tk-42\ntitle: Investigate queue latency\nstatus: open\npriority: 1\n---\nDetails\n"
		if err := os.WriteFile(filepath.Join(tkDir, "tk-42.md"), []byte(ticket), 0o644); err != nil {
			t.Fatal(err)
		}
		prov := core.ResolveProviders(Build(cli.Options{}, e).Detect(context.Background()))
		snap, err := prov.Source.Snapshot(context.Background())
		if err != nil || len(snap.Issues) != 1 || snap.Issues[0].ID != "tk-42" {
			t.Fatalf("tk snapshot = (%+v, %v), want tk-42", snap.Issues, err)
		}
	})

	t.Run("TASKS.md checklist", func(t *testing.T) {
		e := env(t, nil)
		md := "# Tasks\n- [ ] Build host bridge\n- [x] Ship schemas\n"
		if err := os.WriteFile(filepath.Join(e.Cwd, "TASKS.md"), []byte(md), 0o644); err != nil {
			t.Fatal(err)
		}
		prov := core.ResolveProviders(Build(cli.Options{}, e).Detect(context.Background()))
		snap, err := prov.Source.Snapshot(context.Background())
		if err != nil || len(snap.Issues) != 2 {
			t.Fatalf("markdown snapshot = (%+v, %v), want 2 tasks", snap.Issues, err)
		}
	})
}

func TestBeadsTrackerTakesPrecedenceOverLocalTasksAndGitRemote(t *testing.T) {
	e := env(t, nil)
	// Create a real .beads tracker (.beads/metadata.json), tasks.json, AND .git/config in Cwd.
	if err := os.MkdirAll(filepath.Join(e.Cwd, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.Cwd, ".beads", "metadata.json"), []byte(`{"version":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.Cwd, "tasks.json"), []byte(`[{"id":"LT-1","title":"Local"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(e.Cwd, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.Cwd, ".git", "config"), []byte("[remote \"origin\"]\n\turl = git@github.com:octocat/hello-world.git\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries := Build(cli.Options{}, e).Detect(context.Background())
	for _, en := range entries {
		if en.Module.ID() == "localtasks" || en.Module.ID() == "github" {
			t.Errorf("expected .beads to take precedence, but %s was registered", en.Module.ID())
		}
	}
}

func TestBuildExplicitRepoAndGitRemoteFallbackServeGitHubIssues(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/octocat/hello-world/issues" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte(`[
			{"number":7,"title":"Fix sandbox mode","state":"open","labels":[{"name":"P1"}],"created_at":"2026-12-28T10:00:00Z","updated_at":"2026-12-28T12:00:00Z"}
		]`))
	}))
	defer srv.Close()

	t.Run("explicit --repo overrides .beads and localtasks", func(t *testing.T) {
		e := env(t, map[string]string{"ABACUS_GITHUB_BASE_URL": srv.URL})
		if err := os.MkdirAll(filepath.Join(e.Cwd, ".beads"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(e.Cwd, ".beads", "metadata.json"), []byte(`{"version":1}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(e.Cwd, "tasks.json"), []byte(`[{"id":"LT-1","title":"Local"}]`), 0o644); err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		code := cli.Run([]string{"tasks", "list", "--repo", "octocat/hello-world", "--json"}, cli.Deps{
			Out: &out, Err: &errOut,
			Build: func(o cli.Options) *core.Registry { return Build(o, e) },
		})
		if code != core.ExitOK {
			t.Fatalf("tasks list --repo exit %d: stderr=%q stdout=%q", code, errOut.String(), out.String())
		}
		var rep core.TaskListReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal: %v\n%s", err, out.String())
		}
		if len(rep.Rows) != 1 || rep.Rows[0].ID != "#7" || !strings.Contains(rep.Rows[0].Title, "Fix sandbox mode") {
			t.Fatalf("unexpected GitHub rows: %+v", rep.Rows)
		}
	})

	t.Run("git remote fallback in repo without .beads or localtasks", func(t *testing.T) {
		e := env(t, map[string]string{"ABACUS_GITHUB_BASE_URL": srv.URL})
		if err := os.MkdirAll(filepath.Join(e.Cwd, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		cfg := "[remote \"origin\"]\n\turl = https://github.com/octocat/hello-world.git\n"
		if err := os.WriteFile(filepath.Join(e.Cwd, ".git", "config"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		prov := core.ResolveProviders(Build(cli.Options{}, e).Detect(context.Background()))
		if prov.Source == nil {
			t.Fatal("expected git remote fallback to wire GitHub TaskSource")
		}
		snap, err := prov.Source.Snapshot(context.Background())
		if err != nil || len(snap.Issues) != 1 || snap.Issues[0].ID != "#7" {
			t.Fatalf("github remote fallback snapshot = (%+v, %v), want #7", snap.Issues, err)
		}

		// Opt-out disables automatic git remote fallback.
		eOptOut := env(t, map[string]string{"ABACUS_GITHUB_BASE_URL": srv.URL, "ABACUS_NO_GITHUB_AUTODETECT": "1"})
		eOptOut.Cwd = e.Cwd
		for _, en := range Build(cli.Options{}, eOptOut).Detect(context.Background()) {
			if en.Module.ID() == "github" {
				t.Error("ABACUS_NO_GITHUB_AUTODETECT=1 must disable git remote fallback")
			}
		}
	})

	t.Run("worktree .git file with commondir resolves origin remote", func(t *testing.T) {
		root := t.TempDir()
		common := filepath.Join(root, "repo.git")
		wtGitDir := filepath.Join(common, "worktrees", "wt1")
		wtDir := filepath.Join(root, "wt1")
		if err := os.MkdirAll(wtGitDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(wtDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(common, "config"), []byte("[remote \"origin\"]\n\turl = git@github.com:octocat/hello-world.git\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wtGitDir, "commondir"), []byte("../..\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+wtGitDir+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		owner, repo, ok := detectGitHubRemote(wtDir)
		if !ok || owner != "octocat" || repo != "hello-world" {
			t.Fatalf("detectGitHubRemote(worktree) = (%q, %q, %v), want octocat/hello-world", owner, repo, ok)
		}
	})
}
