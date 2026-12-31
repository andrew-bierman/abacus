//! The dependency graph of a task snapshot: blocking links between tasks, laid
//! out for one task's neighborhood or the whole tracker. Mirrors
//! `internal/core/tasks_graph.go` and the shape of `internal/taskview/graphlayout.go`.

use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet, VecDeque};

use serde::{Deserialize, Serialize};

use crate::types::InsightsReport;
use crate::view::View;

pub const GRAPH_NEIGHBORHOOD: &str = "neighborhood";
pub const GRAPH_WHOLE: &str = "whole";

pub const OUTLINE_UP: &str = "up";
pub const OUTLINE_FOCUS: &str = "focus";
pub const OUTLINE_DOWN: &str = "down";

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct GraphNode {
    pub id: String,
    pub title: String,
    pub status: String,
    pub priority: i64,
    pub layer: i64,
    pub order: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub blocked_by: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub blocks: i64,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub ready: bool,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub blocked: bool,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub focus: bool,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub on_chain: bool,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub in_cycle: bool,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub bottleneck: bool,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub self_dep: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub missing: Vec<String>,
}

fn i64_is_zero(v: &i64) -> bool {
    *v == 0
}
fn bool_is_false(v: &bool) -> bool {
    !*v
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct GraphEdge {
    pub from: String,
    pub to: String,
    pub drawn: bool,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct GraphLayer {
    pub layer: i64,
    #[serde(default)]
    pub nodes: Vec<String>,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub more: i64,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct OutlineRow {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub id: String,
    pub side: String,
    pub depth: i64,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub repeat: bool,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub more: i64,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub node: Option<Box<GraphNode>>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct GraphView {
    #[serde(flatten)]
    pub header: crate::types::Header,
    pub mode: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub focus: String,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub depth: i64,
    #[serde(default)]
    pub nodes: Vec<GraphNode>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub edges: Vec<GraphEdge>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub layers: Vec<GraphLayer>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub outline: Vec<OutlineRow>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub chain: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub cycles: Vec<Vec<String>>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub self_deps: Vec<String>,
    pub total: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub components: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub isolated: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub hidden: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub cross_links: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub marks_source: String,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub open_blockers: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub unblocks: i64,
}

impl View {
    /// Blocking edges as `(blocker, waiter)` pairs, deduplicated and sorted.
    fn blocking_edges(&self) -> Vec<(String, String)> {
        let mut set: BTreeSet<(String, String)> = BTreeSet::new();
        for (waiter, blockers) in &self.blk_by {
            for b in blockers {
                if b != waiter && self.by_id.contains_key(b) && self.by_id.contains_key(waiter) {
                    set.insert((b.clone(), waiter.clone()));
                }
            }
        }
        set.into_iter().collect()
    }

    fn cycle_list(&self, edges: &[(String, String)]) -> Vec<Vec<String>> {
        // Strongly connected components (Tarjan), keeping only cycles.
        let mut adj: HashMap<&str, Vec<&str>> = HashMap::new();
        for (a, b) in edges {
            adj.entry(a.as_str()).or_default().push(b.as_str());
        }
        for v in adj.values_mut() {
            v.sort();
            v.dedup();
        }
        let mut index = 0i64;
        let mut indices: HashMap<&str, i64> = HashMap::new();
        let mut low: HashMap<&str, i64> = HashMap::new();
        let mut on_stack: HashSet<&str> = HashSet::new();
        let mut stack: Vec<&str> = Vec::new();
        let mut out: Vec<Vec<String>> = Vec::new();
        #[allow(clippy::too_many_arguments)]
        fn strong<'a>(
            v: &'a str,
            adj: &HashMap<&'a str, Vec<&'a str>>,
            index: &mut i64,
            indices: &mut HashMap<&'a str, i64>,
            low: &mut HashMap<&'a str, i64>,
            on_stack: &mut HashSet<&'a str>,
            stack: &mut Vec<&'a str>,
            out: &mut Vec<Vec<String>>,
        ) {
            indices.insert(v, *index);
            low.insert(v, *index);
            *index += 1;
            stack.push(v);
            on_stack.insert(v);
            for &w in adj.get(v).map(Vec::as_slice).unwrap_or(&[]) {
                if !indices.contains_key(w) {
                    strong(w, adj, index, indices, low, on_stack, stack, out);
                    let lw = low[w];
                    let lv = low.get_mut(v).unwrap();
                    if lw < *lv {
                        *lv = lw;
                    }
                } else if on_stack.contains(w) {
                    let iw = indices[w];
                    let lv = low.get_mut(v).unwrap();
                    if iw < *lv {
                        *lv = iw;
                    }
                }
            }
            if low[v] == indices[v] {
                let mut comp = Vec::new();
                while let Some(w) = stack.pop() {
                    on_stack.remove(w);
                    comp.push(w.to_string());
                    if w == v {
                        break;
                    }
                }
                comp.sort();
                let cyclic = comp.len() > 1
                    || adj.get(v).is_some_and(|xs| xs.contains(&v))
                    || comp.iter().any(|a| {
                        adj.get(a.as_str())
                            .is_some_and(|xs| xs.iter().any(|b| comp.contains(&b.to_string())))
                    });
                if cyclic {
                    out.push(comp);
                }
            }
        }
        let mut ids: Vec<&str> = self.by_id.keys().map(String::as_str).collect();
        ids.sort();
        for v in ids {
            if !indices.contains_key(v) {
                strong(v, &adj, &mut index, &mut indices, &mut low, &mut on_stack, &mut stack, &mut out);
            }
        }
        out.sort();
        out
    }

    fn longest_chain(&self, edges: &[(String, String)]) -> Vec<String> {
        let mut adj: HashMap<&str, Vec<&str>> = HashMap::new();
        let mut indeg: HashMap<&str, i64> = HashMap::new();
        let mut linked: HashSet<&str> = HashSet::new();
        for (a, b) in edges {
            adj.entry(a.as_str()).or_default().push(b.as_str());
            indeg.entry(b.as_str()).or_insert(0);
            *indeg.entry(a.as_str()).or_insert(0) += 0;
            linked.insert(a.as_str());
            linked.insert(b.as_str());
        }
        for (_, vs) in adj.iter_mut() {
            vs.sort();
            vs.dedup();
        }
        // Ignore closed nodes and cycle members for the longest chain.
        let active = |id: &str| {
            self.by_id
                .get(id)
                .is_some_and(|&i| self.snap.issues[i].status != "closed")
        };
        let mut indeg2: HashMap<&str, i64> = HashMap::new();
        for a in &linked {
            if active(a) {
                indeg2.entry(*a).or_insert(0);
            }
        }
        for (a, b) in edges {
            if active(a) && active(b) {
                *indeg2.entry(b.as_str()).or_insert(0) += 1;
            }
        }
        let mut q: VecDeque<&str> = indeg2
            .iter()
            .filter(|(_, d)| **d == 0)
            .map(|(id, _)| *id)
            .collect();
        let mut order: Vec<&str> = Vec::new();
        let mut qv: Vec<&str> = q.drain(..).collect();
        qv.sort();
        let mut q: VecDeque<&str> = qv.into_iter().collect();
        while let Some(u) = q.pop_front() {
            order.push(u);
            let mut nexts: Vec<&str> = adj
                .get(u)
                .into_iter()
                .flat_map(|v| v.iter().copied())
                .filter(|v| active(v))
                .collect();
            nexts.sort();
            for v in nexts {
                if let Some(d) = indeg2.get_mut(v) {
                    *d -= 1;
                    if *d == 0 {
                        q.push_back(v);
                    }
                }
            }
        }
        let mut dist: HashMap<&str, i64> = HashMap::new();
        let mut prev: HashMap<&str, &str> = HashMap::new();
        for &u in &order {
            let du = *dist.get(u).unwrap_or(&1);
            for v in adj.get(u).into_iter().flat_map(|v| v.iter().copied()) {
                if active(v) && order.contains(&v) {
                    let dv = dist.get(v).copied().unwrap_or(1);
                    if du + 1 > dv {
                        dist.insert(v, du + 1);
                        prev.insert(v, u);
                    }
                }
            }
        }
        let Some((&end, _)) = dist.iter().max_by(|(a, x), (b, y)| x.cmp(y).then_with(|| b.cmp(a))) else {
            return Vec::new();
        };
        if dist.get(end).copied().unwrap_or(0) < 2 {
            return Vec::new();
        }
        let mut chain = vec![end.to_string()];
        let mut cur = end;
        while let Some(&p) = prev.get(cur) {
            chain.push(p.to_string());
            cur = p;
        }
        chain.reverse();
        chain
    }

    fn longest_through(
        &self,
        focus: &str,
        edges: &[(String, String)],
        in_cycle: &HashSet<String>,
    ) -> Vec<String> {
        if focus.is_empty() || in_cycle.contains(focus) {
            return Vec::new();
        }
        let active = |id: &str| {
            self.by_id
                .get(id)
                .is_some_and(|&i| self.snap.issues[i].status != "closed")
                && !in_cycle.contains(id)
        };
        if !active(focus) {
            return Vec::new();
        }
        let mut adj: HashMap<&str, Vec<&str>> = HashMap::new();
        let mut rev: HashMap<&str, Vec<&str>> = HashMap::new();
        for (a, b) in edges {
            if active(a) && active(b) {
                adj.entry(a.as_str()).or_default().push(b.as_str());
                rev.entry(b.as_str()).or_default().push(a.as_str());
            }
        }
        for vs in adj.values_mut().chain(rev.values_mut()) {
            vs.sort();
            vs.dedup();
        }
        fn walk<'a>(
            at: &'a str,
            map: &HashMap<&'a str, Vec<&'a str>>,
            seen: &mut HashSet<&'a str>,
        ) -> Vec<&'a str> {
            let mut best: Vec<&'a str> = Vec::new();
            for &next in map.get(at).into_iter().flat_map(|v| v.iter()) {
                if !seen.insert(next) {
                    continue;
                }
                let mut path = vec![next];
                path.extend(walk(next, map, seen));
                if path.len() > best.len() {
                    best = path;
                }
                seen.remove(next);
            }
            best
        }
        let mut seen_f: HashSet<&str> = HashSet::from([focus]);
        let mut forward = vec![focus];
        forward.extend(walk(focus, &adj, &mut seen_f));
        let mut seen_r: HashSet<&str> = HashSet::from([focus]);
        let mut back = walk(focus, &rev, &mut seen_r);
        back.reverse();
        let mut chain: Vec<String> = back.iter().map(|s| (*s).to_string()).collect();
        chain.extend(forward.iter().map(|s| (*s).to_string()));
        if chain.len() < 2 {
            return Vec::new();
        }
        chain
    }

    /// Lay the graph out for the whole tracker or one task's neighborhood (`focus`,
    /// bounded by `depth`; 0 means the default 2).
    pub fn graph(
        &self,
        whole: bool,
        focus: &str,
        depth: i64,
        insights: Option<&InsightsReport>,
    ) -> GraphView {
        let edges = self.blocking_edges();
        let cycles = self.cycle_list(&edges);
        let in_cycle: HashSet<String> = cycles.iter().flatten().cloned().collect();
        let chain = if whole {
            self.longest_chain(&edges)
        } else {
            self.longest_through(focus, &edges, &in_cycle)
        };
        let on_chain: HashSet<String> = chain.iter().cloned().collect();
        let bottleneck: HashSet<String> = insights
            .map(|r| r.bottlenecks.iter().map(|x| x.id.clone()).collect())
            .unwrap_or_default();
        let mut adj: HashMap<&str, Vec<&str>> = HashMap::new();
        let mut rev: HashMap<&str, Vec<&str>> = HashMap::new();
        for (a, b) in &edges {
            adj.entry(a.as_str()).or_default().push(b.as_str());
            rev.entry(b.as_str()).or_default().push(a.as_str());
        }
        let mut gv = GraphView {
            header: crate::types::Header {
                domain: "tasks".into(),
                title: "Graph".into(),
                state: crate::types::Connection::Connected,
                source: crate::types::SOURCE_LIVE.into(),
                ..Default::default()
            },
            mode: if whole { GRAPH_WHOLE } else { GRAPH_NEIGHBORHOOD }.into(),
            depth: if whole { 0 } else if depth > 0 { depth } else { 2 },
            total: self.rows.len() as i64,
            chain,
            cycles,
            cross_links: 0,
            marks_source: if insights.is_some() { "engine".into() } else { String::new() },
            ..Default::default()
        };
        let mknode = |id: &str, layer: i64, order: i64, focus_id: &str| -> Option<GraphNode> {
            let r = self.rows.iter().find(|r| r.id == id)?;
            let _ = r;
            let row = self.row(id)?;
            let miss: Vec<String> = self
                .blk_by
                .get(id)
                .map(|bs| bs.iter().filter(|b| !self.by_id.contains_key(*b)).cloned().collect())
                .unwrap_or_default();
            Some(GraphNode {
                id: row.id.clone(),
                title: row.title.clone(),
                status: row.status.clone(),
                priority: row.priority,
                layer,
                order,
                blocked_by: row.blocked_by,
                blocks: row.blocks,
                ready: row.ready,
                blocked: row.blocked,
                focus: id == focus_id,
                on_chain: on_chain.contains(id),
                in_cycle: in_cycle.contains(id),
                bottleneck: bottleneck.contains(id) && row.status != "closed",
                self_dep: self.blk_by.get(id).is_some_and(|bs| bs.iter().any(|b| b == id)),
                missing: miss,
            })
        };
        if whole {
            let mut linked: BTreeSet<&str> = BTreeSet::new();
            for (a, b) in &edges {
                linked.insert(a.as_str());
                linked.insert(b.as_str());
            }
            gv.isolated = gv.total - linked.len() as i64;
            // topological layers by Kahn; nodes in cycles put into one layer.
            let mut indeg: HashMap<String, i64> = linked.iter().map(|id| ((*id).to_string(), 0)).collect();
            for (_, b) in &edges {
                *indeg.entry(b.clone()).or_insert(0) += 1;
            }
            let mut layers: BTreeMap<i64, Vec<String>> = BTreeMap::new();
            let mut done: HashSet<String> = HashSet::new();
            let mut current: Vec<String> = indeg
                .iter()
                .filter(|(id, d)| **d == 0 && !in_cycle.contains(id.as_str()))
                .map(|(id, _)| id.clone())
                .collect();
            current.sort();
            let mut layer = 0i64;
            let mut layer_of: HashMap<String, i64> = HashMap::new();
            while !current.is_empty() {
                for id in &current {
                    layer_of.insert(id.clone(), layer);
                    layers.entry(layer).or_default().push(id.clone());
                    done.insert(id.clone());
                }
                let mut next: Vec<String> = Vec::new();
                for id in &current {
                    for v in adj.get(id.as_str()).into_iter().flat_map(|v| v.iter().copied()) {
                        if done.contains(v) || in_cycle.contains(v) {
                            continue;
                        }
                        if let Some(d) = indeg.get_mut(v) {
                            *d -= 1;
                            if *d == 0 {
                                next.push(v.to_string());
                            }
                        }
                    }
                }
                next.sort();
                next.dedup();
                current = next;
                layer += 1;
            }
            let mut cyc_nodes: Vec<String> = linked
                .iter()
                .filter(|id| !done.contains(**id))
                .map(|id| (*id).to_string())
                .collect();
            cyc_nodes.sort();
            for id in &cyc_nodes {
                layer_of.insert(id.clone(), layer);
                layers.entry(layer).or_default().push(id.clone());
            }
            for (l, ids) in layers {
                let mut gl = GraphLayer {
                    layer: l,
                    ..Default::default()
                };
                for (i, id) in ids.iter().enumerate() {
                    if let Some(n) = mknode(id, l, i as i64, "") {
                        gv.nodes.push(n);
                    }
                    gl.nodes.push(id.clone());
                }
                gv.layers.push(gl);
            }
            for (a, b) in &edges {
                let la = layer_of.get(a).copied().unwrap_or(0);
                let lb = layer_of.get(b).copied().unwrap_or(0);
                gv.edges.push(GraphEdge {
                    from: a.clone(),
                    to: b.clone(),
                    drawn: (lb - la).abs() <= 1,
                });
            }
        } else {
            let focus_id = if self.by_id.contains_key(focus) {
                focus.to_string()
            } else if let Some(r) = self.rows.iter().find(|r| r.ready) {
                r.id.clone()
            } else if let Some(r) = self.rows.first() {
                r.id.clone()
            } else {
                return gv;
            };
            gv.focus = focus_id.clone();
            let d = gv.depth;
            let mut side_up: Vec<(i64, String)> = Vec::new();
            let mut side_down: Vec<(i64, String)> = Vec::new();
            let mut seen: HashSet<String> = HashSet::new();
            seen.insert(focus_id.clone());
            // BFS through blockers.
            let mut frontier = vec![focus_id.clone()];
            for dist in 1..=d {
                let mut next = Vec::new();
                for u in &frontier {
                    let mut bs: Vec<String> = self
                        .blk_by
                        .get(u)
                        .map(|v| v.iter().filter(|b| self.by_id.contains_key(*b)).cloned().collect())
                        .unwrap_or_default();
                    bs.sort();
                    for b in bs {
                        if seen.insert(b.clone()) {
                            side_up.push((-dist, b.clone()));
                            next.push(b);
                        }
                    }
                }
                frontier = next;
                if frontier.is_empty() {
                    break;
                }
            }
            let mut frontier = vec![focus_id.clone()];
            for dist in 1..=d {
                let mut next = Vec::new();
                for u in &frontier {
                    let mut bs: Vec<String> = self
                        .blks
                        .get(u)
                        .map(|v| v.iter().filter(|b| self.by_id.contains_key(*b)).cloned().collect())
                        .unwrap_or_default();
                    bs.sort();
                    for b in bs {
                        if seen.insert(b.clone()) {
                            side_down.push((dist, b.clone()));
                            next.push(b);
                        }
                    }
                }
                frontier = next;
                if frontier.is_empty() {
                    break;
                }
            }
            side_up.sort_by(|a, b| a.0.cmp(&b.0).then_with(|| a.1.cmp(&b.1)));
            side_down.sort_by(|a, b| a.0.cmp(&b.0).then_with(|| a.1.cmp(&b.1)));
            let mut by_layer: BTreeMap<i64, Vec<String>> = BTreeMap::new();
            for (l, id) in &side_up {
                by_layer.entry(*l).or_default().push(id.clone());
            }
            by_layer.entry(0).or_default().push(focus_id.clone());
            for (l, id) in &side_down {
                by_layer.entry(*l).or_default().push(id.clone());
            }
            for (l, ids) in &by_layer {
                for (i, id) in ids.iter().enumerate() {
                    if let Some(n) = mknode(id, *l, i as i64, &focus_id) {
                        gv.nodes.push(n);
                    }
                }
                gv.layers.push(GraphLayer {
                    layer: *l,
                    nodes: ids.clone(),
                    more: 0,
                });
            }
            // Outline: blockers above, focus, dependents below.
            for (l, id) in &side_up {
                if let Some(node) = mknode(id, *l, 0, &focus_id) {
                    gv.outline.push(OutlineRow {
                        id: id.clone(),
                        side: OUTLINE_UP.into(),
                        depth: (-l).abs(),
                        repeat: false,
                        more: 0,
                        node: Some(Box::new(node)),
                    });
                }
            }
            if let Some(node) = mknode(&focus_id, 0, 0, &focus_id) {
                gv.outline.push(OutlineRow {
                    id: focus_id.clone(),
                    side: OUTLINE_FOCUS.into(),
                    depth: 0,
                    repeat: false,
                    more: 0,
                    node: Some(Box::new(node)),
                });
            }
            for (l, id) in &side_down {
                if let Some(node) = mknode(id, *l, 0, &focus_id) {
                    gv.outline.push(OutlineRow {
                        id: id.clone(),
                        side: OUTLINE_DOWN.into(),
                        depth: *l,
                        repeat: false,
                        more: 0,
                        node: Some(Box::new(node)),
                    });
                }
            }
            let focus_row = self.row(&focus_id);
            gv.open_blockers = focus_row.as_ref().map(|r| r.blocked_by).unwrap_or(0);
            gv.unblocks = self
                .blks
                .get(&focus_id)
                .map(|v| {
                    v.iter()
                        .filter(|id| self.by_id.get(*id).is_some_and(|&i| self.snap.issues[i].status != "closed"))
                        .count() as i64
                })
                .unwrap_or(0);
            for (a, b) in &edges {
                if self.by_id.contains_key(a) && self.by_id.contains_key(b) {
                    gv.edges.push(GraphEdge {
                        from: a.clone(),
                        to: b.clone(),
                        drawn: seen.contains(a) && seen.contains(b),
                    });
                }
            }
        }
        gv
    }
}
