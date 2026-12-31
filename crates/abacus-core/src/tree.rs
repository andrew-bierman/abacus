//! Tree of epics and children. Port of `internal/taskview/tree.go`:
//! a forest from parent-child links, with orphans as roots, cycles cut at
//! their lowest id, siblings in list-sort order, and fold marks.

use std::collections::{HashMap, HashSet};

use crate::snapshot::*;
use crate::types::*;
use crate::view::{Sort, rfc};

/// Drawing prefix for a tree row. `anc` holds, for each ancestor between
/// the root and the parent, whether that ancestor was the last of its
/// siblings. `last` says the row is the last of its siblings.
pub fn guide(depth: i64, anc: &[bool], last: bool, has_kids: bool, folded: bool) -> String {
    if depth == 0 {
        return match (folded, has_kids) {
            (true, _) => "▹ ".to_string(),
            (_, true) => "▾ ".to_string(),
            _ => "  ".to_string(),
        };
    }
    let mark = if folded {
        "▹"
    } else if has_kids {
        "▾"
    } else {
        "─"
    };
    let mut s = String::new();
    if depth - 1 > anc.len() as i64 {
        s.push_str("… ");
    }
    for &l in anc {
        s.push_str(if l { "  " } else { "│ " });
    }
    s.push_str(if last { "└─" } else { "├─" });
    s.push_str(mark);
    s.push(' ');
    s
}

struct Forest {
    ids: Vec<String>, // unique ids, ascending
    row_idx: Vec<usize>,
    parent: Vec<i64>, // node index or -1
    orphans: i64,
    cycles: Vec<String>,
}

impl crate::view::View {
    fn forest(&self) -> Forest {
        let mut seen: std::collections::HashSet<&str> = std::collections::HashSet::new();
        let mut ids: Vec<String> = self
            .snap
            .issues
            .iter()
            .filter(|it| seen.insert(it.id.as_str()))
            .map(|it| it.id.clone())
            .collect();
        ids.sort();
        ids.dedup();
        let mut node_of: HashMap<String, usize> = HashMap::new();
        let mut row_idx = Vec::with_capacity(ids.len());
        for (u, id) in ids.iter().enumerate() {
            node_of.insert(id.clone(), u);
            row_idx.push(self.by_id[id]);
        }
        let mut parent: Vec<i64> = vec![-1; ids.len()];
        let mut orphans = 0i64;
        let mut cycles: Vec<String> = Vec::new();
        for (u, id) in ids.iter().enumerate() {
            let Some(p) = self.parent.get(id) else {
                continue;
            };
            if p == id {
                cycles.push(id.clone());
            } else if let Some(&pu) = node_of.get(p) {
                parent[u] = pu as i64;
            } else {
                orphans += 1;
            }
        }
        // Cut every cycle at its lowest id (ids sorted ascending, so the
        // smallest node index in the cycle is the lowest id).
        let mut state = vec![0u8; ids.len()];
        for start in 0..ids.len() {
            if state[start] != 0 {
                continue;
            }
            let mut path: Vec<usize> = Vec::new();
            let mut cur = start as i64;
            while cur >= 0 && state[cur as usize] == 0 {
                state[cur as usize] = 1;
                path.push(cur as usize);
                cur = parent[cur as usize];
            }
            if cur >= 0 && state[cur as usize] == 1 {
                let members = &path[path.iter().position(|&x| x as i64 == cur).unwrap()..];
                let m = members.iter().min().copied().unwrap();
                parent[m] = -1;
                cycles.push(ids[m].clone());
            }
            for &u in &path {
                state[u] = 2;
            }
        }
        cycles.sort();
        Forest {
            ids,
            row_idx,
            parent,
            orphans,
            cycles,
        }
    }

    pub fn has_hierarchy(&self) -> bool {
        !self.snap.deps_unknown
            && self.parent.iter().any(|(id, p)| p != id && self.by_id.contains_key(p) && self.by_id.contains_key(id))
    }

    /// Foldable ids: those with at least one child in the tree, ascending.
    pub fn foldable(&self) -> Vec<String> {
        let f = self.forest();
        let mut has = vec![false; f.ids.len()];
        for &p in &f.parent {
            if p >= 0 {
                has[p as usize] = true;
            }
        }
        f.ids
            .iter()
            .zip(has)
            .filter(|(_, h)| *h)
            .map(|(id, _)| id.clone())
            .collect()
    }

    /// The filtered, sorted tree. A task shows when it matches the preset
    /// and query, or when a task below it does (then `context`).
    /// Folds hide children except while a query is active.
    pub fn tree(
        &self,
        preset: &str,
        sort: Sort,
        query: &str,
        folded: &HashSet<String>,
    ) -> TaskTreeReport {
        let preset = if preset.is_empty() { "open" } else { preset };
        let f = self.forest();
        let n = f.ids.len();
        let mut order: Vec<usize> = (0..n).collect();
        order.sort_by(|&a, &b| {
            let ra = &self.rows[f.row_idx[a]];
            let rb = &self.rows[f.row_idx[b]];
            crate::view::cmp_rows(ra, rb, sort.key)
                .then_with(|| ra.id.cmp(&rb.id))
        });
        if sort.desc {
            order.reverse();
        }
        let words: Vec<String> = query
            .split_whitespace()
            .map(str::to_string)
            .collect();
        let mut matched = vec![false; n];
        let mut matched_count = 0i64;
        for &u in &order {
            let r = &self.rows[f.row_idx[u]];
            let keep = match preset {
                "open" => r.status != "closed",
                "ready" => r.ready,
                "blocked" => r.blocked || r.status == "blocked",
                "closed" => r.status == "closed",
                _ => true,
            };
            if keep && self.matches_query(r, &words) {
                matched[u] = true;
                matched_count += 1;
            }
        }
        let mut ctx = vec![false; n];
        for (u, &is_matched) in matched.iter().enumerate() {
            if !is_matched {
                continue;
            }
            let mut p = f.parent[u];
            while p >= 0 && !ctx[p as usize] {
                ctx[p as usize] = true;
                p = f.parent[p as usize];
            }
        }
        let mut vis_kids: Vec<Vec<usize>> = vec![Vec::new(); n];
        let mut roots: Vec<usize> = Vec::new();
        for &u in &order {
            if !matched[u] && !ctx[u] {
                continue;
            }
            if f.parent[u] < 0 {
                roots.push(u);
            } else {
                vis_kids[f.parent[u] as usize].push(u);
            }
        }
        let paused = !words.is_empty();
        let mut size = vec![0i64; n];
        fn measure(size: &mut Vec<i64>, vis_kids: &[Vec<usize>], u: usize) -> i64 {
            let mut tot = 0;
            for &k in &vis_kids[u] {
                tot += 1 + measure(size, vis_kids, k);
            }
            size[u] = tot;
            tot
        }
        if !paused && !folded.is_empty() {
            for &r in &roots {
                measure(&mut size, &vis_kids, r);
            }
        }
        let mut rep = TaskTreeReport {
            header: Header {
                domain: "tasks".into(),
                title: "Task tree".into(),
                state: Connection::Connected,
                source: SOURCE_LIVE.into(),
                ..Default::default()
            },
            query: query.to_string(),
            preset: preset.to_string(),
            sort: sort.key.to_string(),
            descending: sort.desc,
            matched: matched_count,
            total: self.total(),
            ready: self.ready,
            folds_paused: paused,
            orphans: f.orphans,
            parent_cycles: f.cycles.clone(),
            tracker: self.snap.tracker.clone(),
            read_at: rfc(self.snap.read_at),
            warnings: self.snap.warnings.clone(),
            ..Default::default()
        };
        // Emit rows depth-first, tracking ancestor last-flags for guides.
        #[allow(clippy::too_many_arguments)]
        fn emit(
            view: &crate::view::View,
            f: &Forest,
            vis_kids: &[Vec<usize>],
            size: &[i64],
            folded: &HashSet<String>,
            paused: bool,
            matched: &[bool],
            u: usize,
            depth: i64,
            last: bool,
            anc: &mut Vec<bool>,
            rep: &mut TaskTreeReport,
        ) {
            let vk = &vis_kids[u];
            let is_folded = !paused && !vk.is_empty() && folded.contains(&f.ids[u]);
            let levels = 5usize;
            let shown_anc: &[bool] = if anc.len() > levels {
                &anc[anc.len() - levels..]
            } else {
                anc.as_slice()
            };
            let guide_str = guide(depth, shown_anc, last, !vk.is_empty(), is_folded);
            let tr = TaskTreeRow {
                row: view.rows[f.row_idx[u]].clone(),
                depth,
                has_children: !vk.is_empty(),
                folded: is_folded,
                hidden: if is_folded { size[u] } else { 0 },
                context: !matched[u],
                guide: guide_str,
            };
            rep.rows.push(tr);
            if is_folded {
                rep.folded += 1;
            }
            if is_folded || vk.is_empty() {
                return;
            }
            if depth > 0 {
                anc.push(last);
            }
            for (i, &k) in vk.iter().enumerate() {
                emit(view, f, vis_kids, size, folded, paused, matched, k, depth + 1, i == vk.len() - 1, &mut *anc, rep);
            }
            if depth > 0 {
                anc.pop();
            }
        }
        let mut anc: Vec<bool> = Vec::new();
        for &r in &roots {
            emit(self, &f, &vis_kids, &size, folded, paused, &matched, r, 0, false, &mut anc, &mut rep);
        }
        rep.shown = rep.rows.len() as i64;
        rep
    }
}
