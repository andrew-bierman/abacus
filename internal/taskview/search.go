package taskview

import (
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

var prioTags = [10]string{"P0", "P1", "P2", "P3", "P4", "P5", "P6", "P7", "P8", "P9"}

var statusPrioMeta = map[string][10]string{
	"open":        makeStatusPrioMeta("open"),
	"in_progress": makeStatusPrioMeta("in progress"),
	"blocked":     makeStatusPrioMeta("blocked"),
	"deferred":    makeStatusPrioMeta("deferred"),
	"closed":      makeStatusPrioMeta("closed"),
	"pinned":      makeStatusPrioMeta("pinned"),
	"hooked":      makeStatusPrioMeta("hooked"),
}

func makeStatusPrioMeta(st string) (out [10]string) {
	for i, p := range prioTags {
		out[i] = st + " · " + p
	}
	return out
}

func taskSearchMeta(status string, priority int, assignee string) string {
	p := min(max(priority, 0), 9)
	var base string
	if row, ok := statusPrioMeta[status]; ok {
		base = row[p]
	} else {
		base = strings.ReplaceAll(status, "_", " ") + " · " + prioTags[p]
	}
	if assignee == "" {
		return base
	}
	return base + " · " + assignee
}

func taskSearchBody(it *core.TaskIssue) string {
	d := strings.TrimSpace(it.Description)
	ds := strings.TrimSpace(it.Design)
	n := strings.TrimSpace(it.Notes)
	a := strings.TrimSpace(it.Acceptance)
	// Fast path: 0 or 1 non-empty section and no comments needs no builder allocation.
	if len(it.Comments) == 0 {
		nonEmpty := 0
		single := ""
		if d != "" {
			nonEmpty++
			single = d
		}
		if ds != "" {
			nonEmpty++
			single = ds
		}
		if n != "" {
			nonEmpty++
			single = n
		}
		if a != "" {
			nonEmpty++
			single = a
		}
		if nonEmpty == 0 {
			return ""
		}
		if nonEmpty == 1 {
			return single
		}
	}
	total := 0
	for _, s := range [4]string{d, ds, n, a} {
		if s != "" {
			total += len(s) + 1
		}
	}
	for i := range it.Comments {
		total += len(it.Comments[i].Text) + 1
	}
	var body strings.Builder
	body.Grow(total)
	for _, s := range [4]string{d, ds, n, a} {
		if s != "" {
			body.WriteString(s)
			body.WriteByte('\n')
		}
	}
	for i := range it.Comments {
		body.WriteString(it.Comments[i].Text)
		body.WriteByte('\n')
	}
	return body.String()
}

// SearchDocs are every task of the snapshot (closed ones too) as global-search documents: the
// row's stored and derived fields, and a body of the description, design, notes, acceptance and
// comment text. The derived fields (blocked, ready) are KTD4's, so search agrees with the list.
func (v *View) SearchDocs() []core.SearchDoc {
	if v.snap.Slimmed { // the text is what is searched
		return nil
	}
	out := make([]core.SearchDoc, len(v.rows))
	hasDerived := !v.snap.DepsUnknown
	for i := range v.rows {
		r := &v.rows[i]
		it := &v.snap.Issues[i]
		mask := 0
		if r.Comments > 0 {
			mask |= 1
		}
		if r.hasDesc {
			mask |= 2
		}
		if len(r.Labels) > 0 {
			mask |= 4
		}
		if r.Parent != "" {
			mask |= 8
		}
		if r.ChildTotal > 0 {
			mask |= 16
		}
		if r.Assignee != "" {
			mask |= 32
		}
		out[i] = core.SearchDoc{
			Domain: core.DomainTasks, Kind: core.KindTask, ID: r.ID, Ref: r.ID, Title: r.Title, Body: taskSearchBody(it),
			Meta: taskSearchMeta(r.Status, r.Priority, r.Assignee), Status: r.Status, Who: r.Assignee, Type: r.Type, Parent: r.Parent, Labels: r.Labels,
			Priority: r.Priority, HasPriority: true, Blocked: r.Blocked, Ready: r.Ready, HasDerived: hasDerived,
			Stale: r.stale, Has: hasValues[mask], Updated: r.updated, Created: r.created,
		}
	}
	return out
}
