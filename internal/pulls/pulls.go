// Package pulls reads and merges GitHub pull requests through the `gh` command, which holds the
// user's sign-in. Reads are cached: a screen that redraws every few seconds asks GitHub every few
// minutes.
package pulls

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// every is how long an answer from GitHub is kept.
const every = 5 * time.Minute

// Client reads one signed-in user's pull requests.
type Client struct {
	Runner core.Runner
	Audit  core.Audit
	Now    func() time.Time

	mu     sync.Mutex
	day    string
	at     time.Time
	merged []core.MergedPull
	total  int
	err    error
	states map[string]stateRead
}

type stateRead struct {
	at time.Time
	st core.PullState
}

// New is a client that runs gh.
func New(audit core.Audit) *Client {
	return &Client{Runner: core.ExecRunner{Timeout: 20 * time.Second}, Audit: audit, Now: time.Now}
}

// api calls one REST path and decodes its answer. On a failure gh prints GitHub's own message as JSON.
func (c *Client) api(ctx context.Context, out any, args ...string) error {
	b, exit, err := c.Runner.Run(ctx, "gh", append([]string{"api"}, args...)...)
	if err != nil {
		return fmt.Errorf("gh could not ask GitHub: %w", err)
	}
	if exit != 0 {
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(b, &e) == nil && e.Message != "" {
			return errors.New("GitHub: " + core.Sanitize(e.Message))
		}
		return errors.New("gh could not ask GitHub: check `gh auth status`")
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return errors.New("GitHub sent an answer abacus cannot read")
	}
	return nil
}

type found struct {
	Total int `json:"total_count"`
	Items []struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Repo   string `json:"repository_url"`
		User   struct {
			Type string `json:"type"`
		} `json:"user"`
		Pull struct {
			MergedAt time.Time `json:"merged_at"`
		} `json:"pull_request"`
	} `json:"items"`
}

func (c *Client) search(ctx context.Context, q string) (found, error) {
	var f found
	err := c.api(ctx, &f, "search/issues?per_page=100&q="+url.QueryEscape(q))
	return f, err
}

// MergedToday is every pull request merged since local midnight in the user's own repositories,
// without the dependency bots' own, and how many there are. The factory's are marked.
func (c *Client) MergedToday(ctx context.Context) ([]core.MergedPull, int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.Now().Local()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	day := midnight.Format(time.DateOnly)
	if c.day == day && now.Sub(c.at) < every {
		return c.merged, c.total, c.err
	}
	q := "is:pr is:merged user:@me -author:app/dependabot -author:app/renovate merged:>=" + midnight.UTC().Format("2006-01-02T15:04:05Z")
	all, err := c.search(ctx, q)
	if err != nil {
		if c.day != day { // yesterday's list is not today's
			c.merged, c.total = nil, 0
		}
		c.day, c.at, c.err = day, now, err
		return c.merged, c.total, err
	}
	factory := map[string]bool{}
	mark, markErr := c.search(ctx, q+" head:factory/")
	for _, it := range mark.Items {
		factory[fmt.Sprint(it.Repo, it.Number)] = true
	}
	out := make([]core.MergedPull, 0, len(all.Items))
	for _, it := range all.Items {
		owner, repo, ok := slug(it.Repo)
		if !ok || it.User.Type == "Bot" {
			all.Total--
			continue
		}
		out = append(out, core.MergedPull{PullRef: core.PullRef{Owner: owner, Repo: repo, Number: it.Number}, Title: core.PlainTitle(it.Title), At: it.Pull.MergedAt, Factory: factory[fmt.Sprint(it.Repo, it.Number)]})
	}
	c.day, c.at, c.merged, c.total, c.err = day, now, out, all.Total, nil
	if markErr != nil {
		c.err = errors.New("the factory's own are not marked: " + markErr.Error())
	}
	return c.merged, c.total, c.err
}

func slug(api string) (owner, repo string, ok bool) {
	_, rest, ok := strings.Cut(api, "/repos/")
	if !ok {
		return "", "", false
	}
	return strings.Cut(rest, "/")
}

type pull struct {
	Title  string `json:"title"`
	State  string `json:"state"`
	Merged bool   `json:"merged"`
	Draft  bool   `json:"draft"`
	Head   struct {
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

func (c *Client) pull(ctx context.Context, p core.PullRef) (pull, error) {
	var r pull
	err := c.api(ctx, &r, fmt.Sprintf("repos/%s/pulls/%d", p.Slug(), p.Number))
	return r, err
}

// States is what GitHub says about each pull request; one that cannot be read is left out.
func (c *Client) States(ctx context.Context, refs []core.PullRef) map[string]core.PullState {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]core.PullState{}
	for _, p := range refs {
		r, ok := c.states[p.URL()]
		if !ok || c.Now().Sub(r.at) >= every {
			got, err := c.pull(ctx, p)
			if err != nil {
				continue
			}
			r = stateRead{at: c.Now(), st: core.PullState{Merged: got.Merged, Closed: got.State == "closed", Head: got.Head.SHA}}
			if c.states == nil {
				c.states = map[string]stateRead{}
			}
			c.states[p.URL()] = r
		}
		out[p.URL()] = r.st
	}
	return out
}

// MergePlan is a merge that has been checked and not done. Lines says exactly what it does.
type MergePlan struct {
	Pull   core.PullRef // SHA is the full commit that will be merged
	Method string
	Lines  []string
}

// Argv is the command the plan runs.
func (p MergePlan) Argv() []string {
	return []string{"gh", "api", "-X", "PUT", fmt.Sprintf("repos/%s/pulls/%d/merge", p.Pull.Slug(), p.Pull.Number), "-f", "sha=" + p.Pull.SHA, "-f", "merge_method=" + p.Method}
}

// deployers are the GitHub apps whose check on the main branch is a production deploy.
var deployers = map[string]string{"cloudflare-workers-and-pages": "Cloudflare", "vercel": "Vercel", "netlify": "Netlify", "render": "Render", "railway-app": "Railway"}

// PlanMerge checks that the approved commit is still what would be merged, and says what merging does.
func (c *Client) PlanMerge(ctx context.Context, p core.PullRef) (MergePlan, error) {
	got, err := c.pull(ctx, p)
	switch {
	case err != nil:
		return MergePlan{}, err
	case got.Merged:
		return MergePlan{}, errors.New("it is already merged")
	case got.State != "open":
		return MergePlan{}, errors.New("it is closed")
	case got.Draft:
		return MergePlan{}, errors.New("it is a draft")
	case p.SHA == "" || !strings.HasPrefix(got.Head.SHA, p.SHA):
		return MergePlan{}, errors.New("it has changed since it was approved, so it needs another review")
	}
	// The pull request's own copy of the repository leaves out which merges are allowed.
	var repo struct {
		Squash bool `json:"allow_squash_merge"`
		Merge  bool `json:"allow_merge_commit"`
	}
	if err := c.api(ctx, &repo, "repos/"+p.Slug()); err != nil {
		return MergePlan{}, err
	}
	plan := MergePlan{Pull: p, Method: "rebase"}
	plan.Pull.SHA = got.Head.SHA
	how := "Rebase and merge"
	switch {
	case repo.Squash:
		plan.Method, how = "squash", "Squash and merge"
	case repo.Merge:
		plan.Method, how = "merge", "Merge"
	}
	plan.Lines = []string{
		fmt.Sprintf("%s #%d in %s", how, p.Number, p.Slug()),
		core.Sanitize(got.Title),
		fmt.Sprintf("into %s, at the approved commit %s", core.Sanitize(got.Base.Ref), got.Head.SHA[:min(len(got.Head.SHA), 10)]),
		c.deploys(ctx, p, got.Base.Ref),
	}
	return plan, nil
}

// deploys says whether merging into branch deploys. It reads several commits: a deploy that watches
// some folders only leaves no check on a commit that touched others.
func (c *Client) deploys(ctx context.Context, p core.PullRef, branch string) string {
	const unknown = "Could not check whether this deploys to production"
	var commits []struct {
		SHA string `json:"sha"`
	}
	if err := c.api(ctx, &commits, fmt.Sprintf("repos/%s/commits?sha=%s&per_page=10", p.Slug(), url.QueryEscape(branch))); err != nil || len(commits) == 0 {
		return unknown
	}
	failed := false
	for _, commit := range commits {
		var r struct {
			Runs []struct {
				Name string `json:"name"`
				App  struct {
					Slug string `json:"slug"`
				} `json:"app"`
			} `json:"check_runs"`
		}
		if err := c.api(ctx, &r, fmt.Sprintf("repos/%s/commits/%s/check-runs?per_page=100", p.Slug(), url.PathEscape(commit.SHA))); err != nil {
			failed = true
			continue
		}
		for _, x := range r.Runs {
			if by := deployers[x.App.Slug]; by != "" {
				return fmt.Sprintf("This deploys to production (%s: %s)", by, core.Sanitize(x.Name))
			}
		}
	}
	if failed {
		return unknown
	}
	return fmt.Sprintf("No deploy seen on the last %d commits of %s. It may still deploy another way", len(commits), core.Sanitize(branch))
}

// Merge does what the plan says. GitHub refuses it when the pull request has another commit by then.
func (c *Client) Merge(ctx context.Context, plan MergePlan) error {
	argv := plan.Argv()
	record := func(phase string, err error) error {
		e := core.AuditEntry{Time: c.Now().UTC(), Domain: "pulls", Verb: "merge", Phase: phase, Argv: argv}
		if err != nil {
			e.Error = core.Sanitize(err.Error())
		}
		return c.Audit.Record(e)
	}
	if err := record("attempt", nil); err != nil {
		return fmt.Errorf("nothing was merged: the audit log could not be written: %w", err)
	}
	var r struct {
		Merged bool `json:"merged"`
	}
	err := c.api(ctx, &r, argv[2:]...)
	if err == nil && !r.Merged {
		err = errors.New("GitHub did not merge it")
	}
	if errors.Is(err, core.ErrTimedOut) || errors.Is(err, core.ErrCanceled) {
		_ = record("unknown", err)
		return errors.New("GitHub did not answer in time: look at the pull request before trying again")
	}
	if err != nil {
		_ = record("error", err)
		if strings.Contains(err.Error(), "Head branch was modified") {
			return errors.New("nothing was merged: the pull request has changed since it was approved, so it needs another review")
		}
		return err
	}
	c.mu.Lock()
	c.day, c.states = "", nil // read both again
	c.mu.Unlock()
	return record("ok", nil)
}
