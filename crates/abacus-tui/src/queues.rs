//! The Queues tab: supervised runs, the waiting queue, attention and history.

use abacus_core::{QueueRun, QueuesReport, WorkspaceItem, WorkspaceReport, demo_workspace, queues_report};
use tui_kit::ratatui::Frame;
use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent};
use tui_kit::ratatui::layout::Rect;
use tui_kit::ratatui::style::Style;
use tui_kit::ratatui::text::{Line, Span};
use tui_kit::{Binding, Flow, MUTED, PINK, TEXT};
use unicode_width::UnicodeWidthStr;

use crate::Tab;
use crate::render::{draw_lines, pane, run_glyph, split_panes};

pub struct QueuesTab {
    report: QueuesReport,
    workspace: WorkspaceReport,
    cursor: usize,
    scroll: usize,
    narrow: bool,
    drilled: bool,
}

impl QueuesTab {
    pub fn demo() -> Self {
        let report = queues_report();
        let items: Vec<WorkspaceItem> = report
            .runs
            .iter()
            .map(|r| WorkspaceItem {
                kind: "run".into(),
                id: r.issue.clone(),
                host: r.machine.clone(),
            })
            .collect();
        let workspace = demo_workspace(&items);
        QueuesTab {
            report,
            workspace,
            cursor: 0,
            scroll: 0,
            narrow: false,
            drilled: false,
        }
    }

    fn run_item(run: &QueueRun) -> WorkspaceItem {
        WorkspaceItem {
            kind: "run".into(),
            id: run.issue.clone(),
            host: run.machine.clone(),
        }
    }

    fn list_lines(&self, width: usize) -> Vec<Line<'static>> {
        let r = &self.report;
        let mut out: Vec<Line<'static>> = Vec::new();
        if r.runs.is_empty() {
            out.push(Line::from(Span::styled("no runs yet", Style::new().fg(MUTED))));
        } else {
            let issue_w = r.runs.iter().map(|x| x.issue.width()).max().unwrap_or(1);
            let state_cell = |x: &QueueRun| {
                let state = if x.state.is_empty() { "-" } else { &x.state };
                format!("{} {}", run_glyph(&x.state), state)
            };
            let state_w = r.runs.iter().map(|x| state_cell(x).width()).max().unwrap_or(1);
            let any_stalled = r.runs.iter().any(|x| x.stalled);
            let flag_w = if any_stalled { 9 } else { 0 };
            let phase_w = r
                .runs
                .iter()
                .map(|x| if x.phase.is_empty() { 1 } else { x.phase.width() })
                .max()
                .unwrap_or(1);
            let machine_w = r
                .runs
                .iter()
                .map(|x| if x.machine.is_empty() { 1 } else { x.machine.width() })
                .max()
                .unwrap_or(1);
            let workflow_w = r
                .runs
                .iter()
                .map(|x| if x.workflow.is_empty() { 1 } else { x.workflow.width() })
                .max()
                .unwrap_or(1);
            for (i, run) in r.runs.iter().enumerate() {
                let selected = i == self.cursor;
                let marker = if selected { "▸ " } else { "  " };
                let flag = if run.stalled {
                    if selected {
                        "(stalled)".to_string()
                    } else {
                        " stalled ".to_string()
                    }
                } else {
                    String::new()
                };
                let phase = if run.phase.is_empty() { "-" } else { &run.phase };
                let machine = if run.machine.is_empty() { "-" } else { &run.machine };
                let workflow = if run.workflow.is_empty() { "-" } else { &run.workflow };
                let last = if run.last_event_age.is_empty() { "-" } else { &run.last_event_age };
                let mut line = format!(
                    "{marker}{:<issue_w$}  {:<state_w$}  ",
                    run.issue,
                    state_cell(run),
                );
                if any_stalled {
                    line.push_str(&format!("{flag:<flag_w$}  "));
                }
                line.push_str(&format!(
                    "{phase:<phase_w$}  {machine:<machine_w$}  {workflow:<workflow_w$}  {last}"
                ));
                let line = fit_line(line, width);
                let style = if selected {
                    Style::new().fg(PINK)
                } else {
                    Style::new().fg(TEXT)
                };
                out.push(Line::from(Span::styled(line, style)));
            }
        }
        if !r.queue.is_empty() {
            let id_w = r.queue.iter().map(|q| q.id.width()).max().unwrap_or(1);
            out.push(Line::default());
            out.push(Line::from(Span::styled(
                format!("Queue {}", r.queue.len()),
                Style::new().fg(TEXT),
            )));
            for q in &r.queue {
                let state = if q.blocked {
                    format!(" {:<7} ", "blocked")
                } else {
                    "ready".to_string()
                };
                out.push(Line::from(Span::styled(
                    fit_line(
                        format!(
                            "  {:<id_w$}  {:<9}  {}",
                            q.id, state, q.title
                        ),
                        width,
                    ),
                    Style::new().fg(if q.blocked { MUTED } else { TEXT }),
                )));
            }
        }
        if !r.attention.is_empty() {
            let issue_w = r.attention.iter().map(|a| a.issue.width()).max().unwrap_or(1);
            let reason_w = r.attention.iter().map(|a| a.reason.width()).max().unwrap_or(1);
            out.push(Line::default());
            out.push(Line::from(Span::styled(
                format!("Needs attention {}", r.attention.len()),
                Style::new().fg(TEXT),
            )));
            for a in &r.attention {
                out.push(Line::from(Span::styled(
                    fit_line(
                        format!(
                            "  {:<issue_w$}  {:<reason_w$}  {}",
                            a.issue, a.reason, a.detail
                        ),
                        width,
                    ),
                    Style::new().fg(TEXT),
                )));
            }
        }
        out
    }

    fn detail_lines(&self, run: &QueueRun) -> Vec<Line<'static>> {
        let field = |label: &str, value: &str| {
            Line::from(vec![
                Span::styled(format!("{label:<11}"), Style::new().fg(MUTED)),
                Span::styled(
                    if value.is_empty() { "-".to_string() } else { value.to_string() },
                    Style::new().fg(TEXT),
                ),
            ])
        };
        let state = if run.state.is_empty() { "-" } else { &run.state };
        let head = if run.stalled {
            format!("{}  {state}  stalled", run.issue)
        } else {
            format!("{}  {state}", run.issue)
        };
        let attempt = run.attempt.to_string();
        let mut out = vec![
            Line::from(Span::styled(head, Style::new().fg(TEXT))),
            Line::default(),
            field("phase", &run.phase),
            field("workflow", &run.workflow),
            field("session", &run.session),
            field("attempt", &attempt),
            field("machine", &run.machine),
            field("actor", &run.actor),
            field("last event", &run.last_event_age),
        ];
        let item = Self::run_item(run);
        let (placed, cands) = self.workspace.for_item(&item);
        if let Some(p) = placed {
            out.push(Line::default());
            let where_text = if p.label.is_empty() { &p.session } else { &p.label };
            out.push(field("where", where_text));
            if !p.host.is_empty() {
                out.push(field("host", &p.host));
            }
            if !p.session.is_empty() && p.session != p.label {
                out.push(field("session", &p.session));
            }
            if !p.tab.is_empty() {
                out.push(field("tab", &p.tab));
            }
            let word = match p.r#match.as_str() {
                "exact" => "exact",
                "label" => "by label",
                "host-not-configured" => "machine not configured",
                other => other,
            };
            out.push(field("match", word));
        } else if !cands.is_empty() {
            out.push(Line::default());
            out.push(field("where", &format!("ambiguous: {} claim it", cands.len())));
            for c in cands {
                let where_text = if c.label.is_empty() { &c.session } else { &c.label };
                out.push(Line::from(Span::styled(
                    format!("  {where_text}"),
                    Style::new().fg(TEXT),
                )));
            }
        }
        for a in &self.report.attention {
            if a.issue == run.issue {
                out.push(Line::default());
                out.push(Line::from(Span::styled(
                    format!("needs attention: {}", a.reason),
                    Style::new().fg(tui_kit::AMBER),
                )));
                out.push(Line::from(Span::styled(
                    format!("  {}", a.detail),
                    Style::new().fg(TEXT),
                )));
            }
        }
        out
    }
}

fn fit_line(mut line: String, width: usize) -> String {
    if line.width() > width {
        line = tui_kit::fit(&line, width);
    }
    line
}

impl Tab for QueuesTab {
    fn id(&self) -> &'static str {
        "queues"
    }

    fn title(&self) -> &'static str {
        "Queues"
    }

    fn direct(&self) -> bool {
        true
    }

    fn draw(&mut self, frame: &mut Frame, area: Rect) {
        self.cursor = self.cursor.min(self.report.runs.len().saturating_sub(1));
        let mut title = format!("Runs {}", self.report.runs.len());
        if self.report.runs.is_empty() {
            title = "Queues".into();
        }
        if self.report.header.reason.contains("demo data") {
            title.push_str(" · demo data");
        }
        let (left, right) = split_panes(area);
        self.narrow = right.is_none();
        if self.narrow && self.drilled {
            let inner = pane(frame, left, "Run", true);
            if let Some(run) = self.report.runs.get(self.cursor) {
                draw_lines(frame, inner, self.detail_lines(run));
            }
            return;
        }
        let inner = pane(frame, left, &title, true);
        let width = inner.width as usize;
        let mut lines = self.list_lines(width);
        let skip = self.scroll.min(lines.len().saturating_sub(1));
        lines = lines.split_off(skip.min(lines.len()));
        draw_lines(frame, inner, lines);
        if let Some(right) = right {
            let inner = pane(frame, right, "Run", false);
            if let Some(run) = self.report.runs.get(self.cursor) {
                draw_lines(frame, inner, self.detail_lines(run));
            }
        }
    }

    fn render(&mut self, _w: u16, _h: u16) -> crate::TabView {
        crate::TabView::default()
    }

    fn key(&mut self, key: KeyEvent) -> Flow {
        match key.code {
            KeyCode::Char('j') | KeyCode::Down => {
                if self.cursor + 1 < self.report.runs.len() {
                    self.cursor += 1;
                }
            }
            KeyCode::Char('k') | KeyCode::Up => self.cursor = self.cursor.saturating_sub(1),
            KeyCode::PageDown => self.scroll = self.scroll.saturating_add(8),
            KeyCode::PageUp => self.scroll = self.scroll.saturating_sub(8),
            KeyCode::Enter if self.narrow => self.drilled = true,
            KeyCode::Esc => self.drilled = false,
            _ => {}
        }
        Flow::Continue
    }

    fn bindings(&self) -> Vec<Binding<()>> {
        let b = |keys: &'static [&'static str], show: &'static str, short: &'static str, help: &'static str| {
            Binding { action: (), keys, show, short, help }
        };
        vec![
            b(&["j", "down"], "↑/↓", "move", "move between runs"),
            b(&["enter"], "enter", "details", "show the run detail"),
            b(&["esc"], "esc", "back", "back to the runs list"),
            b(&["/"], "/", "filter", "filter runs and queue rows"),
            b(&["o"], "o", "open session", "open the run's session"),
        ]
    }

    fn bindings_for(&self, width: usize) -> Vec<Binding<()>> {
        let b = |keys: &'static [&'static str], show: &'static str, short: &'static str, help: &'static str| {
            Binding { action: (), keys, show, short, help }
        };
        let mut out = vec![b(&["j", "down"], "↑/↓", "move", "move between runs")];
        if width < 100 && !self.drilled && !self.report.runs.is_empty() {
            out.push(b(&["enter"], "enter", "details", "show the run detail"));
        }
        if self.drilled {
            out.push(b(&["esc"], "esc", "back", "back to the runs list"));
        }
        out.push(b(&["/"], "/", "filter", "filter runs and queue rows"));
        out.push(b(&["o"], "o", "open session", "open the run's session"));
        out
    }
}
