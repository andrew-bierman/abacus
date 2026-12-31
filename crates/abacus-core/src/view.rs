//! Derive every task view from one snapshot. Mirrors `internal/taskview`
//! (derive + list + detail + kanban); the query grammar is reduced to free
//! words matched against id, title and labels.

use chrono::{DateTime, Duration, Utc};

use crate::snapshot::*;
use crate::types::*;

pub fn rfc(t: DateTime<Utc>) -> String {
    t.to_rfc3339_opts(chrono::SecondsFormat::Secs, true)
}

fn rfc_opt(t: Option<DateTime<Utc>>) -> String {
    t.map(rfc).unwrap_or_default()
}

/// Compact age: minutes under an hour, hours under a day, then days
/// (under 100), months and years. Zero or future times have no age.
pub fn age(t: DateTime<Utc>, now: DateTime<Utc>) -> String {
    if t > now {
        return String::new();
    }
    let d = now - t;
    if d < Duration::minutes(1) {
        "now".to_string()
    } else if d < Duration::hours(1) {
        format!("{}m", d.num_minutes())
    } else if d < Duration::days(1) {
        format!("{}h", d.num_hours())
    } else if d < Duration::days(100) {
        format!("{}d", d.num_days())
    } else if d < Duration::days(365) {
        format!("{}mo", d.num_days() / 30)
    } else {
        format!("{}y", d.num_days() / 365)
    }
}

fn is_blocking(t: &str) -> bool {
    matches!(t, "blocks" | "conditional-blocks")
}

const NOT_WORK: &[&str] = &[
    "gate", "molecule", "merge-request", "rig", "agent", "role", "message",
];

pub struct View {
    pub(crate) snap: TaskSnapshot,
    pub(crate) now: DateTime<Utc>,
    pub(crate) rows: Vec<TaskRow>,
    pub(crate) by_id: std::collections::HashMap<String, usize>,
    pub(crate) blk_by: std::collections::HashMap<String, Vec<String>>,
    pub(crate) blks: std::collections::HashMap<String, Vec<String>>,
    pub(crate) kids: std::collections::HashMap<String, Vec<String>>,
    pub(crate) parent: std::collections::HashMap<String, String>,
    pub(crate) above: std::collections::HashMap<String, Vec<String>>,
    pub(crate) open: Vec<i64>,
    pub(crate) held_by: std::collections::HashMap<String, String>,
    pub(crate) ready: i64,
}

impl View {
    pub fn build(snap: TaskSnapshot, now: DateTime<Utc>) -> Self {
        let mut v = View {
            by_id: std::collections::HashMap::new(),
            blk_by: Default::default(),
            blks: Default::default(),
            kids: Default::default(),
            parent: Default::default(),
            above: Default::default(),
            open: vec![0; snap.issues.len()],
            held_by: Default::default(),
            rows: Vec::new(),
            ready: 0,
            snap,
            now,
        };
        for (i, it) in v.snap.issues.iter().enumerate() {
            v.by_id.entry(it.id.clone()).or_insert(i);
        }
        // waits-for gates: (waiter, spawner, gate)
        let mut waits: Vec<(String, String, String)> = Vec::new();
        for (idx, it) in v.snap.issues.iter().enumerate() {
            if v.by_id.get(&it.id) != Some(&idx) {
                continue; // duplicate id: only the first record contributes links
            }
            for d in &it.deps {
                match d.type_.as_str() {
                    "waits-for" => waits.push((it.id.clone(), d.depends_on.clone(), d.gate.clone())),
                    _ if is_blocking(&d.type_) => {
                        v.blk_by.entry(it.id.clone()).or_default().push(d.depends_on.clone());
                        v.blks.entry(d.depends_on.clone()).or_default().push(it.id.clone());
                    }
                    "parent-child" => {
                        v.above.entry(it.id.clone()).or_default().push(d.depends_on.clone());
                        v.parent.entry(it.id.clone()).or_insert_with(|| d.depends_on.clone());
                        v.kids.entry(d.depends_on.clone()).or_default().push(it.id.clone());
                    }
                    _ => {}
                }
            }
        }
        // open blocker counts (unfinished blockers in the snapshot)
        for (id, by) in &v.blk_by {
            if let Some(&i) = v.by_id.get(id) {
                v.open[i] = by.iter().filter(|b| v.active(b)).count() as i64;
            }
        }
        // waits-for gates
        if !waits.is_empty() {
            let mut children: std::collections::HashMap<String, Vec<String>> = Default::default();
            for (child, parents) in &v.above {
                for p in parents {
                    children.entry(p.clone()).or_default().push(child.clone());
                }
            }
            for (waiter, spawner, gate) in &waits {
                let kids = children.get(spawner).cloned().unwrap_or_default();
                let mut holds = false;
                for c in &kids {
                    if c == waiter {
                        continue;
                    }
                    if v.active(c) {
                        holds = true;
                    } else if gate == "any-children" && v.closed(c) {
                        holds = false;
                        break;
                    }
                }
                if !holds {
                    continue;
                }
                let listed = v.blk_by.get(waiter).is_some_and(|v| v.contains(spawner));
                if listed && v.active(spawner) {
                    continue;
                }
                if let Some(&i) = v.by_id.get(waiter) {
                    v.open[i] += 1;
                }
                if !listed {
                    v.blk_by.entry(waiter.clone()).or_default().push(spawner.clone());
                    v.blks.entry(spawner.clone()).or_default().push(waiter.clone());
                }
            }
        }
        if !v.snap.deps_unknown {
            for it in &v.snap.issues {
                if v.active(&it.id)
                    && let Some(by) = v.held_above(&it.id)
                {
                    v.held_by.insert(it.id.clone(), by);
                }
            }
        }
        for it in &v.snap.issues {
            let r = v.row_of(it);
            if r.ready {
                v.ready += 1;
            }
            v.rows.push(r);
        }
        v
    }

    fn closed(&self, id: &str) -> bool {
        self.by_id
            .get(id)
            .is_some_and(|&i| self.snap.issues[i].status == "closed")
    }

    fn active(&self, id: &str) -> bool {
        self.by_id
            .get(id)
            .is_some_and(|&i| {
                let s = &self.snap.issues[i].status;
                s != "closed" && s != "pinned"
            })
    }

    fn open_blockers(&self, id: &str) -> i64 {
        self.by_id.get(id).map(|&i| self.open[i]).unwrap_or(0)
    }

    fn held_above(&self, id: &str) -> Option<String> {
        let mut level = self.above.get(id).cloned().unwrap_or_default();
        let mut seen = std::collections::HashSet::new();
        for _ in 0..64 {
            if level.is_empty() {
                return None;
            }
            let mut next: Vec<String> = Vec::new();
            for p in &level {
                if !self.active(p) {
                    continue;
                }
                if self.open_blockers(p) > 0 {
                    return Some(p.clone());
                }
                if level.len() == 1 {
                    next = self.above.get(p).cloned().unwrap_or_default();
                    break;
                }
                if !seen.insert(p.clone()) {
                    continue;
                }
                next.extend(self.above.get(p).cloned().unwrap_or_default());
            }
            level = next;
        }
        None
    }

    fn deferred_above(&self, id: &str) -> bool {
        self.above.get(id).is_some_and(|parents| {
            parents.iter().any(|p| {
                self.by_id
                    .get(p)
                    .is_some_and(|&i| self.snap.issues[i].defer_until.is_some_and(|d| d > self.now))
            })
        })
    }

    fn row_of(&self, it: &TaskIssue) -> TaskRow {
        let (mut open, mut dependents, mut held) = (0i64, 0i64, String::new());
        if !self.snap.deps_unknown {
            if self.active(&it.id) {
                open = self.open_blockers(&it.id);
                held = self.held_by.get(&it.id).cloned().unwrap_or_default();
            }
            for d in self.blks.get(&it.id).cloned().unwrap_or_default() {
                if !self.closed(&d) {
                    dependents += 1;
                }
            }
        }
        let blocked = open > 0 || !held.is_empty();
        let deferred = it
            .defer_until
            .is_some_and(|d| d > self.now)
            || self.deferred_above(&it.id);
        let mut r = TaskRow {
            id: it.id.clone(),
            title: it.title.clone(),
            status: it.status.clone(),
            priority: it.priority,
            type_: it.type_.clone(),
            assignee: it.assignee.clone(),
            labels: it.labels.clone(),
            created_at: rfc(it.created_at),
            updated_at: rfc(it.updated_at),
            defer_until: rfc_opt(it.defer_until),
            age: age(it.created_at, self.now),
            blocked_by: open,
            blocks: dependents,
            blocked,
            held_by: held,
            ready: !self.snap.deps_unknown
                && it.status == "open"
                && !blocked
                && !deferred
                && !NOT_WORK.contains(&it.type_.as_str()),
            parent: self.parent.get(&it.id).cloned().unwrap_or_default(),
            comments: it.comments.len().max(it.comment_count as usize) as i64,
            workspace: it.workspace.clone(),
            ..Default::default()
        };
        for k in self.kids.get(&it.id).cloned().unwrap_or_default() {
            r.child_total += 1;
            if self.closed(&k) {
                r.child_done += 1;
            }
        }
        r
    }

    pub fn total(&self) -> i64 {
        self.rows.len() as i64
    }
    pub fn ready(&self) -> i64 {
        self.ready
    }
    pub fn rows(&self) -> &[TaskRow] {
        &self.rows
    }
    pub fn snapshot(&self) -> &TaskSnapshot {
        &self.snap
    }

    pub fn counts(&self) -> TaskCounts {
        let mut c = TaskCounts {
            total: self.rows.len() as i64,
            ready: self.ready,
            ..Default::default()
        };
        for r in &self.rows {
            match r.status.as_str() {
                "open" => c.open += 1,
                "in_progress" => c.in_progress += 1,
                "blocked" => c.blocked += 1,
                "deferred" => c.deferred += 1,
                "closed" => c.closed += 1,
                _ => {}
            }
        }
        c
    }

    pub(crate) fn matches_query(&self, r: &TaskRow, words: &[String]) -> bool {
        if words.is_empty() {
            return true;
        }
        let hay: Vec<String> = std::iter::once(r.id.clone())
            .chain(std::iter::once(r.title.clone()))
            .chain(r.labels.iter().cloned())
            .collect();
        words.iter().all(|w| {
            let w = w.to_lowercase();
            hay.iter().any(|h| h.to_lowercase().contains(&w))
        })
    }

    /// List with preset + sort + free-word query. Preset `open` (default)
    /// keeps non-closed; `ready` keeps ready; `blocked` keeps blocked or
    /// stored-blocked; `closed` keeps closed; `all` keeps everything.
    pub fn list(&self, preset: &str, sort: Sort, query: &str) -> TaskListReport {
        let preset = if preset.is_empty() { "open" } else { preset };
        let words: Vec<String> = query.split_whitespace().map(str::to_string).collect();
        let mut kept: Vec<TaskRow> = self
            .rows
            .iter()
            .filter(|r| {
                let keep = match preset {
                    "open" => r.status != "closed",
                    "ready" => r.ready,
                    "blocked" => r.blocked || r.status == "blocked",
                    "closed" => r.status == "closed",
                    _ => true,
                };
                keep && self.matches_query(r, &words)
            })
            .cloned()
            .collect();
        sort_rows(&mut kept, sort);
        TaskListReport {
            header: Header {
                domain: "tasks".into(),
                title: "Task list".into(),
                state: Connection::Connected,
                source: SOURCE_LIVE.into(),
                ..Default::default()
            },
            query: query.to_string(),
            preset: preset.to_string(),
            sort: sort.key.to_string(),
            descending: sort.desc,
            matched: kept.len() as i64,
            total: self.total(),
            ready: self.ready,
            rows: kept,
            tracker: self.snap.tracker.clone(),
            read_at: rfc(self.snap.read_at),
            warnings: self.snap.warnings.clone(),
            deps_unknown: self.snap.deps_unknown,
            ..Default::default()
        }
    }

    pub fn row(&self, id: &str) -> Option<TaskRow> {
        self.rows.iter().find(|r| r.id == id).cloned()
    }

    fn ref_of(&self, id: &str) -> TaskRef {
        if let Some(&i) = self.by_id.get(id) {
            let it = &self.snap.issues[i];
            TaskRef {
                id: it.id.clone(),
                title: it.title.clone(),
                status: it.status.clone(),
            }
        } else {
            TaskRef {
                id: id.to_string(),
                title: "not in this tracker".into(),
                status: "missing".into(),
            }
        }
    }

    fn refs(&self, ids: &[String]) -> Vec<TaskRef> {
        let mut out: Vec<TaskRef> = ids.iter().map(|id| self.ref_of(id)).collect();
        out.sort_by(|a, b| a.id.cmp(&b.id));
        out
    }

    pub fn detail(&self, id: &str) -> Option<TaskDetailReport> {
        if self.snap.slimmed {
            return None;
        }
        let i = *self.by_id.get(id)?;
        let it = &self.snap.issues[i];
        let mut d = TaskDetailReport {
            header: Header {
                domain: "tasks".into(),
                title: "Task".into(),
                state: Connection::Connected,
                source: SOURCE_LIVE.into(),
                ..Default::default()
            },
            row: self.row(id)?,
            description: it.description.trim().to_string(),
            design: it.design.trim().to_string(),
            notes: it.notes.trim().to_string(),
            acceptance: it.acceptance.trim().to_string(),
            close_reason: it.close_reason.clone(),
            closed_at: rfc_opt(it.closed_at),
            ..Default::default()
        };
        for c in &it.comments {
            d.comments.push(TaskCommentView {
                author: c.author.clone(),
                text: c.text.trim().to_string(),
                created_at: rfc(c.created_at),
                age: age(c.created_at, self.now),
            });
        }
        if let Some(p) = self.parent.get(id) {
            d.parent = Some(self.ref_of(p));
        }
        d.blocked_by = self.refs(&self.blk_by.get(id).cloned().unwrap_or_default());
        d.blocks = self.refs(&self.blks.get(id).cloned().unwrap_or_default());
        d.children = self.refs(&self.kids.get(id).cloned().unwrap_or_default());
        Some(d)
    }

    /// Kanban grouped by status (default), priority or type. Closed cards
    /// fold to a count unless `show_closed`.
    pub fn kanban(&self, group: &str, query: &str, show_closed: bool) -> KanbanReport {
        let group = match group {
            "priority" | "type" => group,
            _ => "status",
        };
        let words: Vec<String> = query.split_whitespace().map(str::to_string).collect();
        let mut kept: Vec<&TaskRow> = self
            .rows
            .iter()
            .filter(|r| self.matches_query(r, &words))
            .collect();
        // cards ordered by priority, then id
        kept.sort_by(|a, b| a.priority.cmp(&b.priority).then_with(|| a.id.cmp(&b.id)));
        let mut rep = KanbanReport {
            header: Header {
                domain: "tasks".into(),
                title: "Kanban".into(),
                state: Connection::Connected,
                source: SOURCE_LIVE.into(),
                ..Default::default()
            },
            group: group.to_string(),
            query: query.to_string(),
            total: self.total(),
            tracker: self.snap.tracker.clone(),
            read_at: rfc(self.snap.read_at),
            warnings: self.snap.warnings.clone(),
            deps_unknown: self.snap.deps_unknown,
            ..Default::default()
        };
        let key_of = |r: &TaskRow| -> String {
            match group {
                "priority" => format!("p{}", r.priority),
                "type" => {
                    if r.type_.is_empty() {
                        "(none)".to_string()
                    } else {
                        r.type_.clone()
                    }
                }
                _ => r.status.clone(),
            }
        };
        let title_of = |k: &str| -> String {
            match group {
                "priority" => k.to_uppercase(),
                "type" => k.to_string(),
                _ => match k {
                    "open" => "Open".into(),
                    "in_progress" => "In progress".into(),
                    "blocked" => "Blocked".into(),
                    "deferred" => "Deferred".into(),
                    "closed" => "Closed".into(),
                    other => other.to_string(),
                },
            }
        };
        let mut held: std::collections::BTreeMap<String, Vec<KanbanCard>> = Default::default();
        for r in kept {
            if group != "status" && r.status == "closed" && !show_closed {
                rep.closed_hidden += 1;
                continue;
            }
            held.entry(key_of(r)).or_default().push(KanbanCard {
                id: r.id.clone(),
                title: r.title.clone(),
                status: r.status.clone(),
                priority: r.priority,
                type_: r.type_.clone(),
                assignee: r.assignee.clone(),
                age: r.age.clone(),
                blocked_by: r.blocked_by,
                blocks: r.blocks,
                blocked: r.blocked,
                ready: r.ready,
                workspace: r.workspace.clone(),
            });
        }
        let mut keys: Vec<String> = if group == "status" {
            vec![
                "open".into(),
                "in_progress".into(),
                "blocked".into(),
                "deferred".into(),
            ]
        } else {
            held.keys().cloned().collect()
        };
        for k in held.keys() {
            if group == "status" && !keys.contains(k) && k != "closed" {
                keys.push(k.clone());
            }
        }
        if group == "status" && held.contains_key("closed") {
            keys.push("closed".into());
        }
        // priority columns in p0.. order, then any others
        if group == "priority" {
            keys.sort_by_key(|k| {
                k.strip_prefix('p')
                    .and_then(|n| n.parse::<i64>().ok())
                    .unwrap_or(i64::MAX)
            });
        }
        rep.shown = held.values().map(Vec::len).sum::<usize>() as i64;
        for k in keys {
            let cards = held.remove(&k).unwrap_or_default();
            let count = cards.len() as i64;
            let p0p1 = cards.iter().filter(|c| c.priority <= 1).count() as i64;
            let blocked = cards.iter().filter(|c| c.blocked).count() as i64;
            rep.columns.push(KanbanColumn {
                key: k.clone(),
                title: title_of(&k),
                count,
                p0p1,
                blocked,
                folded: group == "status" && k == "closed" && !show_closed,
                cards,
            });
        }
        rep
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Sort {
    pub key: SortKey,
    pub desc: bool,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum SortKey {
    Priority,
    Created,
    Updated,
    Title,
    Status,
    Type,
    Deps,
    Deferred,
}

impl std::fmt::Display for SortKey {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(self.as_str())
    }
}

impl SortKey {
    pub fn as_str(&self) -> &'static str {
        match self {
            Self::Priority => "priority",
            Self::Created => "created",
            Self::Updated => "updated",
            Self::Title => "title",
            Self::Status => "status",
            Self::Type => "type",
            Self::Deps => "deps",
            Self::Deferred => "deferred",
        }
    }
    pub fn default_desc(&self) -> bool {
        matches!(self, Self::Created | Self::Updated | Self::Deps)
    }
    pub fn parse(s: &str) -> Self {
        match s {
            "created" => Self::Created,
            "updated" => Self::Updated,
            "title" => Self::Title,
            "status" => Self::Status,
            "type" => Self::Type,
            "deps" => Self::Deps,
            "deferred" => Self::Deferred,
            _ => Self::Priority,
        }
    }
}

impl Sort {
    pub fn default_sort() -> Self {
        Self {
            key: SortKey::Priority,
            desc: false,
        }
    }
    pub fn next(&self) -> Self {
        const ORDER: &[SortKey] = &[
            SortKey::Priority,
            SortKey::Created,
            SortKey::Updated,
            SortKey::Title,
            SortKey::Status,
            SortKey::Type,
            SortKey::Deps,
            SortKey::Deferred,
        ];
        let i = ORDER.iter().position(|k| *k == self.key).unwrap_or(0);
        let k = ORDER[(i + 1) % ORDER.len()];
        Self {
            key: k,
            desc: k.default_desc(),
        }
    }
    pub fn flip(&self) -> Self {
        Self {
            key: self.key,
            desc: !self.desc,
        }
    }
}

fn status_rank(s: &str) -> i64 {
    match s {
        "open" => 0,
        "in_progress" => 1,
        "blocked" => 2,
        "deferred" => 3,
        "closed" => 4,
        _ => 5,
    }
}

pub(crate) fn cmp_rows(a: &TaskRow, b: &TaskRow, key: SortKey) -> std::cmp::Ordering {
    match key {
        SortKey::Priority => a.priority.cmp(&b.priority),
        SortKey::Created => a.created_at.cmp(&b.created_at),
        SortKey::Updated => a.updated_at.cmp(&b.updated_at),
        SortKey::Title => a.title.to_lowercase().cmp(&b.title.to_lowercase()),
        SortKey::Status => status_rank(&a.status)
            .cmp(&status_rank(&b.status))
            .then_with(|| a.status.cmp(&b.status)),
        SortKey::Type => a.type_.to_lowercase().cmp(&b.type_.to_lowercase()),
        SortKey::Deps => a
            .blocked_by
            .cmp(&b.blocked_by)
            .then_with(|| a.blocks.cmp(&b.blocks)),
        SortKey::Deferred => a.defer_until.cmp(&b.defer_until),
    }
}

pub fn sort_rows(rows: &mut [TaskRow], sort: Sort) {
    rows.sort_by(|a, b| {
        let c = cmp_rows(a, b, sort.key);
        let c = if sort.desc { c.reverse() } else { c };
        c.then_with(|| a.id.cmp(&b.id))
    });
}
