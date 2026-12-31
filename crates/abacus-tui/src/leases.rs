//! The Leases tab: held, stale and free leases, with workspace placements.

use abacus_core::{Lease, LeasesReport, WorkspaceItem, WorkspaceReport, demo_workspace, leases_report};
use tui_kit::ratatui::Frame;
use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent};
use tui_kit::ratatui::layout::Rect;
use tui_kit::ratatui::style::Style;
use tui_kit::ratatui::text::{Line, Span};
use tui_kit::{Binding, Flow, MUTED, PINK, TEXT};
use unicode_width::UnicodeWidthStr;

use crate::Tab;
use crate::render::{draw_lines, pane, split_panes};

pub struct LeasesTab {
    report: LeasesReport,
    workspace: WorkspaceReport,
    cursor: usize,
    scroll: usize,
    narrow: bool,
    drilled: bool,
}

impl LeasesTab {
    pub fn demo() -> Self {
        let report = leases_report();
        let items: Vec<WorkspaceItem> = report
            .leases
            .iter()
            .map(|l| WorkspaceItem::new("lease", &l.resource))
            .collect();
        let workspace = demo_workspace(&items);
        LeasesTab {
            report,
            workspace,
            cursor: 0,
            scroll: 0,
            narrow: false,
            drilled: false,
        }
    }

    fn item(lease: &Lease) -> WorkspaceItem {
        WorkspaceItem::new("lease", &lease.resource)
    }

    fn list_lines(&self, width: usize) -> Vec<Line<'static>> {
        let leases = &self.report.leases;
        if leases.is_empty() {
            return vec![Line::from(Span::styled("no leases held", Style::new().fg(MUTED)))];
        }
        let state_w = leases.iter().map(|l| l.state.width()).max().unwrap_or(0).max(4) + 2;
        let res_w = leases.iter().map(|l| l.resource.width()).max().unwrap_or(0);
        let mut out = Vec::new();
        for (i, l) in leases.iter().enumerate() {
            let marker = if i == self.cursor { "▸ " } else { "  " };
            let badge = format!(" {:<w$} ", l.state, w = state_w - 2);
            let holder = l.holder.as_str();
            let expiry = l.expires_at.as_str();
            let prefix = format!(
                "{marker}{badge}  {:<res_w$}  {holder}",
                l.resource,
            );
            let mut line = prefix;
            if !expiry.is_empty() {
                let pad = width.saturating_sub(line.width() + expiry.width());
                if pad > 0 {
                    line.push_str(&" ".repeat(pad));
                }
                line.push_str(expiry);
            }
            let style = if i == self.cursor {
                Style::new().fg(PINK)
            } else {
                Style::new().fg(TEXT)
            };
            out.push(Line::from(Span::styled(line, style)));
        }
        out
    }

    fn detail_lines(&self, lease: &Lease) -> Vec<Line<'static>> {
        let item = Self::item(lease);
        let field = |label: &str, value: &str| {
            Line::from(vec![
                Span::styled(format!("{label:<12}"), Style::new().fg(MUTED)),
                Span::styled(
                    if value.is_empty() { "-".to_string() } else { value.to_string() },
                    Style::new().fg(TEXT),
                ),
            ])
        };
        let holder_label = if lease.state == "stale" {
            "last holder"
        } else {
            "holder"
        };
        let mut out = vec![
            Line::from(Span::styled(
                format!(
                    "{}  {}",
                    if lease.resource.is_empty() { "-" } else { &lease.resource },
                    lease.state
                ),
                Style::new().fg(TEXT),
            )),
            Line::default(),
            field(holder_label, &lease.holder),
            field("expires", &lease.expires_at),
        ];
        let (placed, cands) = self.workspace.for_item(&item);
        out.push(Line::default());
        if let Some(p) = placed {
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
            out.push(field("where", &format!("ambiguous: {} claim it", cands.len())));
            for c in cands {
                let where_text = if c.label.is_empty() { &c.session } else { &c.label };
                let mut line = format!("  {where_text}");
                if !c.host.is_empty() {
                    line.push_str(&format!(" @ {}", c.host));
                }
                out.push(Line::from(Span::styled(line, Style::new().fg(TEXT))));
            }
        } else {
            out.push(Line::from(vec![
                Span::styled(format!("{:<12}", "where"), Style::new().fg(MUTED)),
                Span::styled("not placed", Style::new().fg(MUTED)),
            ]));
        }
        out
    }
}

impl Tab for LeasesTab {
    fn id(&self) -> &'static str {
        "leases"
    }

    fn title(&self) -> &'static str {
        "Leases"
    }

    fn direct(&self) -> bool {
        true
    }

    fn draw(&mut self, frame: &mut Frame, area: Rect) {
        self.cursor = self.cursor.min(self.report.leases.len().saturating_sub(1));
        let title = format!("Leases · {}", self.report.header.summary);
        let (left, right) = split_panes(area);
        self.narrow = right.is_none();
        if self.narrow && self.drilled {
            let inner = pane(frame, left, "Lease", true);
            if let Some(lease) = self.report.leases.get(self.cursor) {
                draw_lines(frame, inner, self.detail_lines(lease));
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
            let inner = pane(frame, right, "Lease", false);
            if let Some(lease) = self.report.leases.get(self.cursor) {
                draw_lines(frame, inner, self.detail_lines(lease));
            }
        }
    }

    fn render(&mut self, _w: u16, _h: u16) -> crate::TabView {
        crate::TabView::default()
    }

    fn key(&mut self, key: KeyEvent) -> Flow {
        match key.code {
            KeyCode::Char('j') | KeyCode::Down => {
                if self.cursor + 1 < self.report.leases.len() {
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
            b(&["j", "down"], "↑/↓", "move", "move between leases"),
            b(&["enter"], "enter", "details", "show the lease detail"),
            b(&["esc"], "esc", "back", "back to the leases list"),
            b(&["w"], "w", "workspace", "open the lease in its workspace"),
        ]
    }

    fn bindings_for(&self, width: usize) -> Vec<Binding<()>> {
        let b = |keys: &'static [&'static str], show: &'static str, short: &'static str, help: &'static str| {
            Binding { action: (), keys, show, short, help }
        };
        let mut out = vec![b(&["j", "down"], "↑/↓", "move", "move between leases")];
        if width < 100 && !self.drilled && !self.report.leases.is_empty() {
            out.push(b(&["enter"], "enter", "details", "show the lease detail"));
        }
        if self.drilled {
            out.push(b(&["esc"], "esc", "back", "back to the leases list"));
        }
        out.push(b(&["w"], "w", "workspace", "open the lease in its workspace"));
        out
    }
}
