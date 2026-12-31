//! The Board tab: channels, recent threads and open tasks.

use abacus_core::view::age;
use abacus_core::{BoardReport, BoardThread, board_report};
use chrono::{DateTime, Utc};
use tui_kit::ratatui::Frame;
use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent};
use tui_kit::ratatui::layout::Rect;
use tui_kit::ratatui::style::Style;
use tui_kit::ratatui::text::{Line, Span};
use tui_kit::{Binding, FAINT, Flow, MUTED, PINK, TEXT, fit};
use unicode_width::UnicodeWidthStr;

use crate::Tab;
use crate::render::{draw_lines, draw_wrapped, pane, split_panes};

pub struct BoardTab {
    report: BoardReport,
    cursor: usize,
    scroll: usize,
    narrow: bool,
    drilled: bool,
}

impl BoardTab {
    pub fn demo() -> Self {
        BoardTab {
            report: board_report(),
            cursor: 0,
            scroll: 0,
            narrow: false,
            drilled: false,
        }
    }

    fn stamp(at: &str) -> String {
        match DateTime::parse_from_rfc3339(at) {
            Ok(t) => {
                let t = t.with_timezone(&Utc);
                let day = t.format("%d").to_string();
                let day = day.trim_start_matches('0');
                format!("{} {day} {}", t.format("%b"), t.format("%H:%M"))
            }
            Err(_) => at.to_string(),
        }
    }

    fn thread_age(at: &str, now: DateTime<Utc>) -> String {
        match DateTime::parse_from_rfc3339(at) {
            Ok(t) => age(t.with_timezone(&Utc), now),
            Err(_) => String::new(),
        }
    }

    fn left_lines(&self, width: usize, now: DateTime<Utc>) -> Vec<Line<'static>> {
        let r = &self.report;
        let mut out = Vec::new();
        out.push(Line::from(Span::styled(r.header.summary.clone(), Style::new().fg(MUTED))));
        out.push(Line::default());
        out.push(Line::from(Span::styled("Channels", Style::new().fg(FAINT))));
        let channels = r
            .channels
            .iter()
            .map(|c| {
                if c.threads > 0 {
                    format!("{} ({})", c.path, c.threads)
                } else {
                    c.path.clone()
                }
            })
            .collect::<Vec<_>>()
            .join(" · ");
        out.push(Line::from(Span::styled(channels, Style::new().fg(TEXT))));
        out.push(Line::default());
        out.push(Line::from(Span::styled("Recent threads", Style::new().fg(FAINT))));
        let id_w = r
            .threads
            .iter()
            .map(|t| t.root.id.width() + 1)
            .max()
            .unwrap_or(3);
        let ch_w = r.threads.iter().map(|t| t.root.channel.width()).max().unwrap_or(0).max(1);
        let au_w = r.threads.iter().map(|t| t.root.author.width()).max().unwrap_or(0).max(1);
        for (i, t) in r.threads.iter().enumerate() {
            let marker = if i == self.cursor { "▸  " } else { "   " };
            let id = format!("#{}", t.root.id);
            let au = t.root.author.as_str();
            let ag = Self::thread_age(&t.root.at, now);
            let prefix = format!(
                "{marker}{id:<id_w$}  {:<ch_w$}  {:<au_w$}  {:<3}  ",
                t.root.channel, au, ag,
            );
            let avail = width.saturating_sub(prefix.width());
            let text = fit(&t.root.text, avail);
            let style = if i == self.cursor {
                Style::new().fg(PINK)
            } else {
                Style::new().fg(TEXT)
            };
            out.push(Line::from(Span::styled(format!("{prefix}{text}"), style)));
        }
        out.push(Line::default());
        out.push(Line::from(Span::styled("Tasks", Style::new().fg(FAINT))));
        let tid_w = r
            .tasks
            .iter()
            .map(|t| t.id.width() + 1)
            .max()
            .unwrap_or(3);
        let st_w = r.tasks.iter().map(|t| t.state.width()).max().unwrap_or(0).max(1);
        let cl_w = r
            .tasks
            .iter()
            .map(|t| t.claimant.width())
            .max()
            .unwrap_or(0)
            .max(1);
        for t in &r.tasks {
            let id = format!("#{}", t.id);
            let claimant = if t.claimant.is_empty() { "-" } else { t.claimant.as_str() };
            let prefix = format!(
                "   {id:<tid_w$}  {:<st_w$}  {:<cl_w$}  ",
                t.state, claimant,
            );
            let avail = width.saturating_sub(prefix.width());
            out.push(Line::from(vec![
                Span::styled(prefix, Style::new().fg(MUTED)),
                Span::styled(fit(&t.text, avail), Style::new().fg(TEXT)),
            ]));
        }
        out
    }

    fn detail_lines(&self, thread: &BoardThread) -> Vec<Line<'static>> {
        let root = &thread.root;
        let mut out = vec![
            Line::from(Span::styled(
                format!(
                    "#{} in {} by {} {}",
                    root.id,
                    root.channel,
                    root.author,
                    Self::stamp(&root.at)
                ),
                Style::new().fg(TEXT),
            )),
            Line::from(Span::styled(root.text.clone(), Style::new().fg(TEXT))),
        ];
        if let Some(last) = &thread.last {
            out.push(Line::from(Span::styled(
                format!("{} replies, latest:", thread.replies),
                Style::new().fg(MUTED),
            )));
            out.push(Line::from(Span::styled(
                format!("#{} by {} {}", last.id, last.author, Self::stamp(&last.at)),
                Style::new().fg(TEXT),
            )));
            out.push(Line::from(Span::styled(last.text.clone(), Style::new().fg(TEXT))));
        } else if thread.replies == 0 {
            out.push(Line::from(Span::styled("no replies", Style::new().fg(FAINT))));
        } else {
            out.push(Line::from(Span::styled(
                format!("{} replies", thread.replies),
                Style::new().fg(MUTED),
            )));
        }
        out
    }
}

impl Tab for BoardTab {
    fn id(&self) -> &'static str {
        "board"
    }

    fn title(&self) -> &'static str {
        "Board"
    }

    fn direct(&self) -> bool {
        true
    }

    fn draw(&mut self, frame: &mut Frame, area: Rect) {
        self.cursor = self.cursor.min(self.report.threads.len().saturating_sub(1));
        let now = Utc::now();
        let (left, right) = split_panes(area);
        self.narrow = right.is_none();
        if self.narrow && self.drilled {
            let inner = pane(frame, left, "Thread", true);
            if let Some(thread) = self.report.threads.get(self.cursor) {
                draw_wrapped(frame, inner, self.detail_lines(thread));
            }
            return;
        }
        let inner = pane(frame, left, "Board", true);
        let width = inner.width as usize;
        let mut lines = self.left_lines(width, now);
        let skip = self.scroll.min(lines.len().saturating_sub(1));
        lines = lines.split_off(skip.min(lines.len()));
        draw_lines(frame, inner, lines);
        if let Some(right) = right {
            let inner = pane(frame, right, "Thread", false);
            if let Some(thread) = self.report.threads.get(self.cursor) {
                draw_wrapped(frame, inner, self.detail_lines(thread));
            }
        }
    }

    fn render(&mut self, _w: u16, _h: u16) -> crate::TabView {
        crate::TabView::default()
    }

    fn key(&mut self, key: KeyEvent) -> Flow {
        match key.code {
            KeyCode::Char('j') | KeyCode::Down => {
                if self.cursor + 1 < self.report.threads.len() {
                    self.cursor += 1;
                }
            }
            KeyCode::Char('k') | KeyCode::Up => self.cursor = self.cursor.saturating_sub(1),
            KeyCode::PageDown => self.scroll = self.scroll.saturating_add(8),
            KeyCode::PageUp => self.scroll = self.scroll.saturating_sub(8),
            KeyCode::Home => self.scroll = 0,
            KeyCode::Enter if self.narrow => self.drilled = true,
            KeyCode::Esc => self.drilled = false,
            KeyCode::Char('r') => self.scroll = 0,
            _ => {}
        }
        Flow::Continue
    }

    fn bindings(&self) -> Vec<Binding<()>> {
        let b = |keys: &'static [&'static str], show: &'static str, short: &'static str, help: &'static str| {
            Binding { action: (), keys, show, short, help }
        };
        vec![
            b(&["n"], "n", "new thread", "start a new thread"),
            b(&["c"], "c", "reply", "reply to the selected thread"),
            b(&["j", "down"], "↑/↓", "move", "move between threads"),
            b(&["enter"], "enter", "details", "open the thread detail"),
            b(&["esc"], "esc", "back", "back to the board"),
            b(&["r"], "r", "refresh", "refresh the board"),
            b(&["pgup", "pgdown"], "pgup/pgdn", "scroll", "scroll the board"),
            b(&["/"], "/", "filter", "filter threads and tasks"),
            b(&["ctrl+s", "ctrl+o"], "ctrl+s/o", "save/apply filter", "save or apply the current filter"),
        ]
    }

    fn bindings_for(&self, width: usize) -> Vec<Binding<()>> {
        let b = |keys: &'static [&'static str], show: &'static str, short: &'static str, help: &'static str| {
            Binding { action: (), keys, show, short, help }
        };
        let stacked = width < 100;
        let has_threads = !self.report.threads.is_empty();
        let mut out = vec![
            b(&["n"], "n", "new thread", "start a new thread"),
            b(&["c"], "c", "reply", "reply to the selected thread"),
            b(&["j", "down"], "↑/↓", "move", "move between threads"),
        ];
        if stacked && !self.drilled && has_threads {
            out.push(b(&["enter"], "enter", "details", "open the thread detail"));
        }
        if self.drilled {
            out.push(b(&["esc"], "esc", "back", "back to the board"));
        }
        out.push(b(&["r"], "r", "refresh", "refresh the board"));
        out.push(b(&["pgup", "pgdown"], "pgup/pgdn", "scroll", "scroll the board"));
        out.push(b(&["/"], "/", "filter", "filter threads and tasks"));
        out.push(b(&["ctrl+s", "ctrl+o"], "ctrl+s/o", "save/apply filter", "save or apply the current filter"));
        out
    }
}
