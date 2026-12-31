//! The Tasks tab: flat list, epic tree, kanban, detail, filter and sort.
//!
//! Renders typed task rows. Until `abacus-core` lands its demo snapshot,
//! [`demo_tasks`] carries the same 14 rows `/opt/ref/abacus-go tasks list
//! --demo --preset all --json` prints; the tab only reads fields, so the
//! fixture can be swapped for core types without touching the rendering.

use std::collections::{HashMap, HashSet};

use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent, KeyModifiers};
use tui_kit::{
    Binding, Cursor, Flow, Row, Sidebar, blank, bold, line, seg, selectable,
};

use crate::TabView;

use crate::Tab;

/// One task row, as the Go `tasks list --json` report carries it.
#[derive(Clone, Debug, PartialEq)]
pub struct TaskRow {
    pub id: String,
    pub title: String,
    pub status: String,
    pub priority: u8,
    pub kind: String,
    pub assignee: Option<String>,
    pub labels: Vec<String>,
    pub created_at: String,
    pub updated_at: String,
    pub age: String,
    pub blocked_by: usize,
    pub blocks: usize,
    pub blocked: bool,
    pub ready: bool,
    pub parent: Option<String>,
    pub child_done: usize,
    pub child_total: usize,
    pub comments: usize,
    pub defer_until: Option<String>,
}

impl TaskRow {
    #[allow(clippy::too_many_arguments)]
    fn new(
        id: &str,
        title: &str,
        status: &str,
        priority: u8,
        kind: &str,
        assignee: Option<&str>,
        labels: &[&str],
        created_at: &str,
        updated_at: &str,
        age: &str,
    ) -> Self {
        TaskRow {
            id: id.into(),
            title: title.into(),
            status: status.into(),
            priority,
            kind: kind.into(),
            assignee: assignee.map(str::to_string),
            labels: labels.iter().map(|s| s.to_string()).collect(),
            created_at: created_at.into(),
            updated_at: updated_at.into(),
            age: age.into(),
            blocked_by: 0,
            blocks: 0,
            blocked: false,
            ready: false,
            parent: None,
            child_done: 0,
            child_total: 0,
            comments: 0,
            defer_until: None,
        }
    }
}

/// The demo fleet, matching `abacus-go tasks list --demo --preset all --json`.
pub fn demo_tasks() -> Vec<TaskRow> {
    let mut t = vec![
        TaskRow::new("ac-12", "wire the lease heartbeat", "in_progress", 0, "bug", Some("ada"), &["core", "leases"], "2026-12-22T04:32:02Z", "2026-12-28T04:32:02Z", "9d"),
        TaskRow::new("ac-01", "Fleet workspace", "open", 1, "epic", Some("mei"), &["workspace"], "2026-12-01T04:32:02Z", "2026-12-21T04:32:02Z", "30d"),
        TaskRow::new("ac-15", "lease holder column", "open", 1, "feature", Some("mei"), &["leases", "ui"], "2026-12-25T04:32:02Z", "2026-12-29T04:32:02Z", "6d"),
        TaskRow::new("ac-20", "split graph source from export", "in_progress", 1, "task", Some("ada"), &["core"], "2026-12-27T04:32:02Z", "2026-12-29T20:32:02Z", "4d"),
        TaskRow::new("ac-04", "document the write gate", "closed", 2, "chore", Some("mei"), &[], "2026-12-13T04:37:36Z", "2026-12-25T04:37:36Z", "18d"),
        TaskRow::new("ac-09", "queue attention digest", "open", 2, "feature", None, &["queues"], "2026-12-19T04:32:02Z", "2026-12-27T04:32:02Z", "12d"),
        TaskRow::new("ac-16", "stale lease warning", "open", 2, "task", None, &["leases"], "2026-12-26T04:32:02Z", "2026-12-29T12:32:02Z", "5d"),
        TaskRow::new("ac-21", "export reader", "open", 2, "task", None, &["core"], "2026-12-27T04:32:02Z", "2026-12-29T20:32:02Z", "4d"),
        TaskRow::new("ac-25", "doctor: stale export warning", "blocked", 2, "bug", Some("ada"), &["doctor"], "2026-12-28T04:32:02Z", "2026-12-30T04:32:02Z", "3d"),
        TaskRow::new("ac-03", "retire the old poller", "closed", 3, "task", Some("ada"), &["core"], "2026-12-11T04:37:36Z", "2026-12-24T12:37:36Z", "20d"),
        TaskRow::new("ac-27", "board thread digest", "blocked", 3, "feature", None, &["later"], "2026-12-29T04:32:02Z", "2026-12-30T12:32:02Z", "2d"),
        TaskRow::new("ac-30", "saved filters", "open", 3, "feature", None, &["later", "ui"], "2026-12-29T04:32:02Z", "2026-12-30T12:32:02Z", "2d"),
        TaskRow::new("ac-33", "help overlay per view", "in_progress", 3, "task", Some("mei"), &["ui"], "2026-12-29T22:32:02Z", "2026-12-30T18:32:02Z", "1d"),
        TaskRow::new("ac-36", "verify tool flags against help", "deferred", 3, "chore", Some("mei"), &["later"], "2026-11-21T04:32:02Z", "2026-12-17T20:32:02Z", "40d"),
    ];
    let patch = |tasks: &mut Vec<TaskRow>, id: &str, f: &mut dyn FnMut(&mut TaskRow)| {
        if let Some(t) = tasks.iter_mut().find(|t| t.id == id) {
            f(t);
        }
    };
    patch(&mut t, "ac-12", &mut |t| { t.blocks = 1; t.parent = Some("ac-01".into()); t.comments = 2; });
    patch(&mut t, "ac-01", &mut |t| { t.ready = true; t.child_done = 1; t.child_total = 5; });
    patch(&mut t, "ac-15", &mut |t| { t.blocks = 1; t.ready = true; t.parent = Some("ac-01".into()); });
    patch(&mut t, "ac-20", &mut |t| { t.blocked_by = 1; t.blocks = 1; t.blocked = true; });
    patch(&mut t, "ac-09", &mut |t| { t.blocked_by = 1; t.blocked = true; t.parent = Some("ac-01".into()); });
    patch(&mut t, "ac-16", &mut |t| { t.blocked_by = 1; t.blocked = true; t.parent = Some("ac-01".into()); });
    patch(&mut t, "ac-21", &mut |t| { t.blocked_by = 1; t.blocks = 1; t.blocked = true; });
    patch(&mut t, "ac-03", &mut |t| { t.parent = Some("ac-01".into()); });
    patch(&mut t, "ac-30", &mut |t| { t.ready = true; });
    patch(&mut t, "ac-36", &mut |t| { t.defer_until = Some("2027-01-14T04:32:02Z".into()); });
    t
}

fn status_glyph(status: &str) -> &'static str {
    match status {
        "open" => "○",
        "in_progress" => "◐",
        "blocked" => "●",
        "closed" => "■",
        "deferred" => "◇",
        _ => "?",
    }
}

fn status_rank(status: &str) -> u8 {
    match status {
        "open" => 0,
        "in_progress" => 1,
        "blocked" => 2,
        "deferred" => 3,
        "closed" => 4,
        _ => 5,
    }
}

const QUICK_FILTERS: [&str; 5] = ["open", "ready", "blocked", "closed", "all"];
const SORT_KEYS: [&str; 8] = ["priority", "title", "status", "type", "created", "updated", "deps", "deferred"];
const KANBAN_COLUMNS: [(&str, &str); 5] = [
    ("open", "Open"),
    ("in_progress", "In progress"),
    ("blocked", "Blocked"),
    ("deferred", "Deferred"),
    ("closed", "Closed"),
];

#[derive(Clone, Copy, PartialEq, Eq)]
enum View {
    List,
    Kanban,
}

pub struct TasksTab {
    tasks: Vec<TaskRow>,
    view: View,
    tree: bool,
    cursor: Cursor,
    quick: usize,
    query: String,
    editing: bool,
    sort: usize,
    reverse: bool,
    folded: HashSet<String>,
    detail_focus: bool,
    show_detail: bool,
    detail_scroll: usize,
    width: u16,
}

impl TasksTab {
    pub fn new(tasks: Vec<TaskRow>) -> Self {
        TasksTab {
            tasks,
            view: View::List,
            tree: false,
            cursor: Cursor::default(),
            quick: 0,
            query: String::new(),
            editing: false,
            sort: 0,
            reverse: false,
            folded: HashSet::new(),
            detail_focus: false,
            show_detail: false,
            detail_scroll: 0,
            width: 80,
        }
    }

    pub fn demo() -> Self {
        TasksTab::new(demo_tasks())
    }

    fn matches_quick(&self, t: &TaskRow) -> bool {
        match QUICK_FILTERS[self.quick] {
            "open" => t.status != "closed",
            "ready" => t.ready,
            "blocked" => t.blocked,
            "closed" => t.status == "closed",
            _ => true,
        }
    }

    fn matches_query(&self, t: &TaskRow) -> bool {
        if self.query.is_empty() {
            return true;
        }
        let q = self.query.to_lowercase();
        t.id.to_lowercase().contains(&q)
            || t.title.to_lowercase().contains(&q)
            || t.labels.iter().any(|l| l.to_lowercase().contains(&q))
    }

    fn passes(&self, t: &TaskRow) -> bool {
        self.matches_quick(t) && self.matches_query(t)
    }

    fn compare(&self, a: &TaskRow, b: &TaskRow) -> std::cmp::Ordering {
        use std::cmp::Ordering;
        let ord = match SORT_KEYS[self.sort] {
            "priority" => a.priority.cmp(&b.priority),
            "title" => a.title.to_lowercase().cmp(&b.title.to_lowercase()),
            "status" => status_rank(&a.status).cmp(&status_rank(&b.status)),
            "type" => a.kind.cmp(&b.kind),
            "created" => b.created_at.cmp(&a.created_at), // newest first
            "updated" => b.updated_at.cmp(&a.updated_at), // newest first
            "deps" => (b.blocked_by + b.blocks).cmp(&(a.blocked_by + a.blocks)),
            "deferred" => b.defer_until.is_some().cmp(&a.defer_until.is_some()),
            _ => Ordering::Equal,
        };
        let ord = if self.reverse { ord.reverse() } else { ord };
        ord.then_with(|| a.id.cmp(&b.id))
    }

    /// Indices into `tasks` passing filters, in display order.
    fn visible(&self) -> Vec<usize> {
        let mut idx: Vec<usize> = self.tasks.iter().enumerate().filter(|(_, t)| self.passes(t)).map(|(i, _)| i).collect();
        idx.sort_by(|&a, &b| self.compare(&self.tasks[a], &self.tasks[b]));
        idx
    }

    fn selected(&self) -> Option<usize> {
        if self.view == View::Kanban {
            return self.kanban_cards().get(self.cursor.at).copied();
        }
        if self.tree {
            return self.tree_rows().get(self.cursor.at).map(|r| r.task);
        }
        self.visible().get(self.cursor.at).copied()
    }

    fn clamp_cursor(&mut self) {
        let len = match self.view {
            View::List => {
                if self.tree { self.tree_rows().len() } else { self.visible().len() }
            }
            View::Kanban => self.kanban_cards().len(),
        };
        self.cursor.clamp(len);
    }

    fn row_for(&self, idx: usize, selected: bool, width: usize) -> Row {
        let t = &self.tasks[idx];
        let mut left = vec![
            seg(format!("{:<6} ", t.id), tui_kit::TEXT),
            seg(format!("{} ", status_glyph(&t.status)), tui_kit::TEXT),
        ];
        let title = if t.child_total > 0 {
            format!("{} {}/{}", t.title, t.child_done, t.child_total)
        } else {
            t.title.clone()
        };
        left.push(seg(title, tui_kit::TEXT));
        let mut row = Row::new(left);
        if width >= 40 {
            let dep = if t.blocked_by > 0 {
                format!("⊘{}", t.blocked_by)
            } else if t.blocks > 0 {
                format!("→{}", t.blocks)
            } else {
                String::new()
            };
            let right = vec![seg(
                format!("{dep}  {:<7} {:<4} {}", t.kind, t.age, t.assignee.as_deref().unwrap_or("-")),
                tui_kit::MUTED,
            )];
            row = row.right(right);
        } else {
            row = row.right(vec![seg(format!("P{}", t.priority), tui_kit::MUTED)]);
        }
        selectable(row, selected)
    }

    fn sidebar_header(&self) -> Vec<Row> {
        let strip = if self.view == View::Kanban {
            Row::new(vec![
                seg("List  ", tui_kit::MUTED),
                bold("Kanban", tui_kit::PINK),
            ])
        } else if self.tree {
            Row::new(vec![
                bold("[Tree]", tui_kit::PINK),
                seg("  Kanban", tui_kit::MUTED),
            ])
        } else {
            Row::new(vec![
                bold("[List]", tui_kit::PINK),
                seg("  Kanban", tui_kit::MUTED),
            ])
        };
        let matched = self.visible().len();
        let filter_line = if self.editing {
            Row::new(vec![seg(format!("/ {}", self.query), tui_kit::TEXT)])
        } else if !self.query.is_empty() {
            Row::new(vec![
                seg(format!("[{}] ", QUICK_FILTERS[self.quick]), tui_kit::TEXT),
                seg(format!("/ {}", self.query), tui_kit::TEXT),
            ])
        } else {
            Row::new(vec![
                seg(format!("[{}] ", QUICK_FILTERS[self.quick]), tui_kit::TEXT),
                seg("/ to filter", tui_kit::FAINT),
            ])
        };
        let counts = Row::new(vec![seg(
            format!("{} of {} · sort: {} {}", matched, self.tasks.len(), SORT_KEYS[self.sort], if self.reverse { "↓" } else { "↑" }),
            tui_kit::MUTED,
        )]);
        vec![strip, filter_line, counts]
    }

    fn sidebar_footer(&self) -> Vec<Row> {
        vec![
            line(seg("▾ open ▹ folded", tui_kit::FAINT)),
            line(seg("○ open ◐ active ● blocked ■ closed ◇ deferred", tui_kit::FAINT)),
        ]
    }

    fn detail_rows(&self, idx: usize) -> Vec<Row> {
        let t = &self.tasks[idx];
        let mut out = vec![
            line(bold(&t.title, tui_kit::TEXT)),
            line(seg(format!("{} · {} · P{}", t.id, t.status, t.priority), tui_kit::MUTED)),
            blank(),
        ];
        let field = |name: &str, value: String| {
            Row::new(vec![
                seg(format!("{name:<13}"), tui_kit::MUTED),
                seg(value, tui_kit::TEXT),
            ])
        };
        out.push(field("type", t.kind.clone()));
        out.push(field("assignee", t.assignee.clone().unwrap_or_else(|| "-".into())));
        out.push(field("labels", if t.labels.is_empty() { "-".into() } else { t.labels.join(", ") }));
        out.push(field("parent", t.parent.clone().unwrap_or_else(|| "-".into())));
        out.push(field("age", t.age.clone()));
        out.push(field("created", t.created_at.clone()));
        out.push(field("updated", t.updated_at.clone()));
        out.push(field("blocked by", t.blocked_by.to_string()));
        out.push(field("blocks", t.blocks.to_string()));
        out.push(field("comments", t.comments.to_string()));
        if t.child_total > 0 {
            out.push(field("children", format!("{}/{} done", t.child_done, t.child_total)));
        }
        if let Some(d) = &t.defer_until {
            out.push(field("defer until", d.clone()));
        }
        out
    }

    fn kanban_cards(&self) -> Vec<usize> {
        let mut out = Vec::new();
        for (status, _) in KANBAN_COLUMNS {
            let mut col: Vec<usize> = self.tasks.iter().enumerate()
                .filter(|(_, t)| t.status == status && self.passes(t))
                .map(|(i, _)| i).collect();
            col.sort_by(|&a, &b| self.compare(&self.tasks[a], &self.tasks[b]));
            out.extend(col);
        }
        out
    }

    fn kanban_detail(&self) -> Vec<Row> {
        let mut out = Vec::new();
        for (status, label) in KANBAN_COLUMNS {
            let cards: Vec<usize> = self.tasks.iter().enumerate()
                .filter(|(_, t)| t.status == status && self.passes(t))
                .map(|(i, _)| i).collect();
            out.push(line(bold(format!("{label} ({})", cards.len()), tui_kit::TEXT)));
            if cards.is_empty() {
                out.push(line(seg("  (none)", tui_kit::FAINT)));
            }
            for idx in cards {
                let t = &self.tasks[idx];
                out.push(line(seg(format!("  {}  {}  P{}", t.id, t.title, t.priority), tui_kit::TEXT)));
            }
            out.push(blank());
        }
        out
    }

    fn tree_rows(&self) -> Vec<TreeRow> {
        // Children map over all tasks; roots are tasks whose parent is absent.
        let mut children: HashMap<&str, Vec<usize>> = HashMap::new();
        let mut roots: Vec<usize> = Vec::new();
        for (i, t) in self.tasks.iter().enumerate() {
            match &t.parent {
                Some(p) if self.tasks.iter().any(|x| &x.id == p) => children.entry(p).or_default().push(i),
                _ => roots.push(i),
            }
        }
        let mut sorted_roots = roots;
        sorted_roots.sort_by(|&a, &b| self.compare(&self.tasks[a], &self.tasks[b]));
        let mut out = Vec::new();
        for &root in &sorted_roots {
            self.walk_tree(root, 0, String::new(), true, &children, &mut out);
        }
        // With a query active, folds are paused and only matches plus their
        // ancestors (marked dimmed) are shown.
        if !self.query.is_empty() {
            out.retain(|r| self.passes(&self.tasks[r.task]) || r.dimmed);
        }
        out
    }

    #[allow(clippy::too_many_arguments)]
    fn walk_tree(
        &self,
        idx: usize,
        depth: usize,
        prefix: String,
        last: bool,
        children: &HashMap<&str, Vec<usize>>,
        out: &mut Vec<TreeRow>,
    ) {
        let t = &self.tasks[idx];
        let query_active = !self.query.is_empty();
        let is_context = !self.passes(t) && query_active;
        let mut row_prefix = prefix.clone();
        if depth > 0 {
            row_prefix.push_str(if last { "└─ " } else { "├─ " });
        }
        let kids = children.get(t.id.as_str()).cloned().unwrap_or_default();
        let has_kids = !kids.is_empty();
        let folded = self.folded.contains(&t.id) && !query_active;
        out.push(TreeRow {
            task: idx,
            depth,
            prefix: row_prefix,
            dimmed: is_context,
            parent: has_kids,
            folded,
        });
        if has_kids && !folded {
            let mut sorted = kids;
            sorted.sort_by(|&a, &b| self.compare(&self.tasks[a], &self.tasks[b]));
            let n = sorted.len();
            for (j, &kid) in sorted.iter().enumerate() {
                let mut child_prefix = prefix.clone();
                if depth > 0 {
                    child_prefix.push_str(if last { "    " } else { "│   " });
                }
                self.walk_tree(kid, depth + 1, child_prefix, j + 1 == n, children, out);
            }
        }
    }
}

struct TreeRow {
    task: usize,
    depth: usize,
    prefix: String,
    dimmed: bool,
    parent: bool,
    folded: bool,
}

impl Tab for TasksTab {
    fn id(&self) -> &'static str {
        "tasks"
    }

    fn title(&self) -> &'static str {
        "Tasks"
    }

    fn render(&mut self, w: u16, _h: u16) -> TabView {
        self.width = w;
        self.clamp_cursor();
        let narrow = tui_kit::is_narrow(w);
        let (sidebar_body, detail, show_detail) = if self.view == View::Kanban {
            let cards = self.kanban_cards();
            let body: Vec<Row> = KANBAN_COLUMNS.iter().map(|(status, label)| {
                let n = self.tasks.iter().filter(|t| t.status == *status && self.passes(t)).count();
                line(seg(format!("{label}: {n}"), tui_kit::MUTED))
            }).collect();
            let _ = cards;
            (body, self.kanban_detail(), narrow && self.show_detail)
        } else if self.tree {
            let rows = self.tree_rows();
            let body: Vec<Row> = rows.iter().enumerate().map(|(i, r)| {
                let t = &self.tasks[r.task];
                let marker = if r.parent {
                    if r.folded { "▹ " } else { "▾ " }
                } else {
                    "  "
                };
                let mut row = Row::new(vec![
                    seg(format!("{}{}", r.prefix, marker), tui_kit::FAINT),
                    seg(format!("{:<6} ", t.id), tui_kit::TEXT),
                    seg(format!("{} ", status_glyph(&t.status)), tui_kit::TEXT),
                    seg(t.title.clone(), tui_kit::TEXT),
                ]);
                if r.dimmed {
                    row = Row::new(vec![
                        seg(format!("{}{}", r.prefix, marker), tui_kit::FAINT),
                        seg(format!("{:<6} ", t.id), tui_kit::FAINT),
                        seg(format!("{} ", status_glyph(&t.status)), tui_kit::FAINT),
                        seg(t.title.clone(), tui_kit::FAINT),
                    ]);
                }
                selectable(row, i == self.cursor.at)
            }).collect();
            let detail = self.selected().map(|i| self.detail_rows(i)).unwrap_or_default();
            (body, detail, narrow && self.show_detail)
        } else {
            let visible = self.visible();
            let body: Vec<Row> = visible.iter().enumerate().map(|(i, &idx)| {
                self.row_for(idx, i == self.cursor.at, w as usize)
            }).collect();
            let detail = self.selected().map(|i| self.detail_rows(i)).unwrap_or_default();
            (body, detail, narrow && self.show_detail)
        };
        let scroll = if self.detail_focus { self.detail_scroll } else { 0 };
        TabView {
            sidebar: Sidebar {
                header: self.sidebar_header(),
                body: sidebar_body,
                selected: self.cursor.at,
                footer: self.sidebar_footer(),
            },
            detail,
            show_detail,
            scroll,
        }
    }

    fn key(&mut self, key: KeyEvent) -> Flow {
        if self.editing {
            match key.code {
                KeyCode::Enter => self.editing = false,
                KeyCode::Esc => {
                    self.query.clear();
                    self.editing = false;
                }
                KeyCode::Backspace => {
                    self.query.pop();
                }
                KeyCode::Char(c) if !key.modifiers.contains(KeyModifiers::CONTROL) => {
                    self.query.push(c);
                }
                _ => {}
            }
            self.clamp_cursor();
            return Flow::Continue;
        }
        if self.detail_focus {
            match key.code {
                KeyCode::Char('j') | KeyCode::Down => self.detail_scroll += 1,
                KeyCode::Char('k') | KeyCode::Up => self.detail_scroll = self.detail_scroll.saturating_sub(1),
                KeyCode::PageDown => self.detail_scroll += 10,
                KeyCode::PageUp => self.detail_scroll = self.detail_scroll.saturating_sub(10),
                KeyCode::Esc | KeyCode::Enter => self.detail_focus = false,
                _ => {}
            }
            return Flow::Continue;
        }
        match key.code {
            KeyCode::Char('j') | KeyCode::Down => {
                let len = match self.view {
                    View::List => if self.tree { self.tree_rows().len() } else { self.visible().len() },
                    View::Kanban => self.kanban_cards().len(),
                };
                self.cursor.down(1, len);
            }
            KeyCode::Char('k') | KeyCode::Up => self.cursor.up(1),
            KeyCode::Char('T') => {
                if self.view == View::List {
                    self.tree = !self.tree;
                    self.cursor.at = 0;
                }
            }
            KeyCode::Char('v') => {
                self.view = match self.view {
                    View::List => View::Kanban,
                    View::Kanban => View::List,
                };
                self.cursor.at = 0;
            }
            KeyCode::Char('f') => {
                self.quick = (self.quick + 1) % QUICK_FILTERS.len();
                self.cursor.at = 0;
            }
            KeyCode::Char('/') => self.editing = true,
            KeyCode::Char('s') => {
                self.sort = (self.sort + 1) % SORT_KEYS.len();
                self.cursor.at = 0;
            }
            KeyCode::Char('S') => self.reverse = !self.reverse,
            KeyCode::Char('r') => {
                // Demo data is static; refresh re-derives the visible list.
                self.clamp_cursor();
            }
            KeyCode::Char('+') if self.tree => self.folded.clear(),
            KeyCode::Char('-') if self.tree => {
                for t in &self.tasks {
                    if self.tasks.iter().any(|x| x.parent.as_deref() == Some(t.id.as_str())) {
                        self.folded.insert(t.id.clone());
                    }
                }
            }
            KeyCode::Char('h') if self.tree => {
                if let Some(idx) = self.selected() {
                    if self.folded.insert(self.tasks[idx].id.clone()) {
                        // was not folded: fold it
                    } else {
                        // already folded: go to parent
                        if let Some(p) = self.tasks[idx].parent.clone()
                            && let Some(pos) = self.tree_rows().iter().position(|r| self.tasks[r.task].id == p)
                        {
                            self.cursor.at = pos;
                        }
                    }
                }
            }
            KeyCode::Char('l') if self.tree => {
                if let Some(idx) = self.selected() {
                    if self.folded.remove(&self.tasks[idx].id) {
                        // unfolded: stay
                    } else if let Some(pos) = self.tree_rows().iter().position(|r| self.tasks[r.task].id == self.tasks[idx].id) {
                        // go to first child
                        let rows = self.tree_rows();
                        if let Some(next) = rows.get(pos + 1)
                            && next.depth > self.tree_rows().get(pos).map(|r| r.depth).unwrap_or(0)
                        {
                            self.cursor.at = pos + 1;
                        }
                    }
                }
            }
            KeyCode::Char('h') if self.view == View::Kanban => {
                // Previous column: select first card of previous non-empty column.
                self.move_column(-1);
            }
            KeyCode::Char('l') if self.view == View::Kanban => self.move_column(1),
            KeyCode::Char('H') if self.view == View::Kanban => self.move_card(-1),
            KeyCode::Char('L') if self.view == View::Kanban => self.move_card(1),
            KeyCode::Enter => {
                if tui_kit::is_narrow(self.width) {
                    self.show_detail = !self.show_detail;
                } else {
                    self.detail_focus = true;
                    self.detail_scroll = 0;
                }
            }
            KeyCode::Esc => {
                if self.show_detail {
                    self.show_detail = false;
                } else if !self.query.is_empty() {
                    self.query.clear();
                }
            }
            _ => {}
        }
        self.clamp_cursor();
        Flow::Continue
    }

    fn bindings(&self) -> Vec<Binding<()>> {
        let b = |keys: &'static [&'static str], show: &'static str, short: &'static str, help: &'static str| Binding { action: (), keys, show, short, help };
        vec![
            b(&["j", "down"], "↑↓", "move", "move the cursor"),
            b(&["enter"], "enter", "details", "open the detail pane"),
            b(&["/"], "/", "filter", "filter by id, title or label"),
            b(&["f"], "f", "quick filter", "cycle open / ready / blocked / closed / all"),
            b(&["s"], "s", "sort", "cycle the sort key"),
            b(&["S"], "S", "reverse", "reverse the sort direction"),
            b(&["T"], "T", "tree/flat", "toggle the epic tree and the flat list"),
            b(&["v"], "v", "view", "switch between List and Kanban"),
            b(&["r"], "r", "refresh", "refresh the list"),
        ]
    }

    fn header_right(&self) -> Vec<tui_kit::ratatui::text::Span<'static>> {
        let ready = self.tasks.iter().filter(|t| t.ready).count();
        let blocked = self.tasks.iter().filter(|t| t.blocked).count();
        vec![
            seg(format!("fleet · {} tasks · {} ready", self.tasks.len(), ready), tui_kit::MUTED),
            seg(format!("  × {} blocked", blocked), tui_kit::MUTED),
        ]
    }
}

impl TasksTab {
    fn move_column(&mut self, dir: isize) {
        let cards = self.kanban_cards();
        if cards.is_empty() {
            return;
        }
        let cur = cards.get(self.cursor.at).copied();
        let cur_col = cur.and_then(|idx| KANBAN_COLUMNS.iter().position(|(s, _)| *s == self.tasks[idx].status)).unwrap_or(0);
        let mut col = cur_col as isize;
        loop {
            col += dir;
            if col < 0 || col >= KANBAN_COLUMNS.len() as isize {
                return;
            }
            let status = KANBAN_COLUMNS[col as usize].0;
            if let Some(pos) = cards.iter().position(|&i| self.tasks[i].status == status) {
                self.cursor.at = pos;
                return;
            }
        }
    }

    fn move_card(&mut self, dir: isize) {
        let Some(idx) = self.selected() else { return };
        let col = KANBAN_COLUMNS.iter().position(|(s, _)| *s == self.tasks[idx].status).unwrap_or(0);
        let next = col as isize + dir;
        if next < 0 || next >= KANBAN_COLUMNS.len() as isize {
            return;
        }
        self.tasks[idx].status = KANBAN_COLUMNS[next as usize].0.to_string();
        // Keep selection on the moved card.
        if let Some(pos) = self.kanban_cards().iter().position(|&i| i == idx) {
            self.cursor.at = pos;
        }
    }
}
