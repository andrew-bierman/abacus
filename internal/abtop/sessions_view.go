package abtop

import (
	"fmt"
	"io"
	"strings"

	"github.com/andrew-bierman/abacus/internal/rex"
)

// RenderSessionsText prints the Sessions view as plain, bounded text: three attention buckets
// (NEEDS YOU, WORKING, QUIET), the away note and delta, and any triage health warnings.
func RenderSessionsText(w io.Writer, rep SessionsReport) {
	if !rep.Available {
		fmt.Fprintln(w, "Sessions  unavailable  (rex-status triage)")
		fmt.Fprintf(w, "  %s\n", rep.Note)
		return
	}
	fmt.Fprintln(w, "Sessions  connected  (rex-status triage)")
	fmt.Fprintf(w, "  %d needs you, %d working, %d quiet\n", len(rep.NeedsYou), len(rep.Working), len(rep.Quiet))
	if note := rep.AwayNote; note != nil && note.Text != "" {
		if note.AwayFor != "" {
			fmt.Fprintf(w, "  While away (%s): %s\n", note.AwayFor, note.Text)
		} else {
			fmt.Fprintf(w, "  While away: %s\n", note.Text)
		}
	}
	if d := rep.Delta; d != nil && (len(d.Finished) > 0 || len(d.NeedsYou) > 0) {
		since := d.Since
		if since == "" {
			since = "the last view"
		}
		fmt.Fprintf(w, "  Away delta since %s:\n", since)
		for _, p := range d.Finished {
			fmt.Fprintf(w, "    finished  %s\n", deltaLine(p))
		}
		for _, p := range d.NeedsYou {
			fmt.Fprintf(w, "    needs you  %s\n", deltaLine(p))
		}
	}
	if h := rep.Health; h != nil {
		if h.BoardStarved || len(h.StarvedRepos) > 0 {
			if len(h.StarvedRepos) > 0 {
				fmt.Fprintf(w, "  Health: board starved (%s)\n", strings.Join(h.StarvedRepos, ", "))
			} else {
				fmt.Fprintln(w, "  Health: board starved")
			}
		}
		if h.PluginsUnhealthy || len(h.FailingPlugins) > 0 {
			if len(h.FailingPlugins) > 0 {
				fmt.Fprintf(w, "  Health: plugins unhealthy (%s)\n", strings.Join(h.FailingPlugins, ", "))
			} else {
				fmt.Fprintln(w, "  Health: plugins unhealthy")
			}
		}
	}
	renderBucket(w, "NEEDS YOU", rep.NeedsYou)
	renderBucket(w, "WORKING", rep.Working)
	renderBucket(w, "QUIET", rep.Quiet)
}

func renderBucket(w io.Writer, title string, panes []rex.TriagePane) {
	fmt.Fprintf(w, "\n%s (%d)\n", title, len(panes))
	if len(panes) == 0 {
		fmt.Fprintln(w, "  -")
		return
	}
	for _, p := range panes {
		fmt.Fprintf(w, "  %s\n", paneHeadline(p))
		if detail := paneDetail(p); detail != "" {
			fmt.Fprintf(w, "    %s\n", detail)
		}
		label := p.SessionLabel
		if label == "" {
			label = p.SessionID
		}
		if p.BlockLabel != "" {
			label += " / " + p.BlockLabel
		}
		if p.BlockID != "" {
			label += " [" + p.BlockID + "]"
		}
		fmt.Fprintf(w, "    %s\n", label)
	}
}

func paneHeadline(p rex.TriagePane) string {
	name := p.Harness
	if name == "" {
		name = "unknown"
	}
	if p.Title != "" {
		name += "  " + p.Title
	}
	tag := repoTag(p.Repo, p.Branch)
	if p.IsWorktree {
		tag += " (worktree)"
	}
	if tag != "" {
		name += "  " + tag
	}
	return name
}

// repoTag mirrors rex-status's format_repo_tag: the branch is shown only when it is not a
// default branch, so main work reads as just the repo name.
func repoTag(repo, branch string) string {
	switch {
	case repo != "" && branch != "" && branch != "main" && branch != "master" && branch != "develop":
		return repo + "@" + branch
	case repo != "":
		return repo
	case branch != "":
		return branch
	}
	return ""
}

func deltaLine(p rex.TriageDeltaPane) string {
	parts := make([]string, 0, 4)
	if p.Harness != "" {
		parts = append(parts, p.Harness)
	}
	if tag := repoTag(p.Repo, p.Branch); tag != "" {
		parts = append(parts, tag)
	}
	where := p.SessionID
	if p.BlockID != "" {
		where += " " + p.BlockID
	}
	if where != "" {
		parts = append(parts, where)
	}
	if p.Reason != "" {
		parts = append(parts, "("+p.Reason+")")
	}
	return strings.Join(parts, "  ")
}

func paneDetail(p rex.TriagePane) string {
	// Priority mirrors rex-status's text formatter: a reset time, then a choice prompt, then
	// background work while running, then the ask/reason/state.
	if p.ResetAt != "" {
		if p.Reason != "" {
			return fmt.Sprintf("%s (resets %s)", p.Reason, p.ResetAt)
		}
		return "resets " + p.ResetAt
	}
	if c := p.Choice; c != nil {
		opts := make([]string, 0, len(c.Options))
		for _, o := range c.Options {
			label := o.Label
			if label == "" {
				label = o.What
			}
			opts = append(opts, fmt.Sprintf("%d:%s", o.N, label))
		}
		if c.Question != "" && len(opts) > 0 {
			return c.Question + " [" + strings.Join(opts, ", ") + "]"
		}
		if c.Question != "" {
			return c.Question
		}
		if len(opts) > 0 {
			return "[" + strings.Join(opts, ", ") + "]"
		}
	}
	if p.Bucket == string(rex.BucketWorking) && len(p.BackgroundTasks) > 0 {
		return "background: " + strings.Join(p.BackgroundTasks, ", ")
	}
	for _, s := range []string{p.Ask, p.Reason, p.State} {
		if s != "" {
			return s
		}
	}
	return ""
}
