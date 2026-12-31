//! The Tasks tab: epic tree (default), flat list, kanban, detail.
//!
//! Renders `abacus-core`'s typed reports only: `View::list` for rows,
//! `View::detail` for the detail pane, `View::kanban` for the board.
//! Demo data comes from `demo_snapshot()`; live mode starts empty until a
//! real tracker read lands in core.

use std::collections::{HashMap, HashSet};

use abacus_core::{Sort, TaskRow, TaskSnapshot, View, demo_snapshot, sort_rows};
use chrono::Utc;
use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent, KeyModifiers};
use tui_kit::{Binding, Cursor, Flow, Row, Sidebar, blank, bold, line, seg, selectable, wrap};

use crate::{Tab, TabView};

const PRESETS: [&str; 5] = ["open", "ready", "blocked", "closed", "all"];
const KANBAN_COLUMNS: [(&str, &str); 5] = [
    ("open", "Open"),
    ("in_progress", "In progress"),
    ("blocked", "Blocked"),
    ("deferred", "Deferred"),
    ("closed", "Closed"),
];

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

pub struct TasksTab {
    view: View,
    preset: usize,
    sort: Sort,
    query: String,
    editing: bool,
    tree: bool,
    kanban: bool,
    cursor: Cursor,
    folded: HashSet<String>,
    detail_focus: bool,
    show_detail: bool,
    detail_scroll: usize,
    width: u16,
    status_override: HashMap<String, String>,
}

impl TasksTab {
    pub fn new(snapshot: TaskSnapshot) -> Self {
        TasksTab {
            view: View::build(snapshot, Utc::now()),
            preset: 0,
            sort: Sort::default_sort(),
            query: String::new(),
            editing: false,
            tree: true,
            kanban: false,
            cursor: Cursor::default(),
            folded: HashSet::new(),
            detail_focus: false,
            show_detail: false,
            detail_scroll: 0,
            width: 80,
            status_override: HashMap::new(),
        }
    }

    pub fn demo() -> Self {
        TasksTab::new(demo_snapshot())
    }

    pub fn empty() -> Self {
        TasksTab::new(TaskSnapshot::default())
    }

    fn preset_name(&self) -> &'static str {
        PRESETS[self.preset]
    }

    fn passes(&self, r: &TaskRow) -> bool {
        let keep = match self.preset_name() {
            "open" => r.status != "closed",
            "ready" => r.ready,
            "blocked" => r.blocked || r.status == "blocked",
            "closed" => r.status == "closed",
            _ => true,
        };
        if !keep {
            return false;
        }
        if self.query.is_empty() {
            return true;
        }
        let q = self.query.to_lowercase();
        r.id.to_lowercase().contains(&q)
            || r.title.to_lowercase().contains(&q)
            || r.labels.iter().any(|l| l.to_lowercase().contains(&q))
    }

    /// All rows passing preset + query, sorted by the current sort.
    fn filtered(&self) -> Vec<TaskRow> {
        let mut rows: Vec<TaskRow> = self.view.rows().iter().filter(|r| self.passes(r)).cloned().collect();
        sort_rows(&mut rows, self.sort);
        rows
    }

    fn selected_row(&self) -> Option<TaskRow> {
        if self.kanban {
            return self.kanban_cards().get(self.cursor.at).and_then(|id| self.view.row(id));
        }
        if self.tree {
            return self.tree_rows().get(self.cursor.at).map(|r| r.row.clone());
        }
        self.filtered().get(self.cursor.at).cloned()
    }

    fn clamp_cursor(&mut self) {
        let len = if self.kanban {
            self.kanban_cards().len()
        } else if self.tree {
            self.tree_rows().len()
        } else {
            self.filtered().len()
        };
        self.cursor.clamp(len);
    }

    fn tree_rows(&self) -> Vec<TreeRow> {
        let rows = self.filtered();
        let mut children: HashMap<&str, Vec<usize>> = HashMap::new();
        let mut roots: Vec<usize> = Vec::new();
        for (i, r) in rows.iter().enumerate() {
            if !r.parent.is_empty() && rows.iter().any(|x| x.id == r.parent) {
                children.entry(r.parent.as_str()).or_default().push(i);
            } else {
                roots.push(i);
            }
        }
        let mut out = Vec::new();
        for &root in &roots {
            self.walk_tree(root, 0, String::new(), true, &children, &rows, &mut out);
        }
        if !self.query.is_empty() {
            out.retain(|r| self.passes(&r.row) || r.context);
        }
        out
    }

    fn walk_tree(
        &self,
        idx: usize,
        depth: usize,
        prefix: String,
        last: bool,
        children: &HashMap<&str, Vec<usize>>,
        rows: &[TaskRow],
        out: &mut Vec<TreeRow>,
    ) {
        let r = &rows[idx];
        let query_active = !self.query.is_empty();
        let context = !self.passes(r) && query_active;
        let mut row_prefix = prefix.clone();
        if depth > 0 {
            row_prefix.push_str(if last { "└─ " } else { "├─ " });
        }
        let kids = children.get(r.id.as_str()).cloned().unwrap_or_default();
        let has_kids = !kids.is_empty();
        let folded = self.folded.contains(&r.id) && !query_active;
        out.push(TreeRow {
            row: r.clone(),
            depth,
            prefix: row_prefix,
            context,
            parent: has_kids,
            folded,
        });
        if has_kids && !folded {
            let mut sorted = kids;
            sorted.sort_by(|&a, &b| {
                let (x, y) = (&rows[a], &rows[b]);
                x.id.cmp(&y.id)
            });
            let n = sorted.len();
            for (j, &kid) in sorted.iter().enumerate() {
                let mut child_prefix = prefix.clone();
                if depth > 0 {
                    child_prefix.push_str(if last { "    " } else { "│   " });
                }
                self.walk_tree(kid, depth + 1, child_prefix, j + 1 == n, children, rows, out);
            }
        }
    }

    fn kanban_cards(&self) -> Vec<String> {
        let mut out = Vec::new();
        for (status, _) in KANBAN_COLUMNS {
            let mut col: Vec<TaskRow> = self.view.rows().iter()
                .filter(|r| {
                    let st = self.status_override.get(&r.id).map(String::as_str).unwrap_or(&r.status);
                    st == status && self.passes(r)
                })
                .cloned()
                .collect();
            sort_rows(&mut col, self.sort);
            out.extend(col.into_iter().map(|r| r.id));
        }
        out
    }

    fn table_header(&self, w: usize) -> Row {
        let _ = w;
        Row::new(vec![seg(
            format!("{:<7} {:<width$}  st P  dep type    age who", "id", "title", width = 1),
            tui_kit::FAINT,
        )])
    }

    fn table_row(&self, r: &TaskRow, selected: bool, w: usize) -> Row {
        // Columns: id(7) title(flex) st(2) P(3) dep(4) type(8) age(4) who(8)
        let fixed = 7 + 2 + 3 + 4 + 8 + 4 + 8 + 6; // separators
        let title_w = w.saturating_sub(fixed).max(8);
        let title = if r.child_total > 0 {
            format!("{} {}/{}", r.title, r.child_done, r.child_total)
        } else {
            r.title.clone()
        };
        let title = tui_kit::fit(&title, title_w);
        let dep = if r.blocked_by > 0 {
            format!("⊘{}", r.blocked_by)
        } else if r.blocks > 0 {
            format!("→{}", r.blocks)
        } else {
            String::new()
        };
        let who = if r.assignee.is_empty() { "-" } else { r.assignee.as_str() };
        let text = format!(
            "{:<7} {:<title_w$}  {} P{} {:<4} {:<8} {:<4} {:<8}",
            r.id,
            title,
            status_glyph(&r.status),
            r.priority,
            dep,
            r.type_,
            r.age,
            who,
            title_w = title_w,
        );
        selectable(line(seg(text, tui_kit::TEXT)), selected)
    }

    fn detail_rows(&self, id: &str, w: usize) -> Vec<Row> {
        let Some(d) = self.view.detail(id) else {
            return vec![line(seg("No detail for this task.", tui_kit::MUTED))];
        };
        let r = &d.row;
        let mut out = vec![
            line(bold(&r.title, tui_kit::TEXT)),
            line(seg(format!("{} · {} · P{} · {}", r.id, r.status, r.priority, r.type_), tui_kit::MUTED)),
            blank(),
        ];
        let field = |name: &str, value: String| Row::new(vec![
            seg(format!("{name:<13}"), tui_kit::MUTED),
            seg(value, tui_kit::TEXT),
        ]);
        out.push(field("assignee", if r.assignee.is_empty() { "-".into() } else { r.assignee.clone() }));
        out.push(field("labels", if r.labels.is_empty() { "-".into() } else { r.labels.join(", ") }));
        out.push(field("parent", if r.parent.is_empty() { "-".into() } else { r.parent.clone() }));
        out.push(field("age", r.age.clone()));
        out.push(field("created", r.created_at.clone()));
        out.push(field("updated", r.updated_at.clone()));
        if !d.blocked_by.is_empty() {
            out.push(blank());
            out.push(line(bold("Blocked by", tui_kit::FAINT)));
            for b in &d.blocked_by {
                out.push(line(seg(format!("{}  {}  {}", b.id, b.title, b.status), tui_kit::TEXT)));
            }
        }
        if !d.blocks.is_empty() {
            out.push(blank());
            out.push(line(bold("Blocks", tui_kit::FAINT)));
            for b in &d.blocks {
                out.push(line(seg(format!("{}  {}  {}", b.id, b.title, b.status), tui_kit::TEXT)));
            }
        }
        if !d.children.is_empty() || r.child_total > 0 {
            out.push(blank());
            out.push(line(bold("Children", tui_kit::FAINT)));
            if r.child_total > 0 {
                let pct = if r.child_total > 0 { r.child_done as f64 / r.child_total as f64 * 100.0 } else { 0.0 };
                out.push(line(seg(
                    format!("{}  {}/{} done", crate::render::gauge(Some(pct), 4), r.child_done, r.child_total),
                    tui_kit::TEXT,
                )));
            }
            for c in &d.children {
                out.push(line(seg(format!("{}  {}  {}", c.id, c.title, c.status), tui_kit::TEXT)));
            }
        }
        if !d.description.is_empty() {
            out.push(blank());
            out.push(line(bold("Description", tui_kit::FAINT)));
            for l in wrap(&d.description, w.saturating_sub(4).max(20), 40) {
                out.push(line(seg(l, tui_kit::TEXT)));
            }
        }
        if !d.comments.is_empty() {
            out.push(blank());
            out.push(line(bold("Comments", tui_kit::FAINT)));
            for c in &d.comments {
                out.push(line(seg(format!("{} · {} · {}", c.author, c.age, c.text), tui_kit::TEXT)));
            }
        }
        out
    }

    fn sidebar_header(&self) -> Vec<Row> {
        let strip = if self.kanban {
            Row::new(vec![seg("List  ", tui_kit::MUTED), bold("Kanban", tui_kit::PINK)])
        } else if self.tree {
            Row::new(vec![bold("[Tree]", tui_kit::PINK), seg("  Kanban", tui_kit::MUTED)])
        } else {
            Row::new(vec![bold("[List]", tui_kit::PINK), seg("  Kanban", tui_kit::MUTED)])
        };
        let matched = if self.kanban { self.kanban_cards().len() } else { self.filtered().len() };
        let filter_line = if self.editing {
            Row::new(vec![seg(format!("/ {}", self.query), tui_kit::TEXT)])
        } else if !self.query.is_empty() {
            Row::new(vec![
                seg(format!("[{}] ", self.preset_name()), tui_kit::TEXT),
                seg(format!("/ {}", self.query), tui_kit::TEXT),
            ])
        } else {
            Row::new(vec![
                seg(format!("[{}] ", self.preset_name()), tui_kit::TEXT),
                seg("/ to filter", tui_kit::FAINT),
            ])
        };
        vec![
            strip,
            filter_line,
            Row::new(vec![seg(
                format!("{} of {} · sort: {} {}", matched, self.view.total(), self.sort.key, if self.sort.desc { "↓" } else { "↑" }),
                tui_kit::MUTED,
            )]),
        ]
    }
}

struct TreeRow {
    row: TaskRow,
    depth: usize,
    prefix: String,
    context: bool,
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
        if self.kanban {
            let cards = self.kanban_cards();
            let body: Vec<Row> = KANBAN_COLUMNS.iter().map(|(status, label)| {
                let n = cards.iter().filter(|id| {
                    self.view.row(id).map(|r| {
                        self.status_override.get(&r.id).map(String::as_str).unwrap_or(&r.status)
                    }) == Some(*status)
                }).count();
                line(seg(format!("{label}: {n}"), tui_kit::MUTED))
            }).collect();
            let mut detail: Vec<Row> = Vec::new();
            for (status, label) in KANBAN_COLUMNS {
                let col: Vec<TaskRow> = self.view.rows().iter()
                    .filter(|r| {
                        self.status_override.get(&r.id).map(String::as_str).unwrap_or(&r.status) == status && self.passes(r)
                    })
                    .cloned()
                    .collect();
                detail.push(line(bold(format!("{label} ({})", col.len()), tui_kit::TEXT)));
                if col.is_empty() {
                    detail.push(line(seg("  (none)", tui_kit::FAINT)));
                }
                for r in &col {
                    detail.push(line(seg(format!("  {}  {}  P{}", r.id, r.title, r.priority), tui_kit::TEXT)));
                }
                detail.push(blank());
            }
            return TabView {
                sidebar: Sidebar {
                    header: self.sidebar_header(),
                    body,
                    selected: self.cursor.at,
                    footer: Vec::new(),
                },
                detail,
                show_detail: narrow && self.show_detail,
                scroll: 0,
            };
        }
        // List / tree: full-width table.
        let mut full: Vec<Row> = Vec::new();
        full.push(self.table_header(w as usize));
        if self.tree {
            for (i, tr) in self.tree_rows().iter().enumerate() {
                let marker = if tr.parent {
                    if tr.folded { "▹ " } else { "▾ " }
                } else {
                    "  "
                };
                let mut row = self.table_row(&tr.row, i == self.cursor.at, w as usize);
                // Prepend branch prefix + fold marker to the id column.
                if !tr.prefix.is_empty() || tr.parent {
                    let first = row.left.first().cloned().unwrap_or_default();
                    let _ = first;
                    row.left.insert(0, seg(format!("{}{}", tr.prefix, marker), tui_kit::FAINT));
                }
                if tr.context {
                    for s in &mut row.left {
                        s.style.fg = Some(tui_kit::FAINT);
                    }
                }
                full.push(row);
            }
        } else {
            for (i, r) in self.filtered().iter().enumerate() {
                full.push(self.table_row(r, i == self.cursor.at, w as usize));
            }
        }
        full.push(line(seg("▾ open ▹ folded", tui_kit::FAINT)));
        full.push(line(seg("○ open ◐ active ● blocked ■ closed ◇ deferred", tui_kit::FAINT)));
        if self.detail_focus || (narrow && self.show_detail) {
            if let Some(r) = self.selected_row() {
                let detail = self.detail_rows(&r.id, w as usize);
                let skip = self.detail_scroll.min(detail.len().saturating_sub(1));
                return TabView {
                    sidebar: Sidebar::default(),
                    detail: detail.into_iter().skip(skip).collect(),
                    show_detail: true,
                    scroll: 0,
                    full: None,
                };
            }
        }
        TabView {
            sidebar: Sidebar::default(),
            detail: Vec::new(),
            show_detail: false,
            scroll: 0,
            full: Some(full),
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
                KeyCode::Char(c) if !key.modifiers.contains(KeyModifiers::CONTROL) => self.query.push(c),
                _ => {}
            }
            self.cursor.at = 0;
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
                let len = if self.kanban { self.kanban_cards().len() } else if self.tree { self.tree_rows().len() } else { self.filtered().len() };
                self.cursor.down(1, len);
            }
            KeyCode::Char('k') | KeyCode::Up => self.cursor.up(1),
            KeyCode::Char('T') if !self.kanban => {
                self.tree = !self.tree;
                self.cursor.at = 0;
            }
            KeyCode::Char('v') => {
                self.kanban = !self.kanban;
                self.cursor.at = 0;
            }
            KeyCode::Char('f') => {
                self.preset = (self.preset + 1) % PRESETS.len();
                self.cursor.at = 0;
            }
            KeyCode::Char('/') => self.editing = true,
            KeyCode::Char('s') => {
                self.sort = self.sort.next();
                self.cursor.at = 0;
            }
            KeyCode::Char('S') => self.sort = self.sort.flip(),
            KeyCode::Char('r') => self.clamp_cursor(),
            KeyCode::Char('+') if self.tree => self.folded.clear(),
            KeyCode::Char('-') if self.tree => {
                for r in self.view.rows() {
                    if self.view.rows().iter().any(|x| x.parent == r.id) {
                        self.folded.insert(r.id.clone());
                    }
                }
            }
            KeyCode::Char('h') if self.tree => {
                if let Some(r) = self.selected_row() {
                    if self.folded.insert(r.id.clone()) {
                        // was expanded: now folded
                    } else if !r.parent.is_empty() {
                        if let Some(pos) = self.tree_rows().iter().position(|tr| tr.row.id == r.parent) {
                            self.cursor.at = pos;
                        }
                    }
                }
            }
            KeyCode::Char('l') if self.tree => {
                if let Some(r) = self.selected_row() {
                    if self.folded.remove(&r.id) {
                        // was folded: now expanded
                    } else if let Some(pos) = self.tree_rows().iter().position(|tr| tr.row.id == r.id) {
                        let rows = self.tree_rows();
                        if let Some(next) = rows.get(pos + 1) {
                            if next.depth > rows.get(pos).map(|tr| tr.depth).unwrap_or(0) {
                                self.cursor.at = pos + 1;
                            }
                        }
                    }
                }
            }
            KeyCode::Char('h') if self.kanban => self.move_column(-1),
            KeyCode::Char('l') if self.kanban => self.move_column(1),
            KeyCode::Char('H') if self.kanban => self.move_card(-1),
            KeyCode::Char('L') if self.kanban => self.move_card(1),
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
        let counts = self.view.counts();
        vec![
            seg(format!("fleet · {} tasks · {} ready", counts.total, counts.ready), tui_kit::MUTED),
            seg(format!("  × {} blocked", counts.blocked), tui_kit::MUTED),
        ]
    }
}

impl TasksTab {
    fn move_column(&mut self, dir: isize) {
        let cards = self.kanban_cards();
        if cards.is_empty() {
            return;
        }
        let cur = cards.get(self.cursor.at).cloned();
        let cur_col = cur.and_then(|id| {
            self.view.row(&id).and_then(|r| {
                KANBAN_COLUMNS.iter().position(|(s, _)| {
                    *s == self.status_override.get(&r.id).map(String::as_str).unwrap_or(&r.status)
                })
            })
        }).unwrap_or(0);
        let mut col = cur_col as isize;
        loop {
            col += dir;
            if col < 0 || col >= KANBAN_COLUMNS.len() as isize {
                return;
            }
            if let Some(pos) = cards.iter().position(|id| {
                self.view.row(id).map(|r| {
                    self.status_override.get(&r.id).map(String::as_str).unwrap_or(&r.status)
                }) == Some(KANBAN_COLUMNS[col as usize].0)
            }) {
                self.cursor.at = pos;
                return;
            }
        }
    }

    fn move_card(&mut self, dir: isize) {
        let Some(id) = self.kanban_cards().get(self.cursor.at).cloned() else { return };
        let Some(r) = self.view.row(&id) else { return };
        let cur = KANBAN_COLUMNS.iter().position(|(s, _)| {
            *s == self.status_override.get(&r.id).map(String::as_str).unwrap_or(&r.status)
        }).unwrap_or(0);
        let next = cur as isize + dir;
        if next < 0 || next >= KANBAN_COLUMNS.len() as isize {
            return;
        }
        self.status_override.insert(id.clone(), KANBAN_COLUMNS[next as usize].0.to_string());
        if let Some(pos) = self.kanban_cards().iter().position(|x| x == &id) {
            self.cursor.at = pos;
        }
    }
}
