//! The cockpit shell: header with domain tabs, footer key hints, `?` help,
//! `q` to quit, and the global tab keys. Tabs are supplied by the caller
//! (see [`crate::Tab`]); the shell holds no domain logic.

use tui_kit::ratatui::Frame;
use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent, KeyModifiers};
use tui_kit::ratatui::layout::Rect;
use tui_kit::ratatui::text::Span;
use tui_kit::{
    App, Binding, Flow, Row, bold, footer, is_narrow, line, rule, seg, sidebar_width,
};
use tui_kit::layout::paint;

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
        }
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

    fn header(&self) -> Row {
        let mut left = vec![bold("abacus", tui_kit::TEXT)];
        left.push(seg("   ", tui_kit::TEXT));
        for (i, tab) in self.tabs.iter().enumerate() {
            if i == self.active {
                left.push(bold(format!("[{}]", tab.title()), tui_kit::PINK));
            } else {
                left.push(seg(tab.title(), tui_kit::MUTED));
            }
            if i + 1 < self.tabs.len() {
                left.push(seg("  ", tui_kit::TEXT));
            }
        }
        let mut right: Vec<Span<'static>> = Vec::new();
        if let Some(tab) = self.tabs.get(self.active) {
            right.extend(tab.header_right());
        }
        if self.demo {
            if !right.is_empty() {
                right.push(seg("  ", tui_kit::TEXT));
            }
            right.push(seg("demo", tui_kit::FAINT));
        }
        Row::new(left).right(right)
    }

    fn footer_row(&self) -> Row {
        let mut bindings: Vec<Binding<()>> = Vec::new();
        if let Some(tab) = self.tabs.get(self.active) {
            bindings.extend(tab.bindings());
        }
        bindings.extend_from_slice(GLOBAL);
        footer(&bindings, Vec::new())
    }

    fn help_rows(&self, w: usize) -> Vec<Row> {
        let mut out = vec![line(bold("Keys", tui_kit::TEXT)), rule(w)];
        if let Some(tab) = self.tabs.get(self.active) {
            let tab_bindings = tab.bindings();
            if !tab_bindings.is_empty() {
                out.push(line(bold(format!("  {} keys", tab.title()), tui_kit::FAINT)));
                for b in &tab_bindings {
                    if !b.help.is_empty() {
                        out.push(Row::new(vec![
                            bold(format!("  {:<13} ", b.show), tui_kit::PINK),
                            seg(b.help, tui_kit::TEXT),
                        ]));
                    }
                }
            }
        }
        out.push(line(bold("  Everywhere", tui_kit::FAINT)));
        for b in GLOBAL {
            if !b.help.is_empty() {
                out.push(Row::new(vec![
                    bold(format!("  {:<13} ", b.show), tui_kit::PINK),
                    seg(b.help, tui_kit::TEXT),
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
        if area.height < 2 || area.width == 0 {
            return;
        }
        // Header.
        paint(
            frame,
            Rect::new(area.x, area.y, area.width, 1),
            &[self.header()],
            tui_kit::RAISED,
        );
        // Footer.
        let footer_area = Rect::new(area.x, area.y + area.height - 1, area.width, 1);
        paint(frame, footer_area, &[self.footer_row()], tui_kit::RAISED);
        // Body: header + footer reserved.
        let body = Rect::new(area.x, area.y + 1, area.width, area.height - 2);
        if self.help {
            self.draw_help(frame, body);
            return;
        }
        let Some(tab) = self.tabs.get_mut(self.active) else {
            paint(frame, body, &[line(seg("No tabs.", tui_kit::MUTED))], tui_kit::BG);
            return;
        };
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
            // Detail rows: a leading blank row, then the rows indented two
            // cells, as tui_kit's own detail pane does.
            let skip = view.scroll.min(view.detail.len().saturating_sub(1));
            let mut rows = vec![Row::default()];
            for mut row in view.detail.into_iter().skip(skip) {
                row.left.insert(0, seg("  ", tui_kit::TEXT));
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
