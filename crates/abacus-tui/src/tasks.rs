//! The Tasks tab: epic tree (default), flat list, kanban, graph, insights and
//! the detail pane.
//!
//! Everything rendered here comes from `abacus-core`'s typed snapshot, views
//! and reports: `View::tree`, `View::list`, `View::kanban`, `View::graph`,
//! `View::detail`, and demo data from `demo_snapshot` / `demo::insights_report`.

use std::collections::HashSet;

use abacus_core::types::InsightsReport;
use abacus_core::{
    GraphView, KanbanReport, Sort, TaskDetailReport, TaskListReport, TaskRef, TaskRow,
    TaskSnapshot, TaskTreeReport, View, WorkspaceItem, WorkspaceReport, age, demo_snapshot,
    demo_workspace,
};
use chrono::{DateTime, Utc};
use tui_kit::ratatui::Frame;
use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent, KeyModifiers};
use tui_kit::ratatui::layout::{Constraint, Rect};
use tui_kit::ratatui::style::{Modifier, Style};
use tui_kit::ratatui::text::{Line, Span};
use tui_kit::ratatui::widgets::{Cell, Paragraph, Row, Table};
use tui_kit::theme::{AMBER, BLUE, FAINT, GREEN, MUTED, PINK, RED, TEXT};
use tui_kit::{Binding, Flow, fit, seg};

use crate::render::{
    draw_line, draw_lines, faint, pane, section_line, selected_style, split_panes, strong, text,
};
use crate::Tab;

const VIEW_NAMES: [&str; 4] = ["List", "Kanban", "Graph", "Insights"];
const PRESETS: [&str; 5] = ["open", "ready", "blocked", "closed", "all"];

fn binding(keys: &'static [&'static str], show: &'static str, short: &'static str, help: &'static str) -> Binding<()> {
    Binding {
        action: (),
        keys,
        show,
        short,
        help,
    }
}

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
enum ViewMode {
    List = 0,
    Kanban = 1,
    Graph = 2,
    Insights = 3,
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

fn status_color(status: &str) -> tui_kit::ratatui::style::Color {
    match status {
        "open" => GREEN,
        "in_progress" => AMBER,
        "blocked" => RED,
        "closed" => MUTED,
        "deferred" => BLUE,
        _ => MUTED,
    }
}

fn type_label(t: &str) -> String {
    match t {
        "feature" => "feat".into(),
        "" => "-".into(),
        other => other.into(),
    }
}

fn dep_cell(r: &TaskRow) -> String {
    let mut s = String::new();
    if r.blocked_by > 0 {
        s.push_str(&format!("⊘{}", r.blocked_by));
    } else if !r.held_by.is_empty() {
        s.push_str("⊘↑");
    }
    if r.blocks > 0 {
        s.push_str(&format!("→{}", r.blocks));
    }
    s
}

fn title_with_progress(r: &TaskRow) -> String {
    if r.child_total > 0 {
        format!("{} {}/{}", r.title, r.child_done, r.child_total)
    } else {
        r.title.clone()
    }
}

pub struct TasksTab {
    view: View,
    workspace: Option<WorkspaceReport>,
    insights: Option<InsightsReport>,
    preset: usize,
    sort: Sort,
    query: String,
    editing: bool,
    folded: HashSet<String>,
    flat: bool, // user toggled tree off
    mode: ViewMode,
    cursor: usize,
    detail_scroll: usize,
    narrow_detail: bool,
    kanban_col: usize,
    kanban_show_closed: bool,
    graph_focus: String,
    graph_whole: bool,
    graph_depth: i64,
    graph_sel: usize,
    insight_sel: usize,
    insight_scroll: usize,
}

impl TasksTab {
    pub fn new(snapshot: TaskSnapshot) -> Self {
        TasksTab {
            view: View::build(snapshot, Utc::now()),
            workspace: None,
            insights: None,
            preset: 0,
            sort: Sort::default_sort(),
            query: String::new(),
            editing: false,
            folded: HashSet::new(),
            flat: false,
            mode: ViewMode::List,
            cursor: 0,
            detail_scroll: 0,
            narrow_detail: false,
            kanban_col: 0,
            kanban_show_closed: false,
            graph_focus: String::new(),
            graph_whole: false,
            graph_depth: 2,
            graph_sel: 0,
            insight_sel: 0,
            insight_scroll: 0,
        }
    }

    pub fn demo() -> Self {
        let snap = demo_snapshot();
        let ws_items: Vec<WorkspaceItem> = snap
            .issues
            .iter()
            .map(|i| WorkspaceItem::new("task", &i.id))
            .collect();
        let mut t = TasksTab::new(snap);
        t.workspace = Some(demo_workspace(&ws_items));
        t.insights = Some(abacus_core::demo::insights_report());
        t
    }

    pub fn empty() -> Self {
        TasksTab::new(TaskSnapshot::default())
    }

    fn preset(&self) -> &'static str {
        PRESETS[self.preset]
    }

    fn list_report(&self) -> TaskListReport {
        self.view.list(self.preset(), self.sort, &self.query)
    }

    fn tree_report(&self) -> Option<TaskTreeReport> {
        if !self.view.has_hierarchy() || self.flat {
            return None;
        }
        Some(self.view.tree(self.preset(), self.sort, &self.query, &self.folded))
    }

    fn flat_rows(&self) -> Vec<TaskRow> {
        let mut rows = self.list_report().rows;
        let _ = &mut rows;
        rows
    }

    fn kanban_report(&self) -> KanbanReport {
        self.view.kanban("status", &self.query, self.kanban_show_closed)
    }

    fn graph_model(&self) -> GraphView {
        let focus = if self.graph_focus.is_empty() {
            self.selected_list_id().unwrap_or_default()
        } else {
            self.graph_focus.clone()
        };
        self.view
            .graph(self.graph_whole, &focus, self.graph_depth, self.insights.as_ref())
    }

    fn selected_list_id(&self) -> Option<String> {
        if let Some(rep) = self.tree_report() {
            return rep.rows.get(self.cursor).map(|r| r.row.id.clone());
        }
        self.flat_rows().get(self.cursor).map(|r| r.id.clone())
    }

    fn clamp_cursor(&mut self) {
        let len = match self.mode {
            ViewMode::List => {
                if let Some(rep) = self.tree_report() {
                    rep.rows.len()
                } else {
                    self.flat_rows().len()
                }
            }
            ViewMode::Kanban => {
                let rep = self.kanban_report();
                rep.columns
                    .get(self.kanban_col)
                    .map(|c| c.cards.len())
                    .unwrap_or(0)
            }
            ViewMode::Graph => self.graph_model().nodes.len(),
            ViewMode::Insights => self.insight_rows_len(),
        };
        if len == 0 {
            self.cursor = 0;
        } else if self.cursor >= len {
            self.cursor = len - 1;
        }
        if self.mode == ViewMode::Graph {
            let n = self.graph_model().nodes.len();
            if n == 0 {
                self.graph_sel = 0;
            } else if self.graph_sel >= n {
                self.graph_sel = n - 1;
            }
        }
    }

    fn detail_for(&self, id: &str) -> Option<TaskDetailReport> {
        self.view.detail(id)
    }

    fn insight_rows_len(&self) -> usize {
        self.insights
            .as_ref()
            .map(|r| {
                r.top_picks.len()
                    + r.blockers.len()
                    + r.bottlenecks.len()
                    + r.critical_path.len()
                    + r.influencers.len()
                    + r.cycles.len()
            })
            .unwrap_or(0)
    }

    fn draw_view_strip(&self, frame: &mut Frame, area: Rect) {
        let mut spans: Vec<Span<'static>> = Vec::new();
        for (i, name) in VIEW_NAMES.iter().enumerate() {
            if i == self.mode as usize {
                spans.push(Span::styled(
                    format!("[{name}]"),
                    Style::new().fg(PINK).add_modifier(Modifier::BOLD),
                ));
            } else {
                spans.push(seg(format!(" {name} "), MUTED));
            }
        }
        frame.render_widget(Paragraph::new(Line::from(spans)), Rect::new(area.x, area.y, area.width, 1));
        let right = format!("{} tasks · {} ready", self.view.total(), self.view.ready());
        let rw = right.chars().count() as u16;
        if rw + 4 < area.width {
            draw_line(
                frame,
                Rect::new(area.x + area.width - rw, area.y, rw, 1),
                Line::from(seg(right, MUTED)),
            );
        }
    }

    fn draw_filter_line(&self, frame: &mut Frame, area: Rect, left: String, right: String) {
        let lw = left.chars().count() as u16;
        if lw < area.width {
            draw_line(
                frame,
                Rect::new(area.x, area.y, lw, 1),
                Line::from(seg(left, MUTED)),
            );
        }
        let rw = right.chars().count() as u16;
        if rw + 2 < area.width {
            draw_line(
                frame,
                Rect::new(area.x + area.width - rw, area.y, rw, 1),
                Line::from(seg(right, MUTED)),
            );
        }
    }

    fn list_filter_text(&self) -> (String, String) {
        let left = if self.editing {
            format!("/ {}▏", self.query)
        } else if self.query.is_empty() {
            format!("[{}] / to filter", self.preset())
        } else {
            format!("[{}] / {}", self.preset(), self.query)
        };
        let (matched, total) = if let Some(rep) = self.tree_report() {
            (rep.matched, rep.total)
        } else {
            let rep = self.list_report();
            (rep.matched, rep.total)
        };
        let arrow = if self.sort.desc { "↓" } else { "↑" };
        let sortkey = self.sort.key.as_str();
        let right = format!("{matched} of {total} · sort: {sortkey} {arrow}");
        (left, right)
    }

    fn row_cells(&self, r: &TaskRow, guide: Option<&str>, selected: bool) -> Vec<Cell<'static>> {
        let marker = if selected { "▸" } else { " " };
        let mut tspan: Vec<Span<'static>> = Vec::new();
        if let Some(g) = guide {
            tspan.push(seg(g, FAINT));
        }
        tspan.push(seg(title_with_progress(r), if r.status == "closed" { MUTED } else { TEXT }));
        vec![
            Cell::from(seg(marker, if selected { PINK } else { TEXT })),
            Cell::from(seg(r.id.clone(), if r.status == "closed" { MUTED } else { TEXT })),
            Cell::from(Line::from(tspan)),
            Cell::from(seg(status_glyph(&r.status), status_color(&r.status))),
            Cell::from(seg(format!("P{}", r.priority), TEXT)),
            Cell::from(seg(dep_cell(r), MUTED)),
            Cell::from(seg(type_label(&r.type_), MUTED)),
            Cell::from(seg(if r.age.is_empty() { "-".into() } else { r.age.clone() }, MUTED)),
            Cell::from(seg(if r.assignee.is_empty() { "-".into() } else { r.assignee.clone() }, TEXT)),
        ]
    }

    fn draw_list(&mut self, frame: &mut Frame, area: Rect) {
        let tree = self.tree_report();
        let tree_on = tree.is_some();
        // Build rows first so the table and selection share one order.
        let green_rows: Vec<(TaskRow, Option<String>)> = if let Some(rep) = &tree {
            rep.rows
                .iter()
                .map(|r| (r.row.clone(), Some(r.guide.clone())))
                .collect()
        } else {
            self.flat_rows()
                .into_iter()
                .map(|r| (r, None))
                .collect()
        };
        self.cursor = self.cursor.min(green_rows.len().saturating_sub(1));
        let selected_id = green_rows.get(self.cursor).map(|(r, _)| r.id.clone());

        let (left, right) = split_panes(area);
        let show_detail = right.is_some() || self.narrow_detail;
        let task_area = left;
        let title = format!("Tasks · {}", self.view.snapshot().tracker);
        let inner = pane(frame, task_area, &title, true);
        let mut table_area = inner;
        if inner.height >= 4 {
            let legend_rows = if tree_on && inner.height >= 26 { 3 } else { 2 };
            table_area.height = inner.height - legend_rows;
            let legend_y = inner.y + table_area.height;
            if legend_rows == 3 {
                draw_line(
                    frame,
                    Rect::new(inner.x, legend_y, inner.width, 1),
                    faint("▾ open ▹ folded"),
                );
            }
            let dep_y = if legend_rows == 3 { legend_y + 1 } else { legend_y };
            draw_line(
                frame,
                Rect::new(inner.x, dep_y, inner.width, 1),
                faint(fit(
                    "⊘N held by N · →N holds N · ⊘↑ held by parent",
                    inner.width as usize,
                )),
            );
            draw_line(
                frame,
                Rect::new(inner.x, dep_y + 1, inner.width, 1),
                faint(fit(
                    "○ open ◐ active ● blocked ■ closed ◇ deferred",
                    inner.width as usize,
                )),
            );
        }
        let mut widths = vec![
            Constraint::Length(1),
            Constraint::Length(5),
            Constraint::Fill(1),
        ];
        if tree_on {
            widths.push(Constraint::Length(4));
        }
        widths.extend([
            Constraint::Length(2),
            Constraint::Length(2),
            Constraint::Length(4),
            Constraint::Length(5),
            Constraint::Length(3),
            Constraint::Length(3),
        ]);

        let mut header_cells = vec![
            Cell::from(seg(" ", FAINT)),
            Cell::from(seg("id", FAINT)),
            Cell::from(seg("title", FAINT)),
        ];
        if tree_on {
            header_cells.push(Cell::from(seg("done", FAINT)));
        }
        header_cells.extend([
            Cell::from(seg("st", FAINT)),
            Cell::from(seg("P", FAINT)),
            Cell::from(seg("dep", FAINT)),
            Cell::from(seg("type", FAINT)),
            Cell::from(seg("age", FAINT)),
            Cell::from(seg("who", FAINT)),
        ]);
        let header = Row::new(header_cells).height(1);

        let rows: Vec<Row> = green_rows
            .iter()
            .map(|(r, guide)| {
                let selected = selected_id.as_deref() == Some(r.id.as_str());
                let mut cells = self.row_cells(r, guide.as_deref(), selected);
                if tree_on {
                    let bar = if r.child_total > 0 {
                        let n = ((r.child_done.max(0) * 4 + r.child_total / 2) / r.child_total.max(1)).clamp(0, 4) as usize;
                        format!("{}{}", "▰".repeat(n), "▱".repeat(4 - n))
                    } else {
                        String::new()
                    };
                    cells.insert(3, Cell::from(seg(bar, GREEN)));
                }
                let mut row = Row::new(cells).height(1);
                if selected {
                    row = row.style(selected_style());
                }
                row
            })
            .collect();
        let visible_rows = table_area.height.saturating_sub(1) as usize;
        let start = self.cursor.saturating_sub(visible_rows.saturating_sub(1));
        let visible: Vec<Row> = rows.into_iter().skip(start).take(visible_rows).collect();
        let table = Table::new(visible, widths)
            .header(header)
            .column_spacing(1);
        frame.render_widget(table, table_area);

        if let Some(r_area) = right {
            let id = selected_id.unwrap_or_default();
            let d = self.detail_for(&id);
            let din = pane(frame, r_area, &id, false);
            if show_detail {
                self.draw_detail(frame, din, d);
            }
        }
    }

    fn draw_detail(&mut self, frame: &mut Frame, area: Rect, d: Option<TaskDetailReport>) {
        let Some(d) = d else {
            draw_line(frame, area, text("No detail for this task.", MUTED));
            return;
        };
        let w = area.width.max(1) as usize;
        let mut lines: Vec<Line<'static>> = Vec::new();
        let r = &d.row;
        lines.push(Line::from(vec![
            Span::styled(r.id.clone(), Style::new().fg(TEXT).add_modifier(Modifier::BOLD)),
            seg("  ", TEXT),
            seg(r.type_.clone(), MUTED),
        ]));
        for l in tui_kit::wrap(&r.title, w, 4) {
            lines.push(strong(l, TEXT));
        }
        let mut facts: Vec<Span<'static>> = vec![
            seg(format!("{} {}", status_glyph(&r.status), r.status.replace('_', " ")), status_color(&r.status)),
            seg("  ", TEXT),
            seg(format!("P{}", r.priority), TEXT),
        ];
        if !r.assignee.is_empty() {
            facts.push(seg("  ", TEXT));
            facts.push(seg(r.assignee.clone(), TEXT));
        }
        lines.push(Line::from(facts));
        if r.blocked_by > 0 {
            lines.push(Line::from(vec![
                seg(format!("held by {} unfinished", r.blocked_by), RED),
                seg("  (blocked)", MUTED),
            ]));
        } else if !r.held_by.is_empty() {
            lines.push(Line::from(vec![
                seg(format!("held by parent {}", r.held_by), RED),
                seg("  (blocked)", MUTED),
            ]));
        } else if r.ready {
            lines.push(text("ready", GREEN));
        }
        let ago = |a: &str| {
            if a == "now" {
                "just now".to_string()
            } else {
                format!("{a} ago")
            }
        };
        let mut when: Vec<String> = Vec::new();
        if !r.age.is_empty() {
            when.push(format!("created {}", ago(&r.age)));
        }
        if let Ok(u) = DateTime::parse_from_rfc3339(&r.updated_at) {
            let a = age(u.with_timezone(&Utc), Utc::now());
            if !a.is_empty() {
                when.push(format!("updated {}", ago(&a)));
            }
        }
        if !when.is_empty() {
            lines.push(text(when.join(" · "), MUTED));
        }
        if !r.labels.is_empty() {
            lines.push(Line::from(vec![
                seg("labels  ", MUTED),
                seg(r.labels.join(", "), TEXT),
            ]));
        }
        if let Some(p) = &d.parent {
            lines.push(Line::from(vec![
                seg("parent  ", MUTED),
                seg(format!("{} {} {}", status_glyph(&p.status), p.id, p.title), TEXT),
            ]));
        }
        let mut refs = |title: &str, rs: &[TaskRef]| {
            lines.push(Line::from(""));
            lines.push(section_line(format!("{title} ({})", rs.len())));
            if rs.is_empty() {
                lines.push(text("  none", MUTED));
            }
            for x in rs {
                lines.push(Line::from(vec![
                    seg(format!("  {} ", status_glyph(&x.status)), status_color(&x.status)),
                    seg(format!("{} {}", x.id, x.title), TEXT),
                ]));
            }
        };
        if !self.view.snapshot().deps_unknown {
            refs("Blocked by", &d.blocked_by);
            refs("Blocks", &d.blocks);
        }
        if r.child_total > 0 {
            lines.push(Line::from(""));
            lines.push(section_line("Children"));
            let bar_w = 10usize;
            let n = ((r.child_done.max(0) * bar_w as i64) / r.child_total.max(1)).clamp(0, bar_w as i64) as usize;
            lines.push(Line::from(vec![
                seg("  ", TEXT),
                seg("▰".repeat(n), GREEN),
                seg("▱".repeat(bar_w - n), MUTED),
                seg(format!(" {}/{}", r.child_done, r.child_total), TEXT),
            ]));
            for x in &d.children {
                lines.push(Line::from(vec![
                    seg(format!("  {} ", status_glyph(&x.status)), status_color(&x.status)),
                    seg(format!("{} {}", x.id, x.title), TEXT),
                ]));
            }
        }
        if d.description.is_empty() && !self.view.snapshot().deps_unknown {
            lines.push(Line::from(""));
            lines.push(text("no description", MUTED));
        }
        for (name, text_body) in [
            ("", &d.description),
            ("Design", &d.design),
            ("Notes", &d.notes),
            ("Acceptance", &d.acceptance),
        ] {
            if text_body.is_empty() {
                continue;
            }
            lines.push(Line::from(""));
            if !name.is_empty() {
                lines.push(section_line(name));
            }
            lines.extend(md_lines(text_body, w));
        }
        if !d.close_reason.is_empty() {
            lines.push(Line::from(""));
            lines.push(section_line("Closed"));
            for l in tui_kit::wrap(&d.close_reason, w, 4) {
                lines.push(text(l, TEXT));
            }
        }
        if !d.comments.is_empty() {
            lines.push(Line::from(""));
            lines.push(section_line(format!("Comments ({})", d.comments.len())));
            for c in &d.comments {
                lines.push(Line::from(vec![
                    seg(c.author.clone(), PINK),
                    seg("  ", TEXT),
                    seg(c.age.clone(), MUTED),
                ]));
                for l in tui_kit::wrap(&c.text, w.saturating_sub(2).max(1), 6) {
                    lines.push(text(format!("  {l}"), TEXT));
                }
            }
        }
        if let Some(ws) = &self.workspace {
            let item = WorkspaceItem::new("task", &r.id);
            let label = |name: &str, value: String, color| {
                Line::from(vec![
                    seg(format!("{name:<8}"), MUTED),
                    seg(value, color),
                ])
            };
            lines.push(Line::from(""));
            lines.push(section_line("Workspace"));
            if let Some(p) = ws.placements.iter().find(|p| p.item == item) {
                let where_text = if p.label.is_empty() { p.session.clone() } else { p.label.clone() };
                lines.push(label("where", where_text, TEXT));
                if !p.host.is_empty() {
                    lines.push(label("host", p.host.clone(), TEXT));
                }
                if !p.session.is_empty() && p.session != p.label {
                    lines.push(label("session", p.session.clone(), TEXT));
                }
                if !p.tab.is_empty() {
                    lines.push(label("tab", p.tab.clone(), TEXT));
                }
                let word = match p.r#match.as_str() {
                    "exact" => "exact",
                    "label" => "by label",
                    "host-not-configured" => "machine not configured",
                    other => other,
                };
                lines.push(label("match", word.to_string(), MUTED));
            } else if let Some(a) = ws.ambiguous.iter().find(|a| a.item == item) {
                lines.push(label("where", format!("ambiguous: {} claim it", a.candidates.len()), AMBER));
                for c in &a.candidates {
                    let where_text = if c.label.is_empty() { &c.session } else { &c.label };
                    let mut line = format!("  {where_text}");
                    if !c.host.is_empty() {
                        line.push_str(&format!(" @ {}", c.host));
                    }
                    lines.push(text(line, TEXT));
                }
            } else {
                lines.push(label("where", "not placed".to_string(), MUTED));
            }
        }
        let height = area.height as usize;
        let total = lines.len();
        let scroll = self.detail_scroll.min(total.saturating_sub(height));
        self.detail_scroll = scroll;
        let visible: Vec<Line<'static>> = if total <= height {
            lines
        } else if scroll + height >= total {
            lines.into_iter().skip(scroll).take(height).collect()
        } else {
            let n = height.saturating_sub(1).max(1);
            let hidden = total - scroll - n;
            let mut vis: Vec<Line<'static>> = lines.into_iter().skip(scroll).take(n).collect();
            vis.push(faint(format!("  ↕ +{hidden} more")));
            vis
        };
        draw_lines(frame, area, visible);
    }

    pub fn summary(&self) -> String {
        format!("{} tasks · {} ready", self.view.total(), self.view.ready())
    }

    fn draw_kanban(&mut self, frame: &mut Frame, area: Rect) {
        let rep = self.kanban_report();
        let mut cols: Vec<_> = rep.columns.iter().filter(|c| !c.folded).collect();
        if cols.is_empty() {
            cols = rep.columns.iter().collect();
        }
        let narrow = area.width < 100;
        if narrow {
            let strip = Rect::new(area.x, area.y, area.width, 1);
            let mut spans: Vec<Span<'static>> = Vec::new();
            for (ci, c) in cols.iter().enumerate() {
                if ci > 0 {
                    spans.push(seg("│", FAINT));
                }
                let label = format!("{} {}", c.title, c.count);
                if ci == self.kanban_col.min(cols.len().saturating_sub(1)) {
                    spans.push(seg(format!("[{label}]"), PINK));
                } else {
                    spans.push(seg(format!(" {label} "), TEXT));
                }
            }
            draw_line(frame, strip, Line::from(spans));
            let ci = self.kanban_col.min(cols.len().saturating_sub(1));
            if let Some(c) = cols.get(ci) {
                let r = Rect::new(area.x, area.y + 1, area.width, area.height.saturating_sub(1));
                let title = format!("{}  {}", c.title, c.count);
                let inner = pane(frame, r, &title, true);
                let lines = self.column_lines(c, ci, inner.width as usize);
                let rows = inner.height as usize;
                let visible = window_slice(lines, self.cursor, rows);
                draw_lines(frame, inner, visible);
            }
            return;
        }
        let n = cols.len().max(1) as u16;
        let base_w = area.width / n;
        let mut x = area.x;
        for (ci, col) in cols.iter().enumerate() {
            let w = if ci + 1 == cols.len() {
                area.x + area.width - x
            } else {
                base_w
            };
            let r = Rect::new(x, area.y, w, area.height);
            let title = format!("{} {}", col.title, col.count);
            let inner = pane(frame, r, &title, ci == self.kanban_col);
            x += w;
            let lines = self.column_lines(col, ci, inner.width as usize);
            let rows = inner.height as usize;
            let visible = window_slice(lines, self.cursor, rows);
            draw_lines(frame, inner, visible);
        }
    }

    fn column_lines(
        &self,
        col: &abacus_core::KanbanColumn,
        ci: usize,
        inner_w: usize,
    ) -> Vec<Line<'static>> {
        let mut lines: Vec<Line<'static>> = Vec::new();
        let mut note = Vec::new();
        if col.p0p1 > 0 {
            note.push(format!("{} urgent", col.p0p1));
        }
        if col.blocked > 0 {
            note.push(format!("{} held", col.blocked));
        }
        if note.is_empty() && col.key == "closed" {
            note.push("closed".to_string());
        }
        if !note.is_empty() {
            lines.push(text(note.join(" · "), MUTED));
        }
        if col.cards.is_empty() {
            lines.push(text("no cards", MUTED));
            return lines;
        }
        for (i, card) in col.cards.iter().enumerate() {
            let sel = ci == self.kanban_col
                && i == self.cursor.min(col.cards.len().saturating_sub(1));
            let marker = if sel { "▸ " } else { "  " };
            let dep = {
                let mut s = String::new();
                if card.blocked_by > 0 {
                    s.push_str(&format!("⊘{}", card.blocked_by));
                } else if card.blocked {
                    s.push_str("⊘↑");
                }
                if card.blocks > 0 {
                    s.push_str(&format!("→{}", card.blocks));
                }
                s
            };
            lines.push(Line::from(vec![
                seg(marker, if sel { PINK } else { MUTED }),
                seg(format!("{} P{}", card.id, card.priority), if sel { PINK } else { TEXT }),
                seg(if dep.is_empty() { String::new() } else { format!(" {dep}") }, MUTED),
                seg(
                    if card.assignee.is_empty() {
                        String::new()
                    } else {
                        format!(" {}", card.assignee)
                    },
                    TEXT,
                ),
            ]));
            let avail = inner_w.saturating_sub(2);
            let title = fit(&card.title, avail);
            lines.push(text(format!("  {title}"), MUTED));
            lines.push(Line::from(""));
        }
        lines
    }

    fn draw_graph(&mut self, frame: &mut Frame, area: Rect) {
        let gv = self.graph_model();
        let wide = area.width >= 100 && gv.mode != abacus_core::GRAPH_WHOLE;
        let (left, right) = if area.width >= 100 {
            let info_w = 36u16.min(area.width / 3);
            let left_w = area.width.saturating_sub(info_w + 1);
            (
                Rect::new(area.x, area.y, left_w, area.height),
                Some(Rect::new(area.x + left_w + 1, area.y, info_w, area.height)),
            )
        } else {
            (area, None)
        };
        let title = if gv.focus.is_empty() {
            "Graph · whole".to_string()
        } else {
            format!("Graph · {}", gv.focus)
        };
        let inner = pane(frame, left, &title, true);
        if wide {
            self.draw_graph_boxes(frame, inner, &gv);
        } else {
            let mut lines: Vec<Line<'static>> = Vec::new();
            if gv.mode == abacus_core::GRAPH_WHOLE {
                for layer in &gv.layers {
                    lines.push(section_line(format!("layer {}", layer.layer)));
                    for id in &layer.nodes {
                        if let Some(n) = gv.nodes.iter().find(|n| &n.id == id) {
                            lines.push(node_line(n, false, true));
                        }
                    }
                    lines.push(Line::from(""));
                }
                if lines.is_empty() {
                    lines.push(text("no blocking links", MUTED));
                }
            } else {
                let up: Vec<_> = gv
                    .outline
                    .iter()
                    .filter_map(|r| {
                        (r.side == abacus_core::OUTLINE_UP && r.depth == 1)
                            .then_some(r.node.as_ref())
                            .flatten()
                    })
                    .collect();
                let focus_nodes: Vec<_> = gv
                    .outline
                    .iter()
                    .filter_map(|r| {
                        (r.side == abacus_core::OUTLINE_FOCUS)
                            .then_some(r.node.as_ref())
                            .flatten()
                    })
                    .collect();
                let down: Vec<_> = gv
                    .outline
                    .iter()
                    .filter_map(|r| {
                        (r.side == abacus_core::OUTLINE_DOWN && r.depth == 1)
                            .then_some(r.node.as_ref())
                            .flatten()
                    })
                    .collect();
                lines.push(section_line("blocked by"));
                if up.is_empty() {
                    lines.push(text("  nothing", MUTED));
                } else {
                    for n in up {
                        lines.push(node_line(n, false, true));
                    }
                }
                lines.push(Line::from(""));
                for n in &focus_nodes {
                    let sel = gv.nodes.iter().position(|x| x.id == n.id) == Some(self.graph_sel);
                    lines.push(node_line(n, sel, false));
                }
                lines.push(Line::from(""));
                lines.push(section_line("blocks"));
                if down.is_empty() {
                    lines.push(text("  nothing", MUTED));
                } else {
                    for n in down {
                        lines.push(node_line(n, false, true));
                    }
                }
                lines.push(Line::from(""));
                lines.push(text(chain_line(&gv), TEXT));
                for c in &gv.cycles {
                    lines.push(text(format!("cycle {}", cycle_path(c)), AMBER));
                }
            }
            draw_lines(frame, inner, lines);
        }

        let Some(r_area) = right else { return };
        let rin = pane(frame, r_area, "Chain", false);
        let mut info_lines: Vec<Line<'static>> = Vec::new();
        info_lines.push(text(chain_line(&gv), TEXT));
        info_lines.push(Line::from(""));
        if gv.cycles.is_empty() {
            info_lines.push(text("no cycles", MUTED));
        } else {
            for c in &gv.cycles {
                info_lines.push(text(format!("cycle {}", cycle_path(c)), AMBER));
            }
        }
        info_lines.push(Line::from(""));
        info_lines.push(text(format!("blockers open: {}", gv.open_blockers), TEXT));
        info_lines.push(text(format!("freed when closed: {}", gv.unblocks), TEXT));
        info_lines.push(Line::from(""));
        for l in [
            "○ open ◐ active ● blocked",
            "■ closed ◇ deferred",
            "* longest chain · ~ cycle",
            "^ bottleneck · ! self-dep",
            "? blocker not in tracker",
            "═ focus · ┃ selected",
        ] {
            info_lines.push(faint(l));
        }
        draw_lines(frame, rin, info_lines);
    }

    fn draw_graph_boxes(&self, frame: &mut Frame, area: Rect, gv: &GraphView) {
        use std::collections::BTreeMap;
        let mut layers: BTreeMap<i64, Vec<&abacus_core::GraphNode>> = BTreeMap::new();
        for n in &gv.nodes {
            layers.entry(n.layer).or_default().push(n);
        }
        let mut lines: Vec<Line<'static>> = Vec::new();
        for nodes in layers.values() {
            // Each box is three rows tall; lay the boxes of one layer side by side.
            let mut rows: [Vec<Span<'static>>; 3] = [Vec::new(), Vec::new(), Vec::new()];
            let mut total_w = 0usize;
            let boxes: Vec<(usize, Vec<Span<'static>>)> = nodes
                .iter()
                .map(|n| {
                    let text_w = 1
                        + 1
                        + n.id.chars().count()
                        + 1
                        + n.title.chars().count();
                    let bw = (text_w + 4).clamp(18, area.width as usize);
                    (bw, node_box_spans(n))
                })
                .collect();
            for (i, (bw, _)) in boxes.iter().enumerate() {
                total_w += bw + if i == 0 { 0 } else { 2 };
            }
            let pad = (area.width as usize).saturating_sub(total_w) / 2;
            for (i, (bw, spans)) in boxes.into_iter().enumerate() {
                let _ = i;
                let top_ch = "═";
                let _ = top_ch;
                rows[0].push(seg(
                    format!("╔{}╗", "═".repeat(bw.saturating_sub(2))),
                    PINK,
                ));
                let mut mid: Vec<Span<'static>> = vec![seg("║ ", PINK)];
                mid.extend(spans);
                mid.push(seg(" ║", PINK));
                rows[1].extend(mid);
                rows[2].push(seg(
                    format!("╚{}╝", "═".repeat(bw.saturating_sub(2))),
                    PINK,
                ));
            }
            for row in rows {
                let mut v = vec![seg(" ".repeat(pad), TEXT)];
                v.extend(row);
                lines.push(Line::from(v));
            }
            lines.push(Line::from(""));
            // gofmt-style blank row: keep the layout simple and readable
        }
        draw_lines(frame, area, lines);
    }

    fn draw_insights(&mut self, frame: &mut Frame, area: Rect) {
        let Some(rep) = self.insights.clone() else {
            let inner = pane(frame, area, "Insights · graph analysis", true);
            draw_line(frame, inner, text("no graph insights yet", MUTED));
            return;
        };
        let inner = pane(frame, area, "Insights · graph analysis", true);
        let w = inner.width as usize;
        let mut lines: Vec<Line<'static>> = Vec::new();
        let c = self.view.counts();
        let bar_w = w.min(40);
        let mut live: Vec<(i64, char, tui_kit::ratatui::style::Color)> = Vec::new();
        for (n, ch, col) in [
            (c.open, '▒', BLUE),
            (c.in_progress, '█', GREEN),
            (c.blocked, '▓', RED),
            (c.deferred, '░', AMBER),
            (c.closed, '·', MUTED),
        ] {
            if n > 0 {
                live.push((n, ch, col));
            }
        }
        let total: i64 = live.iter().map(|x| x.0).sum();
        if bar_w > 0 && total > 0 {
            let cells = stack_cells(bar_w, &live);
            let mut spans: Vec<Span<'static>> = Vec::new();
            for ((_, ch, col), n) in live.iter().zip(cells) {
                spans.push(seg(std::iter::repeat_n(*ch, n).collect::<String>(), *col));
            }
            lines.push(Line::from(spans));
        }
        lines.push(Line::from(vec![
            seg(format!("{} tasks: ", c.total), TEXT),
            seg("▒", BLUE),
            seg(format!(" {} open  ", c.open), TEXT),
            seg("█", GREEN),
            seg(format!(" {} in progress  ", c.in_progress), TEXT),
            seg("▓", RED),
            seg(format!(" {} blocked  ", c.blocked), TEXT),
            seg("░", AMBER),
            seg(format!(" {} deferred  ", c.deferred), TEXT),
            seg("·", MUTED),
            seg(format!(" {} closed", c.closed), TEXT),
        ]));
        let cycles = rep.cycles.len();
        lines.push(text(
            format!(
                "{} actionable · {} blocked · {} cycle{} · ready {}",
                rep.total_actionable,
                rep.total_blocked,
                cycles,
                if cycles == 1 { "" } else { "s" },
                self.view.ready()
            ),
            MUTED,
        ));

        let id_w = {
            let mut m = 6usize;
            for id in rep
                .top_picks
                .iter()
                .map(|p| p.id.as_str())
                .chain(rep.blockers.iter().map(|p| p.id.as_str()))
                .chain(rep.bottlenecks.iter().map(|r| r.id.as_str()))
                .chain(rep.critical_path.iter().map(|r| r.id.as_str()))
                .chain(rep.influencers.iter().map(|r| r.id.as_str()))
            {
                m = m.max(id.chars().count().min(12));
            }
            m
        };
        let wide = w >= 50;
        let mut idx = 0usize;
        let add_row = |lines: &mut Vec<Line<'static>>,
                           idx: &mut usize,
                           id: &str,
                           title: &str,
                           status: &str,
                           right: String,
                           why: Option<&[String]>| {
            let sel = *idx == self.insight_sel;
            *idx += 1;
            let fixed = id_w + 1 + 1 + 1 + 1 + right.chars().count();
            let title_w = w.saturating_sub(2 + fixed).max(4);
            let title_fit = fit(title, title_w);
            let pad = title_w.saturating_sub(title_fit.chars().count());
            let id_fit = fit(id, id_w);
            let id_pad = id_w.saturating_sub(id_fit.chars().count());
            let mut spans = vec![
                seg(if sel { "▸ " } else { "  " }, if sel { PINK } else { MUTED }),
                seg(id_fit, if sel { PINK } else { TEXT }),
                seg(" ".repeat(id_pad), TEXT),
                seg(" ", TEXT),
                seg(status_glyph(status), status_color(status)),
                seg(" ", TEXT),
                seg(title_fit, if sel { PINK } else { TEXT }),
                seg(" ".repeat(pad), TEXT),
                seg(" ", TEXT),
                seg(right, MUTED),
            ];
            if sel {
                // Pad selected row to width, as Go's Selected style does.
                let used: usize = spans.iter().map(|s| s.content.chars().count()).sum();
                if used < w {
                    spans.push(seg(" ".repeat(w - used), PINK));
                }
            }
            lines.push(Line::from(spans));
            if sel
                && let Some(rs) = why
            {
                for reason in rs.iter().take(2) {
                    for l in tui_kit::wrap(&format!("why: {reason}"), w.saturating_sub(4), 6) {
                        lines.push(Line::from(seg(format!("    {l}"), MUTED)));
                    }
                }
            }
        };

        // Next picks
        lines.push(Line::from(vec![
            seg("Next picks", AMBER),
            seg(format!("  {}", rep.top_picks.len()), MUTED),
        ]));
        for p in &rep.top_picks {
            let title = if p.title.is_empty() {
                self.view.row(&p.id).map(|r| r.title).unwrap_or_default()
            } else {
                p.title.clone()
            };
            let status = self.view.row(&p.id).map(|r| r.status).unwrap_or_default();
            let right = if p.unblocks > 0 {
                if wide {
                    format!("unblocks {}", p.unblocks)
                } else {
                    format!("u{}", p.unblocks)
                }
            } else {
                String::new()
            };
            add_row(&mut lines, &mut idx, &p.id, &title, &status, right, Some(&p.reasons));
        }

        // Blockers to clear
        lines.push(Line::from(""));
        lines.push(Line::from(vec![
            seg("Blockers to clear", AMBER),
            seg(format!("  {}", rep.blockers.len()), MUTED),
        ]));
        for p in &rep.blockers {
            let title = if p.title.is_empty() {
                self.view.row(&p.id).map(|r| r.title).unwrap_or_default()
            } else {
                p.title.clone()
            };
            let status = self.view.row(&p.id).map(|r| r.status).unwrap_or_default();
            let right = if p.unblocks > 0 {
                if wide {
                    format!("unblocks {}", p.unblocks)
                } else {
                    format!("u{}", p.unblocks)
                }
            } else {
                String::new()
            };
            add_row(&mut lines, &mut idx, &p.id, &title, &status, right, None);
        }

        let add_ranked = |lines: &mut Vec<Line<'static>>,
                          idx: &mut usize,
                          name: &str,
                          rs: &[abacus_core::Ranked]| {
            lines.push(Line::from(""));
            lines.push(Line::from(vec![
                seg(name, AMBER),
                seg(format!("  {}", rs.len()), MUTED),
            ]));
            let top = rs.iter().map(|r| r.value).fold(0.0, f64::max);
            for r in rs {
                let row = self.view.row(&r.id);
                let status = row.as_ref().map(|x| x.status.clone()).unwrap_or_default();
                let title = row.as_ref().map(|x| x.title.clone()).unwrap_or_default();
                let metric = metric_text(r.value);
                let right = if wide {
                    format!("{} {:>5}", ins_bar(r.value, top), metric)
                } else {
                    format!("{:>5}", metric)
                };
                add_row(lines, idx, &r.id, &title, &status, right, None);
            }
        };
        add_ranked(&mut lines, &mut idx, "Bottlenecks: tasks many paths run through", &rep.bottlenecks);
        add_ranked(&mut lines, &mut idx, "Longest chain", &rep.critical_path);
        add_ranked(&mut lines, &mut idx, "Most depended on", &rep.influencers);

        if !rep.cycles.is_empty() {
            lines.push(Line::from(""));
            lines.push(Line::from(vec![
                seg("Cycles", AMBER),
                seg(format!("  {}", rep.cycles.len()), MUTED),
            ]));
            for c in &rep.cycles {
                let sel = idx == self.insight_sel;
                idx += 1;
                lines.push(Line::from(seg(
                    format!(
                        "{} {}",
                        if sel { "▸" } else { " " },
                        c.join(" → ")
                    ),
                    if sel { PINK } else { TEXT },
                )));
            }
        }
        if !rep.tracks.is_empty() {
            lines.push(Line::from(""));
            lines.push(Line::from(vec![
                seg("Parallel tracks", AMBER),
                seg(format!("  {}", rep.tracks.len()), MUTED),
            ]));
            for t in &rep.tracks {
                let sel = idx == self.insight_sel;
                idx += 1;
                lines.push(Line::from(seg(
                    format!(
                        "{} {}: {}",
                        if sel { "▸" } else { " " },
                        t.id,
                        t.items.join(" ")
                    ),
                    if sel { PINK } else { TEXT },
                )));
            }
        }

        let height = inner.height as usize;
        let total_lines = lines.len();
        let scroll = self.insight_scroll.min(total_lines.saturating_sub(1));
        let mut visible: Vec<Line<'static>> = lines.into_iter().skip(scroll).take(height).collect();
        if total_lines > height && scroll + height <= total_lines {
            let n = visible.len().saturating_sub(1).max(1);
            visible.truncate(n);
            let hidden = total_lines - scroll - n;
            visible.push(faint(format!("  ↕ +{hidden} more")));
        }
        draw_lines(frame, inner, visible);
    }

    fn toggle_view(&mut self) {
        self.mode = match self.mode {
            ViewMode::List => ViewMode::Kanban,
            ViewMode::Kanban => ViewMode::Graph,
            ViewMode::Graph => ViewMode::Insights,
            ViewMode::Insights => ViewMode::List,
        };
        self.cursor = 0;
        self.kanban_col = 0;
        self.graph_sel = 0;
        self.insight_scroll = 0;
    }

    fn fold_selected(&mut self, fold: bool) {
        if self.mode != ViewMode::List || !self.view.has_hierarchy() {
            return;
        }
        let id = if let Some(r) = self.tree_report() {
            r.rows.get(self.cursor).map(|x| x.row.id.clone())
        } else {
            None
        };
        let Some(id) = id else { return };
        let foldable = self.view.foldable();
        if foldable.contains(&id) {
            if fold {
                self.folded.insert(id);
            } else {
                self.folded.remove(&id);
            }
            self.clamp_cursor();
        }
    }
}

fn node_line(n: &abacus_core::GraphNode, selected: bool, indent: bool) -> Line<'static> {
    let lead = if selected {
        "▸ "
    } else if indent {
        "  "
    } else {
        ""
    };
    let mut spans: Vec<Span<'static>> = vec![
        seg(lead, if selected { PINK } else { MUTED }),
        seg(format!("{} ", status_glyph(&n.status)), status_color(&n.status)),
        seg(n.id.clone(), TEXT),
        seg(format!(" {}", n.title), TEXT),
    ];
    let mut flags = String::new();
    if n.on_chain {
        flags.push('*');
    }
    if n.in_cycle {
        flags.push('~');
    }
    if n.bottleneck {
        flags.push('^');
    }
    if n.self_dep {
        flags.push('!');
    }
    if !flags.is_empty() {
        spans.push(seg(format!(" {flags}"), AMBER));
    }
    Line::from(spans)
}

fn node_box_spans(n: &abacus_core::GraphNode) -> Vec<Span<'static>> {
    vec![
        seg(format!("{} ", status_glyph(&n.status)), status_color(&n.status)),
        seg(n.id.clone(), TEXT),
        seg(format!(" {}", n.title), TEXT),
    ]
}

fn chain_line(gv: &GraphView) -> String {
    if gv.chain.is_empty() {
        "longest chain: none".to_string()
    } else {
        format!("longest chain: {}", gv.chain.join(" → "))
    }
}

fn cycle_path(c: &[String]) -> String {
    if c.is_empty() {
        return String::new();
    }
    if c.first() == c.last() {
        c.join(" → ")
    } else {
        format!("{} → {}", c.join(" → "), c[0])
    }
}

fn window_slice(mut lines: Vec<Line<'static>>, cursor: usize, rows: usize) -> Vec<Line<'static>> {
    if rows == 0 || lines.len() <= rows {
        return lines;
    }
    let show = rows.saturating_sub(1).max(1);
    let start = if cursor >= show {
        (cursor + 1).saturating_sub(show)
    } else {
        0
    };
    let start = start.min(lines.len().saturating_sub(show));
    let hidden = lines.len().saturating_sub(start + show);
    let mut out: Vec<Line<'static>> = lines.drain(start..start + show).collect();
    if hidden > 0 {
        out.push(faint(format!("  ↕ +{hidden} more")));
    }
    out
}

fn stack_cells(w: usize, live: &[(i64, char, tui_kit::ratatui::style::Color)]) -> Vec<usize> {
    let n = live.len();
    let mut cells = vec![0usize; n];
    if n == 0 || w == 0 {
        return cells;
    }
    if w < n {
        let mut order: Vec<usize> = (0..n).collect();
        order.sort_by(|&a, &b| live[b].0.cmp(&live[a].0));
        for &i in order.iter().take(w) {
            cells[i] = 1;
        }
        return cells;
    }
    let total: i64 = live.iter().map(|x| x.0).sum();
    let extra = w - n;
    let mut rem = vec![0i64; n];
    let mut given = 0usize;
    for i in 0..n {
        cells[i] = 1 + (extra as i64 * live[i].0 / total) as usize;
        rem[i] = extra as i64 * live[i].0 % total;
        given += cells[i];
    }
    while given < w {
        let mut best = 0;
        for i in 0..n {
            if rem[i] > rem[best] {
                best = i;
            }
        }
        cells[best] += 1;
        rem[best] = -1;
        given += 1;
    }
    cells
}

fn ins_bar(v: f64, top: f64) -> String {
    let w = 5usize;
    let n = if top > 0.0 && v > 0.0 {
        ((v / top * w as f64).round() as i64).clamp(1, w as i64) as usize
    } else {
        0
    };
    format!("{}{}", "▰".repeat(n), "▱".repeat(w - n))
}

fn metric_text(v: f64) -> String {
    if v == v.trunc() && v.abs() < 1e6 {
        format!("{}", v as i64)
    } else if v.abs() < 10.0 {
        format!("{v:.2}")
    } else {
        format!("{v:.1}")
    }
}

fn md_lines(text_body: &str, w: usize) -> Vec<Line<'static>> {
    let mut out: Vec<Line<'static>> = Vec::new();
    let mut code = false;
    for raw in text_body.lines() {
        let line = raw.trim_end();
        let trimmed = line.trim();
        if trimmed.starts_with("```") {
            code = !code;
            continue;
        }
        if code {
            out.push(Line::from(seg(format!("  {line}"), BLUE)));
            continue;
        }
        if trimmed.is_empty() {
            if !out.last().is_some_and(|l| l.spans.is_empty()) {
                out.push(Line::from(""));
            }
            continue;
        }
        if let Some(h) = trimmed.strip_prefix('#') {
            let h = h.trim_start_matches('#').trim();
            for l in tui_kit::wrap(h, w, 3) {
                out.push(section_line(l));
            }
            continue;
        }
        if let Some(rest) = trimmed.strip_prefix("- ").or_else(|| trimmed.strip_prefix("* ")) {
            for (i, l) in tui_kit::wrap(rest, w.saturating_sub(2), 6).into_iter().enumerate() {
                out.push(Line::from(seg(
                    if i == 0 { format!("• {l}") } else { format!("  {l}") },
                    TEXT,
                )));
            }
            continue;
        }
        let clean = trimmed.replace("**", "").replace('`', "");
        for l in tui_kit::wrap(&clean, w, 8) {
            out.push(text(l, TEXT));
        }
    }
    while out.last().is_some_and(|l| l.spans.is_empty()) {
        out.pop();
    }
    out
}

impl Tab for TasksTab {
    fn id(&self) -> &'static str {
        "tasks"
    }

    fn title(&self) -> &'static str {
        "Tasks"
    }

    fn direct(&self) -> bool {
        true
    }

    fn draw(&mut self, frame: &mut Frame, area: Rect) {
        if area.height < 2 {
            return;
        }
        self.clamp_cursor();
        self.draw_view_strip(frame, area);
        match self.mode {
            ViewMode::List => {
                if area.height >= 2 {
                    let (left, right) = self.list_filter_text();
                    self.draw_filter_line(
                        frame,
                        Rect::new(area.x, area.y + 1, area.width, 1),
                        left,
                        right,
                    );
                }
                let body = Rect::new(area.x, area.y + 2, area.width, area.height.saturating_sub(2));
                self.draw_list(frame, body);
            }
            ViewMode::Kanban => {
                let rep = self.kanban_report();
                let hidden: i64 = rep.columns.iter().filter(|c| c.folded).map(|c| c.count).sum();
                let mut left = format!("group: {}", rep.group);
                if hidden > 0 {
                    left.push_str(&format!(" · closed {} hidden (Z)", hidden));
                }
                left.push_str(" · / to filter");
                let right = format!("{} of {}", rep.total, rep.total);
                self.draw_filter_line(
                    frame,
                    Rect::new(area.x, area.y + 1, area.width, 1),
                    left,
                    right,
                );
                let body = Rect::new(area.x, area.y + 2, area.width, area.height.saturating_sub(2));
                self.draw_kanban(frame, body);
            }
            ViewMode::Graph => {
                let gv = self.graph_model();
                let info = if gv.mode == abacus_core::GRAPH_WHOLE {
                    format!("whole · {} tasks · {} links", gv.total, gv.edges.len())
                } else {
                    format!("focus {} · depth {} · blocking links", gv.focus, gv.depth)
                };
                draw_line(
                    frame,
                    Rect::new(area.x, area.y + 1, area.width, 1),
                    text(info, MUTED),
                );
                let body = Rect::new(area.x, area.y + 2, area.width, area.height.saturating_sub(2));
                self.draw_graph(frame, body);
            }
            ViewMode::Insights => {
                let body = Rect::new(area.x, area.y + 1, area.width, area.height.saturating_sub(1));
                self.draw_insights(frame, body);
            }
        }
    }

    fn key(&mut self, key: KeyEvent) -> Flow {
        if key.modifiers.contains(KeyModifiers::CONTROL) {
            return Flow::Continue;
        }
        if self.editing {
            match key.code {
                KeyCode::Enter | KeyCode::Esc => {
                    self.editing = false;
                    self.cursor = 0;
                }
                KeyCode::Backspace => {
                    self.query.pop();
                    self.cursor = 0;
                }
                KeyCode::Char(c) => {
                    self.query.push(c);
                    self.cursor = 0;
                }
                _ => {}
            }
            return Flow::Continue;
        }
        match key.code {
            KeyCode::Char('v') => self.toggle_view(),
            KeyCode::Char('T') => {
                if self.mode == ViewMode::List {
                    self.flat = !self.flat;
                    self.cursor = 0;
                }
            }
            KeyCode::Char('f') => {
                self.preset = (self.preset + 1) % PRESETS.len();
                self.cursor = 0;
            }
            KeyCode::Char('s') => {
                self.sort = self.sort.next();
                self.cursor = 0;
            }
            KeyCode::Char('S') => {
                self.sort = self.sort.flip();
                self.cursor = 0;
            }
            KeyCode::Char('/') => {
                self.editing = true;
            }
            KeyCode::Char('Z') => {
                self.kanban_show_closed = !self.kanban_show_closed;
            }
            KeyCode::Char('h') => match self.mode {
                ViewMode::List => self.fold_selected(true),
                ViewMode::Kanban => self.kanban_col = self.kanban_col.saturating_sub(1),
                ViewMode::Graph => self.graph_sel = self.graph_sel.saturating_sub(1),
                ViewMode::Insights => self.insight_sel = self.insight_sel.saturating_sub(1),
            },
            KeyCode::Char('l') => match self.mode {
                ViewMode::List => self.fold_selected(false),
                ViewMode::Kanban => {
                    let n = self.kanban_report().columns.iter().filter(|c| !c.folded).count();
                    if self.kanban_col + 1 < n {
                        self.kanban_col += 1;
                        self.cursor = 0;
                    }
                }
                ViewMode::Graph => {
                    let n = self.graph_model().nodes.len();
                    if self.graph_sel + 1 < n {
                        self.graph_sel += 1;
                    }
                }
                ViewMode::Insights => {
                    if self.insight_sel + 1 < self.insight_rows_len() {
                        self.insight_sel += 1;
                    }
                }
            },
            KeyCode::Char('+') => {
                if self.mode == ViewMode::List {
                    self.folded = self.view.foldable().into_iter().collect();
                    self.cursor = 0;
                }
            }
            KeyCode::Char('-') => {
                if self.mode == ViewMode::List {
                    self.folded.clear();
                }
            }
            KeyCode::Char('g') => match self.mode {
                ViewMode::Graph => self.graph_whole = !self.graph_whole,
                ViewMode::Insights => self.mode = ViewMode::Graph,
                _ => {
                    self.graph_whole = false;
                    self.graph_focus = self.selected_list_id().unwrap_or_default();
                    self.mode = ViewMode::Graph;
                }
            },
            KeyCode::Char('[') => self.graph_depth = (self.graph_depth - 1).max(1),
            KeyCode::Char(']') => self.graph_depth = (self.graph_depth + 1).min(6),
            KeyCode::Enter => {
                self.narrow_detail = !self.narrow_detail;
            }
            KeyCode::Down | KeyCode::Char('j') => {
                let len = match self.mode {
                    ViewMode::List => self
                        .tree_report()
                        .map(|r| r.rows.len())
                        .unwrap_or_else(|| self.flat_rows().len()),
                    ViewMode::Kanban => self
                        .kanban_report()
                        .columns
                        .get(self.kanban_col)
                        .map(|c| c.cards.len())
                        .unwrap_or(0),
                    ViewMode::Graph => self.graph_model().nodes.len(),
                    ViewMode::Insights => self.insight_rows_len(),
                };
                if self.cursor + 1 < len {
                    self.cursor += 1;
                }
                if self.mode == ViewMode::Graph && self.graph_sel + 1 < len {
                    self.graph_sel += 1;
                }
                if self.mode == ViewMode::Insights && self.insight_sel + 1 < len {
                    self.insight_sel += 1;
                }
            }
            KeyCode::Up | KeyCode::Char('k') => {
                self.cursor = self.cursor.saturating_sub(1);
                if self.mode == ViewMode::Graph {
                    self.graph_sel = self.graph_sel.saturating_sub(1);
                }
                if self.mode == ViewMode::Insights {
                    self.insight_sel = self.insight_sel.saturating_sub(1);
                }
            }
            KeyCode::PageDown => {
                if self.mode == ViewMode::List {
                    self.detail_scroll = self.detail_scroll.saturating_add(8);
                } else if self.mode == ViewMode::Insights {
                    self.insight_scroll = self.insight_scroll.saturating_add(8);
                }
            }
            KeyCode::PageUp => {
                if self.mode == ViewMode::List {
                    self.detail_scroll = self.detail_scroll.saturating_sub(8);
                } else if self.mode == ViewMode::Insights {
                    self.insight_scroll = self.insight_scroll.saturating_sub(8);
                }
            }
            _ => {}
        }
        Flow::Continue
    }

    fn bindings_for(&self, _width: usize) -> Vec<Binding<()>> {
        let mut out = self.bindings();
        if self.mode == ViewMode::Kanban {
            out.retain(|b| !b.keys.contains(&"esc"));
        }
        out
    }

    fn bindings(&self) -> Vec<Binding<()>> {
        let mut out = match self.mode {
            ViewMode::List => vec![
                binding(&["/"], "/", "filter", "filter tasks"),
                binding(&["h", "l"], "h/l", "fold", "fold or unfold the selected epic"),
                binding(&["v"], "v", "view", "cycle list, kanban, graph, insights"),
                binding(&["s", "S"], "s/S", "sort", "next sort key; S reverses"),
                binding(&["enter"], "enter", "details", "toggle details"),
                binding(&["T"], "T", "tree/flat", "switch between tree and flat list"),
                binding(&["+", "-"], "+/-", "all", "fold or unfold all epics"),
                binding(&["f"], "f", "preset", "cycle quick filter"),
            ],
            ViewMode::Kanban => vec![
                binding(&["H", "L"], "H/L", "move card", "move card (read only in demo)"),
                binding(&["h", "l"], "h/l", "column", "previous or next column"),
                binding(&["j", "k"], "↑/↓", "move", "move between cards"),
                binding(&["enter"], "enter", "details", "toggle card details"),
                binding(&["s"], "s", "group", "group cards"),
                binding(&["Z"], "Z", "closed", "show or hide closed cards"),
                binding(&["g"], "g", "graph", "open the graph view"),
                binding(&["/"], "/", "filter", "filter cards"),
                binding(&["v"], "v", "view", "cycle list, kanban, graph, insights"),
                binding(&["esc"], "esc", "back", "back to list"),
            ],
            ViewMode::Graph => vec![
                binding(&["g"], "g", "whole", "toggle whole tracker graph"),
                binding(&["enter"], "enter", "open", "open the selected task"),
                binding(&["[" , "]"], "[ ]", "depth", "change neighborhood depth"),
                binding(&["j", "k"], "↑/↓", "move", "move between graph nodes"),
                binding(&["h", "l"], "h/l", "sibling", "previous or next node"),
                binding(&["v"], "v", "view", "cycle list, kanban, graph, insights"),
                binding(&["esc"], "esc", "back", "back to list"),
            ],
            ViewMode::Insights => vec![
                binding(&["v"], "v", "view", "cycle list, kanban, graph, insights"),
                binding(&["enter"], "enter", "open task", "open the selected task"),
                binding(&["g"], "g", "graph", "open the graph view"),
                binding(&["s", "S"], "s/S", "sort", "sort insights"),
                binding(&["j", "k"], "↑/↓", "move", "move between insights rows"),
                binding(&["n"], "n", "new", "new task"),
                binding(&["o"], "o", "full view", "full view"),
                binding(&["r"], "r", "refresh", "refresh insights"),
            ],
        };
        out.push(binding(&["d"], "d", "describe", "describe the selected task"));
        out.push(binding(&["y"], "y", "json", "show the selected task as JSON"));
        out
    }

    fn header_right(&self) -> Vec<Span<'static>> {
        vec![seg(
            format!("{} tasks · {} ready", self.view.total(), self.view.ready()),
            MUTED,
        )]
    }
}
