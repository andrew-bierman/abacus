//! The cockpit shell: header with domain tabs, footer key hints, `?` help,
//! `q` to quit, and the global tab keys. Tabs are supplied by the caller
//! (see [`crate::Tab`]); the shell holds no domain logic.

use tui_kit::ratatui::Frame;
use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent, KeyModifiers};
use tui_kit::ratatui::layout::Rect;
use tui_kit::ratatui::style::{Modifier, Style};
use tui_kit::ratatui::text::{Line, Span};
use tui_kit::ratatui::widgets::{Paragraph, Tabs};
use tui_kit::{
    App, Binding, FAINT, Flow, MUTED, PINK, RAISED, Row, TEXT, bold, fit, is_narrow, line,
    rule, seg, sidebar_width,
};
use tui_kit::layout::paint;
use unicode_width::UnicodeWidthStr;

use crate::render::{draw_rule, draw_strip};
use crate::Tab;

/// A binding whose action is only its display text.
const fn binding(keys: &'static [&'static str], show: &'static str, short: &'static str, help: &'static str) -> Binding<()> {
    Binding {
        action: (),
        keys,
        show,
        short,
        help,
    }
}

/// Global keys, in footer/help order. Tab-specific keys come from the tab.
pub const GLOBAL: &[Binding<()>] = &[
    binding(&["tab", "right"], "tab/→", "next tab", "next domain tab"),
    binding(&["shift+tab", "left"], "shift+tab/←", "prev tab", "previous domain tab"),
    binding(&["1", "2", "3", "4", "5", "6"], "1-6", "jump to tab", "jump to a domain tab"),
    binding(&["?"], "?", "help", "full help overlay"),
    binding(&["q", "ctrl+c"], "q", "quit", "quit"),
];

pub struct Cockpit {
    tabs: Vec<Box<dyn Tab>>,
    active: usize,
    demo: bool,
    help: bool,
    help_scroll: usize,
    fleet_summary: Option<String>,
}

impl Cockpit {
    /// `initial` is an index into `tabs`; out of range falls back to 0.
    pub fn new(tabs: Vec<Box<dyn Tab>>, initial: usize, demo: bool) -> Self {
        let active = initial.min(tabs.len().saturating_sub(1));
        Cockpit {
            tabs,
            active,
            demo,
            help: false,
            help_scroll: 0,
            fleet_summary: None,
        }
    }

    /// Pin a fleet summary (e.g. `fleet · 14 tasks · 3 ready`) to the right
    /// of the header across every tab, as the Go cockpit does.
    pub fn with_fleet_summary(mut self, summary: impl Into<String>) -> Self {
        self.fleet_summary = Some(summary.into());
        self
    }

    pub fn active_index(&self) -> usize {
        self.active
    }

    pub fn active_id(&self) -> Option<&'static str> {
        self.tabs.get(self.active).map(|t| t.id())
    }

    /// Open with the help overlay up (the `doctor`/`diagnostics` stand-in).
    pub fn doctor(mut self) -> Self {
        self.help = true;
        self
    }

    fn next(&mut self) {
        if !self.tabs.is_empty() {
            self.active = (self.active + 1) % self.tabs.len();
        }
    }

    fn prev(&mut self) {
        if !self.tabs.is_empty() {
            self.active = self.active.checked_sub(1).unwrap_or(self.tabs.len() - 1);
        }
    }

    fn header_right_spans(&self) -> Vec<Span<'static>> {
        let mut right: Vec<Span<'static>> = Vec::new();
        if let Some(summary) = &self.fleet_summary {
            right.push(seg(summary.clone(), MUTED));
        } else if let Some(tab) = self.tabs.get(self.active) {
            right.extend(tab.header_right());
        }
        if self.demo && right.is_empty() {
            right.push(seg("demo", FAINT));
        }
        right
    }

    fn draw_header(&self, frame: &mut Frame, area: Rect) {
        let right = self.header_right_spans();
        let right_w: usize = right.iter().map(|s| s.content.width()).sum();
        let tabs_w: usize = self
            .tabs
            .iter()
            .map(|t| t.title().chars().count())
            .sum::<usize>()
            + 2 * self.tabs.len().saturating_sub(1);
        let brand_w = 9u16.min(area.width);
        let show_right = right_w > 0
            && brand_w as usize + tabs_w + right_w + 2 <= area.width as usize;
        let right_w = if show_right { right_w } else { 0 };
        let left_w = area.width.saturating_sub(brand_w + right_w as u16 + u16::from(show_right));
        if brand_w > 0 {
            let brand = Paragraph::new(Line::from(vec![bold("abacus", TEXT), seg("   ", TEXT)]))
                .style(Style::new().bg(RAISED));
            frame.render_widget(brand, Rect::new(area.x, area.y, brand_w, 1));
        }
        let titles: Vec<Span<'static>> = self.tabs.iter().map(|t| seg(t.title(), MUTED)).collect();
        let tabs = Tabs::new(titles)
            .select(self.active)
            .style(Style::new().fg(MUTED).bg(RAISED))
            .highlight_style(Style::new().fg(PINK).add_modifier(Modifier::BOLD).bg(RAISED))
            .divider(seg("  ", TEXT))
            .padding("", "");
        frame.render_widget(tabs, Rect::new(area.x + brand_w, area.y, left_w, 1));
        if show_right {
            let summary = Paragraph::new(Line::from(right))
                .alignment(tui_kit::ratatui::layout::Alignment::Right)
                .style(Style::new().bg(RAISED));
            frame.render_widget(
                summary,
                Rect::new(
                    area.x + area.width - right_w as u16 - 1,
                    area.y,
                    right_w as u16 + 1,
                    1,
                ),
            );
        }
    }

    fn footer_line(&self, width: usize) -> String {
        let mut parts: Vec<String> = vec!["? help".into(), "q quit".into()];
        let mut own = self
            .tabs
            .get(self.active)
            .map(|t| t.bindings_for(width))
            .unwrap_or_default()
            .into_iter()
            .filter(|b| b.show != "?" && b.show != "q")
            .collect::<Vec<_>>();
        if width < 100 {
            // Stacked layout: enter and esc are the only way to the detail and
            // back, so the shell names them before the navigation keys.
            let (drill, rest): (Vec<_>, Vec<_>) = own
                .into_iter()
                .partition(|b| b.show == "enter" || b.show == "esc");
            own = rest;
            for b in drill {
                parts.push(format!("{} {}", b.show, b.short));
            }
            parts.push("tab/→ next tab".into());
            parts.push(": command".into());
            for b in own {
                parts.push(format!("{} {}", b.show, b.short));
            }
        } else {
            parts.push("tab/→ next tab".into());
            parts.push(": command".into());
            for b in own {
                parts.push(format!("{} {}", b.show, b.short));
            }
        }
        // Greedy hint fit: keep whole hints and end with an ellipsis, as Go does.
        let mut out = String::new();
        for (i, part) in parts.iter().enumerate() {
            let sep = if i == 0 { "" } else { " · " };
            let more = i + 1 < parts.len();
            let reserve = if more { 2 } else { 0 };
            if out.chars().count() + sep.chars().count() + part.chars().count() + reserve > width {
                if out.is_empty() {
                    return fit(part, width);
                }
                return format!("{out} …");
            }
            out.push_str(sep);
            out.push_str(part);
        }
        out
    }

    fn help_rows(&self, w: usize) -> Vec<Row> {
        let mut out = vec![line(bold("Keys", TEXT)), rule(w)];
        if let Some(tab) = self.tabs.get(self.active) {
            let tab_bindings = tab.bindings();
            if !tab_bindings.is_empty() {
                out.push(line(bold(format!("  {} keys", tab.title()), FAINT)));
                for b in &tab_bindings {
                    if !b.help.is_empty() {
                        out.push(Row::new(vec![
                            bold(format!("  {:<13}", b.show), PINK),
                            seg(b.help, TEXT),
                        ]));
                    }
                }
            }
        }
        out.push(line(bold("  Everywhere", FAINT)));
        for b in GLOBAL {
            if !b.help.is_empty() {
                out.push(Row::new(vec![
                    bold(format!("  {:<13}", b.show), PINK),
                    seg(b.help, TEXT),
                ]));
            }
        }
        out
    }

    fn draw_help(&self, frame: &mut Frame, area: Rect) {
        let rows = self.help_rows(area.width as usize);
        let skip = self.help_scroll.min(rows.len().saturating_sub(1));
        let visible: Vec<Row> = rows.into_iter().skip(skip).collect();
        paint(frame, area, &visible, tui_kit::BG);
    }
}

impl App for Cockpit {
    fn draw(&mut self, frame: &mut Frame) {
        let area = frame.area();
        if area.height < 3 || area.width == 0 {
            return;
        }
        self.draw_header(frame, Rect::new(area.x, area.y, area.width, 1));
        draw_rule(frame, Rect::new(area.x, area.y + 1, area.width, 1));
        let footer_area = Rect::new(area.x, area.y + area.height - 1, area.width, 1);
        let footer_text = self.footer_line(area.width as usize);
        draw_strip(frame, footer_area, vec![seg(footer_text, MUTED)], RAISED);
        let body = Rect::new(area.x, area.y + 2, area.width, area.height - 3);
        if self.help {
            self.draw_help(frame, body);
            return;
        }
        let Some(tab) = self.tabs.get_mut(self.active) else {
            draw_strip(
                frame,
                body,
                vec![seg("No tabs.", MUTED)],
                tui_kit::BG,
            );
            return;
        };
        if tab.direct() {
            tab.draw(frame, body);
            return;
        }
        // Legacy sidebar/detail path for tabs not yet migrated.
        let view = tab.render(area.width, area.height);
        let narrow = is_narrow(area.width);
        if !narrow || !view.show_detail {
            let width = if narrow { area.width } else { sidebar_width(area.width) };
            paint(
                frame,
                Rect::new(body.x, body.y, width, body.height),
                &view.sidebar.rows(body.height as usize),
                tui_kit::SIDEBAR,
            );
        }
        if !narrow || view.show_detail {
            let pane = Rect::new(body.x + sidebar_width(area.width), body.y, area.width - sidebar_width(area.width), body.height);
            let skip = view.scroll.min(view.detail.len().saturating_sub(1));
            let mut rows = vec![Row::default()];
            for mut row in view.detail.into_iter().skip(skip) {
                row.left.insert(0, seg("  ", TEXT));
                rows.push(row);
            }
            paint(frame, pane, &rows, tui_kit::BG);
        }
    }

    fn key(&mut self, key: KeyEvent) -> Flow {
        if self.help {
            match key.code {
                KeyCode::Char('?') | KeyCode::Esc => {
                    self.help = false;
                    self.help_scroll = 0;
                }
                KeyCode::Char('q') => return Flow::Exit,
                KeyCode::Char('c') if key.modifiers.contains(KeyModifiers::CONTROL) => {
                    return Flow::Exit;
                }
                KeyCode::Char('j') | KeyCode::Down => self.help_scroll += 1,
                KeyCode::Char('k') | KeyCode::Up => self.help_scroll = self.help_scroll.saturating_sub(1),
                KeyCode::PageDown => self.help_scroll += 10,
                KeyCode::PageUp => self.help_scroll = self.help_scroll.saturating_sub(10),
                _ => {}
            }
            return Flow::Continue;
        }
        match key.code {
            KeyCode::Char('q') => return Flow::Exit,
            KeyCode::Char('c') if key.modifiers.contains(KeyModifiers::CONTROL) => {
                return Flow::Exit;
            }
            KeyCode::Char('?') => {
                self.help = true;
                self.help_scroll = 0;
            }
            KeyCode::Tab | KeyCode::Right => self.next(),
            KeyCode::BackTab | KeyCode::Left => self.prev(),
            KeyCode::Char(c @ '1'..='6') => {
                let idx = (c as usize - '1' as usize).min(self.tabs.len().saturating_sub(1));
                if idx < self.tabs.len() {
                    self.active = idx;
                }
            }
            _ => {
                if let Some(tab) = self.tabs.get_mut(self.active) {
                    return tab.key(key);
                }
            }
        }
        Flow::Continue
    }

    fn tick(&mut self) -> Flow {
        if let Some(tab) = self.tabs.get_mut(self.active) {
            tab.tick()
        } else {
            Flow::Continue
        }
    }
}

/// The six domain tabs, in header order.
pub const TAB_IDS: [&str; 7] = ["board", "tasks", "leases", "queues", "agents", "factory", "cards"];

/// Index of `name` in [`TAB_IDS`], case-insensitively, or `None` for an
/// unknown tab. `doctor` and `diagnostics` open the first tab (Board) with
/// the help overlay up, standing in for Settings > Doctor until it lands.
pub fn tab_index(name: &str) -> Option<usize> {
    let lower = name.to_lowercase();
    if lower == "doctor" || lower == "diagnostics" {
        return Some(0);
    }
    TAB_IDS.iter().position(|id| *id == lower)
}
