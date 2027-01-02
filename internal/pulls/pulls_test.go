package pulls

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/testhome"
)

func TestMain(m *testing.M) { os.Exit(testhome.Isolate(m)) }

const head = "0123456789abcdef0123456789abcdef01234567"

// hub answers gh by the first matching piece of its arguments, and counts.
type hub struct {
	answers map[string]string
	calls   []string
	exit    int
	err     error
}

func (h *hub) Run(_ context.Context, name string, args ...string) ([]byte, int, error) {
	call := name + " " + strings.Join(args, " ")
	h.calls = append(h.calls, call)
	if h.err != nil {
		return nil, -1, h.err
	}
	best := ""
	for k := range h.answers {
		if strings.Contains(call, k) && len(k) > len(best) {
			best = k
		}
	}
	if best == "" {
		return []byte(`{"message":"Not Found"}`), 1, nil
	}
	return []byte(h.answers[best]), h.exit, nil
}

type log struct{ entries []core.AuditEntry }

func (l *log) Record(e core.AuditEntry) error { l.entries = append(l.entries, e); return nil }

func item(repo string, n int, title, kind string) string {
	return fmt.Sprintf(`{"number":%d,"title":%q,"repository_url":"https://api.github.com/repos/demo/%s","user":{"type":%q},"pull_request":{"merged_at":"2026-05-04T10:00:00Z"}}`, n, title, repo, kind)
}

func client(h *hub, l *log, now *time.Time) *Client {
	return &Client{Runner: h, Audit: l, Now: func() time.Time { return *now }}
}

func TestMergedTodayLeavesBotsOutMarksTheFactoryAndIsCached(t *testing.T) {
	h := &hub{answers: map[string]string{
		"search/issues":     `{"total_count":3,"items":[` + item("shop", 1, "🐛 Fix the basket", "User") + "," + item("shop", 2, "Bump x", "Bot") + "," + item("api", 3, "Add limits", "User") + `]}`,
		"head%3Afactory%2F": `{"total_count":1,"items":[` + item("api", 3, "Add limits", "User") + `]}`,
	}}
	now := time.Date(2026, 5, 4, 15, 0, 0, 0, time.Local)
	c := client(h, &log{}, &now)
	got, total, err := c.MergedToday(context.Background())
	if err != nil || total != 2 || len(got) != 2 {
		t.Fatalf("got %+v, %d, %v", got, total, err)
	}
	if got[0].Title != "Fix the basket" || got[0].Factory || !got[1].Factory || got[1].Slug() != "demo/api" {
		t.Errorf("got %+v", got)
	}
	if !strings.Contains(h.calls[0], "-author%3Aapp%2Fdependabot") || !strings.Contains(h.calls[0], "user%3A%40me") {
		t.Errorf("query = %s", h.calls[0])
	}
	now = now.Add(4 * time.Minute)
	_, _, _ = c.MergedToday(context.Background())
	if len(h.calls) != 2 {
		t.Errorf("%d calls within five minutes, want 2", len(h.calls))
	}
	now = now.Add(2 * time.Minute)
	h.answers = map[string]string{"search/issues": `{"message":"API rate limit exceeded"}`}
	h.exit = 1
	got, _, err = c.MergedToday(context.Background())
	if err == nil || !strings.Contains(err.Error(), "rate limit") || len(got) != 2 {
		t.Errorf("a failed read must say so and keep the list: %+v, %v", got, err)
	}
	now = now.Add(24 * time.Hour)
	if got, total, _ = c.MergedToday(context.Background()); len(got) != 0 || total != 0 {
		t.Errorf("yesterday's merges are shown as today's: %+v", got)
	}
}

func pullJSON(sha, state string, merged bool) string {
	return fmt.Sprintf(`{"title":"Add limits","state":%q,"merged":%v,"head":{"sha":%q},"base":{"ref":"main","repo":{"allow_squash_merge":null}}}`, state, merged, sha)
}

func TestPlanMergeRefusesAnythingButTheApprovedCommit(t *testing.T) {
	ref := core.PullRef{Owner: "demo", Repo: "api", Number: 3, SHA: head[:10]}
	now := time.Now()
	for name, body := range map[string]string{
		"has changed":    pullJSON("ffff"+head[4:], "open", false),
		"already merged": pullJSON(head, "closed", true),
		"is closed":      pullJSON(head, "closed", false),
		"Not Found":      "",
	} {
		h := &hub{answers: map[string]string{}}
		if body != "" {
			h.answers["repos/demo/api/pulls/3"] = body
		}
		if _, err := client(h, &log{}, &now).PlanMerge(context.Background(), ref); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
	noSHA := ref
	noSHA.SHA = ""
	h := &hub{answers: map[string]string{"repos/demo/api/pulls/3": pullJSON(head, "open", false)}}
	if _, err := client(h, &log{}, &now).PlanMerge(context.Background(), noSHA); err == nil {
		t.Error("a merge without an approved commit was planned")
	}
}

func TestMergeSaysItDeploysAndSendsOnlyTheApprovedCommit(t *testing.T) {
	now, l := time.Now(), &log{}
	h := &hub{answers: map[string]string{
		"repos/demo/api/pulls/3":       pullJSON(head, "open", false),
		"repos/demo/api/pulls/3/merge": `{"merged":true}`,
		"repos/demo/api":               `{"allow_squash_merge":true,"allow_merge_commit":true}`,
		"commits?sha=main":             `[{"sha":"aaa"},{"sha":"bbb"}]`, // the newest did not touch what deploys
		"commits/aaa/check-runs":       `{"check_runs":[{"name":"test","app":{"slug":"github-actions"}}]}`,
		"commits/bbb/check-runs":       `{"check_runs":[{"name":"test","app":{"slug":"github-actions"}},{"name":"Workers Builds: api","app":{"slug":"cloudflare-workers-and-pages"}}]}`,
	}}
	c := client(h, l, &now)
	plan, err := c.PlanMerge(context.Background(), core.PullRef{Owner: "demo", Repo: "api", Number: 3, SHA: head[:10]})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(plan.Lines, "\n")
	for _, want := range []string{"#3 in demo/api", "Add limits", head[:10], "deploys to production"} {
		if !strings.Contains(text, want) {
			t.Errorf("plan does not say %q:\n%s", want, text)
		}
	}
	for _, call := range h.calls {
		if strings.Contains(call, "PUT") {
			t.Fatalf("planning wrote: %s", call)
		}
	}
	if err := c.Merge(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	if last := h.calls[len(h.calls)-1]; !strings.Contains(last, "-X PUT repos/demo/api/pulls/3/merge") || !strings.Contains(last, "sha="+head) || !strings.Contains(last, "merge_method=squash") {
		t.Errorf("merge call = %s", last)
	}
	if len(l.entries) != 2 || l.entries[0].Phase != "attempt" || l.entries[1].Phase != "ok" {
		t.Errorf("audit = %+v", l.entries)
	}
	h.err = core.ErrTimedOut
	if err := c.Merge(context.Background(), plan); err == nil || !strings.Contains(err.Error(), "look at the pull request") {
		t.Errorf("a timeout must not read as not merged: %v", err)
	}
	if last := l.entries[len(l.entries)-1]; last.Phase != "unknown" {
		t.Errorf("audit after a timeout = %+v", last)
	}
}

// A commit pushed after the confirmation was shown and before the yes: GitHub holds the approved commit
// against the head and refuses.
func TestMergeRefusedByGitHubWhenTheHeadMovedAfterTheConfirmation(t *testing.T) {
	now, l := time.Now(), &log{}
	h := &hub{answers: map[string]string{"repos/demo/api/pulls/3": pullJSON(head, "open", false), "repos/demo/api": `{}`}}
	c := client(h, l, &now)
	plan, err := c.PlanMerge(context.Background(), core.PullRef{Owner: "demo", Repo: "api", Number: 3, SHA: head})
	if err != nil {
		t.Fatal(err)
	}
	h.answers["repos/demo/api/pulls/3/merge"], h.exit = `{"message":"Head branch was modified. Review and try the merge again.","status":"409"}`, 1
	err = c.Merge(context.Background(), plan)
	if err == nil || !strings.Contains(err.Error(), "nothing was merged") || !strings.Contains(err.Error(), "changed since it was approved") {
		t.Errorf("err = %v", err)
	}
	if last := h.calls[len(h.calls)-1]; !strings.Contains(last, "sha="+head) {
		t.Errorf("GitHub was not told which commit: %s", last)
	}
	if last := l.entries[len(l.entries)-1]; last.Phase != "error" {
		t.Errorf("audit = %+v", last)
	}
}

func TestPlanMergeDoesNotClaimADeployItCouldNotCheck(t *testing.T) {
	now := time.Now()
	for want, more := range map[string]map[string]string{
		"Could not check":              {"commits?sha=main": `{"message":"Not Found"}`},
		"Could not check whether":      {"commits?sha=main": `[{"sha":"aaa"}]`, "commits/aaa/check-runs": "nonsense"},
		"may still deploy another way": {"commits?sha=main": `[{"sha":"aaa"}]`, "commits/aaa/check-runs": `{"check_runs":[]}`},
	} {
		h := &hub{answers: map[string]string{"repos/demo/api": `{}`, "repos/demo/api/pulls/3": pullJSON(head, "open", false)}}
		for k, v := range more {
			h.answers[k] = v
		}
		plan, err := client(h, &log{}, &now).PlanMerge(context.Background(), core.PullRef{Owner: "demo", Repo: "api", Number: 3, SHA: head})
		if err != nil || !strings.Contains(strings.Join(plan.Lines, "\n"), want) {
			t.Errorf("want %q: %+v, %v", want, plan.Lines, err)
		}
	}
}
