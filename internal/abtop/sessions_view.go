package abtop

import (
	"io"
	"strconv"
	"sync"

	"github.com/andrew-bierman/abacus/internal/rex"
)

const maxPooledRenderBuf = 64 << 10 // 64 KiB cap so outlier reports do not pin heap memory

var renderBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 1024)
		return &b
	},
}

// RenderSessionsText prints the Sessions view as plain, bounded text: three attention buckets
// (NEEDS YOU, WORKING, QUIET), the away note and delta, and any triage health warnings.
// Output is assembled into a pooled buffer and flushed in a single Write call to minimize
// heap allocations and syscalls.
func RenderSessionsText(w io.Writer, rep SessionsReport) {
	if w == nil {
		return
	}
	bp := renderBufPool.Get().(*[]byte)
	buf := (*bp)[:0]
	if cap(buf) < sessionsTextCap(rep) {
		buf = make([]byte, 0, sessionsTextCap(rep))
	}
	buf = appendSessionsText(buf, rep)
	_, _ = w.Write(buf)
	if cap(buf) <= maxPooledRenderBuf {
		*bp = buf[:0]
		renderBufPool.Put(bp)
	}
}

// sessionsTextCap estimates the rendered size so a large report does not regrow
// the pooled buffer repeatedly. It is an upper bound only: fixed chrome plus a
// per-pane allowance for headline, detail, and session lines.
func sessionsTextCap(rep SessionsReport) int {
	capBytes := 1024
	if !rep.Available {
		return capBytes
	}
	for _, panes := range [][]rex.TriagePane{rep.NeedsYou, rep.Working, rep.Quiet} {
		capBytes += 256 * len(panes)
	}
	if rep.Delta != nil {
		capBytes += 128 * (len(rep.Delta.Finished) + len(rep.Delta.NeedsYou))
	}
	if rep.AwayNote != nil || rep.Health != nil {
		capBytes += 256
	}
	return capBytes
}

func appendSessionsText(buf []byte, rep SessionsReport) []byte {
	if !rep.Available {
		buf = append(buf, "Sessions  unavailable  (rex-status triage)\n  "...)
		buf = append(buf, rep.Note...)
		return append(buf, '\n')
	}
	buf = append(buf, "Sessions  connected  (rex-status triage)\n  "...)
	buf = strconv.AppendInt(buf, int64(len(rep.NeedsYou)), 10)
	buf = append(buf, " needs you, "...)
	buf = strconv.AppendInt(buf, int64(len(rep.Working)), 10)
	buf = append(buf, " working, "...)
	buf = strconv.AppendInt(buf, int64(len(rep.Quiet)), 10)
	buf = append(buf, " quiet\n"...)

	if note := rep.AwayNote; note != nil && note.Text != "" {
		if note.AwayFor != "" {
			buf = append(buf, "  While away ("...)
			buf = append(buf, note.AwayFor...)
			buf = append(buf, "): "...)
			buf = append(buf, note.Text...)
			buf = append(buf, '\n')
		} else {
			buf = append(buf, "  While away: "...)
			buf = append(buf, note.Text...)
			buf = append(buf, '\n')
		}
	}
	if d := rep.Delta; d != nil && (len(d.Finished) > 0 || len(d.NeedsYou) > 0) {
		since := d.Since
		if since == "" {
			since = "the last view"
		}
		buf = append(buf, "  Away delta since "...)
		buf = append(buf, since...)
		buf = append(buf, ":\n"...)
		for _, p := range d.Finished {
			buf = append(buf, "    finished  "...)
			buf = appendDeltaLine(buf, p)
			buf = append(buf, '\n')
		}
		for _, p := range d.NeedsYou {
			buf = append(buf, "    needs you  "...)
			buf = appendDeltaLine(buf, p)
			buf = append(buf, '\n')
		}
	}
	if h := rep.Health; h != nil {
		if h.BoardStarved || len(h.StarvedRepos) > 0 {
			if len(h.StarvedRepos) > 0 {
				buf = append(buf, "  Health: board starved ("...)
				buf = appendJoined(buf, h.StarvedRepos, ", ")
				buf = append(buf, ")\n"...)
			} else {
				buf = append(buf, "  Health: board starved\n"...)
			}
		}
		if h.PluginsUnhealthy || len(h.FailingPlugins) > 0 {
			if len(h.FailingPlugins) > 0 {
				buf = append(buf, "  Health: plugins unhealthy ("...)
				buf = appendJoined(buf, h.FailingPlugins, ", ")
				buf = append(buf, ")\n"...)
			} else {
				buf = append(buf, "  Health: plugins unhealthy\n"...)
			}
		}
	}
	buf = appendBucket(buf, "NEEDS YOU", rep.NeedsYou)
	buf = appendBucket(buf, "WORKING", rep.Working)
	buf = appendBucket(buf, "QUIET", rep.Quiet)
	return buf
}

func appendBucket(buf []byte, title string, panes []rex.TriagePane) []byte {
	buf = append(buf, '\n')
	buf = append(buf, title...)
	buf = append(buf, " ("...)
	buf = strconv.AppendInt(buf, int64(len(panes)), 10)
	buf = append(buf, ")\n"...)
	if len(panes) == 0 {
		return append(buf, "  -\n"...)
	}
	for _, p := range panes {
		buf = append(buf, "  "...)
		buf = appendPaneHeadline(buf, p)
		buf = append(buf, '\n')

		detailLineStart := len(buf)
		buf = append(buf, "    "...)
		detailStart := len(buf)
		buf = appendPaneDetail(buf, p)
		if len(buf) > detailStart {
			buf = append(buf, '\n')
		} else {
			buf = buf[:detailLineStart]
		}

		buf = append(buf, "    "...)
		if p.SessionLabel != "" {
			buf = append(buf, p.SessionLabel...)
		} else {
			buf = append(buf, p.SessionID...)
		}
		if p.BlockLabel != "" {
			buf = append(buf, " / "...)
			buf = append(buf, p.BlockLabel...)
		}
		if p.BlockID != "" {
			buf = append(buf, " ["...)
			buf = append(buf, p.BlockID...)
			buf = append(buf, ']')
		}
		buf = append(buf, '\n')
	}
	return buf
}

func paneHeadline(p rex.TriagePane) string {
	return string(appendPaneHeadline(make([]byte, 0, 64), p))
}

func appendPaneHeadline(buf []byte, p rex.TriagePane) []byte {
	if p.Harness != "" {
		buf = append(buf, p.Harness...)
	} else {
		buf = append(buf, "unknown"...)
	}
	if p.Title != "" {
		buf = append(buf, "  "...)
		buf = append(buf, p.Title...)
	}
	if p.Repo != "" || p.Branch != "" || p.IsWorktree {
		buf = append(buf, "  "...)
		buf = appendRepoTag(buf, p.Repo, p.Branch)
		if p.IsWorktree {
			buf = append(buf, " (worktree)"...)
		}
	}
	return buf
}

// repoTag mirrors rex-status's format_repo_tag: the branch is shown only when it is not a
// default branch, so main work reads as just the repo name.
func repoTag(repo, branch string) string {
	return string(appendRepoTag(make([]byte, 0, len(repo)+len(branch)+1), repo, branch))
}

func appendRepoTag(buf []byte, repo, branch string) []byte {
	switch {
	case repo != "" && branch != "" && branch != "main" && branch != "master" && branch != "develop":
		buf = append(buf, repo...)
		buf = append(buf, '@')
		return append(buf, branch...)
	case repo != "":
		return append(buf, repo...)
	case branch != "":
		return append(buf, branch...)
	}
	return buf
}

func deltaLine(p rex.TriageDeltaPane) string {
	capBytes := len(p.Harness) + len(p.Repo) + len(p.Branch) + len(p.SessionID) + len(p.BlockID) + len(p.Reason) + 16
	return string(appendDeltaLine(make([]byte, 0, capBytes), p))
}

func appendDeltaLine(buf []byte, p rex.TriageDeltaPane) []byte {
	wrote := false
	if p.Harness != "" {
		buf = append(buf, p.Harness...)
		wrote = true
	}
	if p.Repo != "" || p.Branch != "" {
		if wrote {
			buf = append(buf, "  "...)
		}
		buf = appendRepoTag(buf, p.Repo, p.Branch)
		wrote = true
	}
	if p.SessionID != "" || p.BlockID != "" {
		if wrote {
			buf = append(buf, "  "...)
		}
		buf = append(buf, p.SessionID...)
		if p.BlockID != "" {
			buf = append(buf, ' ')
			buf = append(buf, p.BlockID...)
		}
		wrote = true
	}
	if p.Reason != "" {
		if wrote {
			buf = append(buf, "  "...)
		}
		buf = append(buf, '(')
		buf = append(buf, p.Reason...)
		buf = append(buf, ')')
	}
	return buf
}

func paneDetail(p rex.TriagePane) string {
	return string(appendPaneDetail(make([]byte, 0, paneDetailCap(p)), p))
}

// paneDetailCap sizes the detail buffer for the branch appendPaneDetail will
// take: a choice prompt, the joined background tasks, or a single field.
func paneDetailCap(p rex.TriagePane) int {
	if p.ResetAt != "" {
		return len(p.ResetAt) + len(p.Reason) + 16
	}
	if c := p.Choice; c != nil && (c.Question != "" || len(c.Options) > 0) {
		n := len(c.Question) + 2
		for _, o := range c.Options {
			n += len(o.Label) + len(o.What) + 8 // number, colon, separator
		}
		return n
	}
	if p.Bucket == string(rex.BucketWorking) && len(p.BackgroundTasks) > 0 {
		n := len("background: ")
		for _, task := range p.BackgroundTasks {
			n += len(task) + 2 // separator
		}
		return n
	}
	return max(len(p.Ask), len(p.Reason), len(p.State)) + 1
}

func appendPaneDetail(buf []byte, p rex.TriagePane) []byte {
	// Priority mirrors rex-status's text formatter: a reset time, then a choice prompt, then
	// background work while running, then the ask/reason/state.
	if p.ResetAt != "" {
		if p.Reason != "" {
			buf = append(buf, p.Reason...)
			buf = append(buf, " (resets "...)
			buf = append(buf, p.ResetAt...)
			return append(buf, ')')
		}
		buf = append(buf, "resets "...)
		return append(buf, p.ResetAt...)
	}
	if c := p.Choice; c != nil && (c.Question != "" || len(c.Options) > 0) {
		if c.Question != "" {
			buf = append(buf, c.Question...)
			if len(c.Options) > 0 {
				buf = append(buf, ' ')
			}
		}
		if len(c.Options) > 0 {
			buf = append(buf, '[')
			for i, o := range c.Options {
				if i > 0 {
					buf = append(buf, ", "...)
				}
				buf = strconv.AppendInt(buf, int64(o.N), 10)
				buf = append(buf, ':')
				if o.Label != "" {
					buf = append(buf, o.Label...)
				} else {
					buf = append(buf, o.What...)
				}
			}
			buf = append(buf, ']')
		}
		return buf
	}
	if p.Bucket == string(rex.BucketWorking) && len(p.BackgroundTasks) > 0 {
		buf = append(buf, "background: "...)
		return appendJoined(buf, p.BackgroundTasks, ", ")
	}
	if p.Ask != "" {
		return append(buf, p.Ask...)
	}
	if p.Reason != "" {
		return append(buf, p.Reason...)
	}
	if p.State != "" {
		return append(buf, p.State...)
	}
	return buf
}

func appendJoined(buf []byte, items []string, sep string) []byte {
	for i, s := range items {
		if i > 0 {
			buf = append(buf, sep...)
		}
		buf = append(buf, s...)
	}
	return buf
}
