package taskview

import (
	"slices"
	"sort"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The tree of epics and children. A parent is the target of a "parent-child" dependency (the first
// one wins), as Build derives it. The tree is a forest built from those links with three repairs, so
// any tracker draws and nothing hangs or vanishes: a task whose parent is not in the snapshot is a
// root (an orphan); a task that is its own parent is a root; a cycle of parent links is cut at its
// lowest id, which becomes a root. Duplicate ids are drawn once. Siblings and roots follow the
// list's sort, so the tree and the list order work the same way.

// MaxGuideWidth bounds a guide (the branch lines and fold mark before a title), so deep nesting
// cannot push the title off a narrow screen: levels beyond the last few collapse into "… ".
const MaxGuideWidth = 16

// MaxGuideLevels is how many ancestor levels a guide draws at most; TreeOptions.GuideLevels may ask for fewer.
const MaxGuideLevels = 5

// Guide is the drawing prefix of a tree row. depth is 0 for a root; anc holds, for each ancestor
// between the root and the parent, whether that ancestor was the last of its siblings (its line stops),
// and may be trimmed to the nearest levels. last says the row is the last of its siblings, hasKids that
// it has visible children, folded that they are hidden.
func Guide(depth int, anc []bool, last, hasKids, folded bool) string {
	if depth == 0 {
		switch {
		case folded:
			return "▹ "
		case hasKids:
			return "▾ "
		default:
			return "  "
		}
	}
	mark := "─"
	switch {
	case folded:
		mark = "▹"
	case hasKids:
		mark = "▾"
	}
	var b strings.Builder
	b.Grow(16 + 4*len(anc))
	if depth-1 > len(anc) {
		b.WriteString("… ")
	}
	for _, l := range anc {
		if l {
			b.WriteString("  ")
		} else {
			b.WriteString("│ ")
		}
	}
	if last {
		b.WriteString("└─")
	} else {
		b.WriteString("├─")
	}
	b.WriteString(mark)
	b.WriteByte(' ')
	return b.String()
}

// forest is the tree structure of a snapshot, independent of any filter or sort.
// Nodes are indexed 0..len(ids)-1 in ascending ID order so Tree and Foldable operate over dense slices
// instead of per-call string maps.
type forest struct {
	ids     []string // unique ids, ascending
	rowIdx  []int    // parallel to ids: index into View.rows
	parent  []int    // parallel to ids: tree parent node index, or -1 for a root
	orphans int
	cycles  []string
}

func (v *View) forest() *forest {
	v.forestOnce.Do(func() {
		v.cachedForest = v.buildForest()
	})
	return &v.cachedForest
}

func (v *View) buildForest() forest {
	ids := make([]string, 0, len(v.snap.Issues))
	for i, it := range v.snap.Issues {
		if v.byID[it.ID] == i { // a duplicate id is drawn once, as its later record
			ids = append(ids, it.ID)
		}
	}
	sort.Strings(ids)
	n := len(ids)
	rowIdx := make([]int, n)
	nodeOf := make(map[string]int, n)
	for u, id := range ids {
		rowIdx[u] = v.byID[id]
		nodeOf[id] = u
	}
	par := make([]int, n)
	for u := range par {
		par[u] = -1
	}
	f := forest{ids: ids, rowIdx: rowIdx, parent: par}
	for u, id := range ids {
		p := v.parent[id]
		switch {
		case p == "":
		case p == id:
			f.cycles = append(f.cycles, id)
		default:
			pu, ok := nodeOf[p]
			if !ok {
				f.orphans++
			} else {
				par[u] = pu
			}
		}
	}
	// Cut every cycle of parent links at its lowest id. Because ids are sorted ascending, node
	// index order equals id order, so slices.Min(members) is the lowest id in the cycle.
	state := make([]uint8, n) // 1 on the current path, 2 settled
	var path []int
	for start := 0; start < n; start++ {
		if state[start] != 0 {
			continue
		}
		path = path[:0]
		cur := start
		for cur >= 0 && state[cur] == 0 {
			state[cur] = 1
			path = append(path, cur)
			cur = par[cur]
		}
		if cur >= 0 && state[cur] == 1 {
			members := path[slices.Index(path, cur):]
			m := slices.Min(members)
			par[m] = -1
			f.cycles = append(f.cycles, ids[m])
		}
		for _, u := range path {
			state[u] = 2
		}
	}
	sort.Strings(f.cycles)
	return f
}

// HasHierarchy reports whether any task has a parent that is in the snapshot: the tree is worth
// showing. A summary without dependency data has none.
func (v *View) HasHierarchy() bool {
	if v.snap.DepsUnknown {
		return false
	}
	for id, p := range v.parent {
		if p != id && v.known(p) {
			return true
		}
	}
	return false
}

// Foldable lists the ids that have at least one child in the tree, ascending: what "collapse all" folds.
func (v *View) Foldable() []string {
	f := v.forest()
	n := len(f.ids)
	has := make([]bool, n)
	count := 0
	for _, p := range f.parent {
		if p >= 0 && !has[p] {
			has[p] = true
			count++
		}
	}
	out := make([]string, 0, count)
	for u, ok := range has {
		if ok {
			out = append(out, f.ids[u])
		}
	}
	return out
}

// TreeOptions are the list's options plus which parents are folded. A folded id that has no
// children, or is not in the snapshot, does nothing.
type TreeOptions struct {
	ListOptions
	Folded map[string]bool
	// GuideLevels is how many ancestor levels the guides draw (1 to MaxGuideLevels; 0 means the
	// maximum): a narrow screen asks for fewer so the title keeps its cells.
	GuideLevels int
}

// Tree is the filtered, sorted tree. A task shows when it matches the preset and query, or when a
// task below it does (then it is Context: its ancestors keep the place of a hit). Folds hide the
// children of a folded parent, except while a query is active: a match is never hidden.
func (v *View) Tree(o TreeOptions) core.TaskTreeReport {
	if o.Preset == "" {
		o.Preset = PresetOpen
	}
	if o.Sort.Key == "" {
		o.Sort = DefaultSort()
	}
	levels := o.GuideLevels
	if levels <= 0 || levels > MaxGuideLevels {
		levels = MaxGuideLevels
	}
	f := v.forest()
	n := len(f.ids)
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return compareRows(o.Sort, &v.rows[f.rowIdx[a]], &v.rows[f.rowIdx[b]])
	})
	matcher := o.Query.Compile(v.now)
	match := make([]bool, n)
	matched := 0
	for _, u := range order {
		r := &v.rows[f.rowIdx[u]]
		if o.Preset.keeps(r) && (matcher.Empty() || matcher.Match(r)) {
			match[u] = true
			matched++
		}
	}
	ctx := make([]bool, n)
	for u := 0; u < n; u++ {
		if !match[u] {
			continue
		}
		for p := f.parent[u]; p >= 0 && !ctx[p]; p = f.parent[p] {
			ctx[p] = true
		}
	}
	visKids := make([][]int, n)
	var roots []int
	for _, u := range order {
		if !match[u] && !ctx[u] {
			continue
		}
		if p := f.parent[u]; p < 0 {
			roots = append(roots, u)
		} else {
			visKids[p] = append(visKids[p], u)
		}
	}
	paused := !o.Query.Empty()
	var size []int
	var measure func(u int) int
	if !paused && len(o.Folded) > 0 {
		size = make([]int, n)
		measure = func(u int) int {
			tot := 0
			for _, k := range visKids[u] {
				tot += 1 + measure(k)
			}
			size[u] = tot
			return tot
		}
	}
	var parentCycles []string
	if len(f.cycles) > 0 {
		parentCycles = slices.Clone(f.cycles)
	}
	rep := core.TaskTreeReport{
		Header: core.Header{Domain: core.DomainTasks, Title: "Task tree", State: core.Connected, Source: core.SourceLive},
		Query:  o.Query.String(), Preset: string(o.Preset), Sort: string(o.Sort.Key), Descending: o.Sort.Desc,
		Matched: matched, Total: len(v.rows), Ready: v.Ready(), FoldsPaused: paused,
		Orphans: f.orphans, ParentCycles: parentCycles, Tracker: v.snap.Tracker, ReadAt: rfc(v.snap.ReadAt),
		Warnings: v.snap.Warnings, Rows: make([]core.TaskTreeRow, 0, matched),
	}
	ancBuf := make([]bool, 0, levels+16)
	var emit func(u, depth int, last bool)
	emit = func(u, depth int, last bool) {
		vk := visKids[u]
		folded := !paused && len(o.Folded) > 0 && len(vk) > 0 && o.Folded[f.ids[u]]
		var anc []bool
		if len(ancBuf) > 0 {
			start := max(0, len(ancBuf)-levels)
			anc = ancBuf[start:]
		}
		tr := core.TaskTreeRow{TaskRow: v.rows[f.rowIdx[u]].TaskRow, Depth: depth, HasChildren: len(vk) > 0, Folded: folded, Context: !match[u]}
		tr.Guide = Guide(depth, anc, last, tr.HasChildren, folded)
		if folded {
			tr.Hidden = size[u]
			rep.Folded++
		}
		rep.Rows = append(rep.Rows, tr)
		if folded || len(vk) == 0 {
			return
		}
		if depth > 0 {
			ancBuf = append(ancBuf, last)
		}
		for i, k := range vk {
			emit(k, depth+1, i == len(vk)-1)
		}
		if depth > 0 {
			ancBuf = ancBuf[:len(ancBuf)-1]
		}
	}
	for _, u := range roots {
		if measure != nil {
			measure(u)
		}
		emit(u, 0, false)
	}
	rep.Shown = len(rep.Rows)
	return rep
}

// Progress is how many of width cells of a progress bar are filled for done of total: rounded,
// but never full while something is open and never empty once something is done, so a bar
// does not claim more or less than the count says. Zero total fills nothing.
func Progress(done, total, width int) int {
	if total <= 0 || width <= 0 {
		return 0
	}
	done = max(0, min(done, total))
	n := (done*width + total/2) / total
	if done > 0 && n == 0 {
		n = 1
	}
	if done < total && n >= width {
		n = width - 1
	}
	return min(max(n, 0), width)
}
