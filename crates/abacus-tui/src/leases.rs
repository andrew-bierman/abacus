//! The Leases tab: held, stale and free leases.
//!
//! Demo data matches `abacus-go leases --demo --json`.

use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent};
use tui_kit::{Binding, Cursor, Flow, Row, Sidebar, blank, bold, line, seg, selectable};

use crate::{Tab, TabView};

#[derive(Clone, Debug)]
pub struct Lease {
    pub resource: String,
    pub state: String,
    pub holder: Option<String>,
    pub expires_at: Option<String>,
}

pub struct LeasesTab {
    leases: Vec<Lease>,
    cursor: Cursor,
    show_detail: bool,
}

impl LeasesTab {
    pub fn demo_placeholder() -> Self { Self::demo() }

    pub fn demo() -> Self {
        LeasesTab {
            leases: vec![
                Lease { resource: "dm-zoj".into(), state: "held".into(), holder: Some("bot-scheduler-01".into()), expires_at: Some("12m".into()) },
                Lease { resource: "dm-00h".into(), state: "held".into(), holder: Some("agent-notebook-1".into()), expires_at: Some("3m".into()) },
                Lease { resource: "dm-1k2".into(), state: "stale".into(), holder: Some("claude-mac".into()), expires_at: None },
                Lease { resource: "ac-9x1".into(), state: "free".into(), holder: None, expires_at: None },
            ],
            cursor: Cursor::default(),
            show_detail: false,
        }
    }

    fn counts(&self) -> (usize, usize, usize) {
        (
            self.leases.iter().filter(|l| l.state == "held").count(),
            self.leases.iter().filter(|l| l.state == "stale").count(),
            self.leases.iter().filter(|l| l.state == "free").count(),
        )
    }

    fn detail(&self, idx: usize) -> Vec<Row> {
        let l = &self.leases[idx];
        vec![
            line(bold(&l.resource, tui_kit::TEXT)),
            line(seg(format!("state: {}", l.state), tui_kit::MUTED)),
            blank(),
            Row::new(vec![seg(format!("{:<13}", "holder"), tui_kit::MUTED), seg(l.holder.clone().unwrap_or_else(|| "-".into()), tui_kit::TEXT)]),
            Row::new(vec![seg(format!("{:<13}", "expires"), tui_kit::MUTED), seg(l.expires_at.clone().unwrap_or_else(|| "-".into()), tui_kit::TEXT)]),
        ]
    }
}

impl Tab for LeasesTab {
    fn id(&self) -> &'static str {
        "leases"
    }

    fn title(&self) -> &'static str {
        "Leases"
    }

    fn render(&mut self, w: u16, _h: u16) -> TabView {
        self.cursor.clamp(self.leases.len());
        let (held, stale, free) = self.counts();
        let body: Vec<Row> = self
            .leases
            .iter()
            .enumerate()
            .map(|(i, l)| {
                let mut left = vec![
                    seg(format!("({})  ", l.state), tui_kit::MUTED),
                    seg(l.resource.clone(), tui_kit::TEXT),
                ];
                if let Some(holder) = &l.holder {
                    left.push(seg(format!("  {holder}"), tui_kit::MUTED));
                }
                if let Some(exp) = &l.expires_at {
                    left.push(seg(format!("  {exp}"), tui_kit::MUTED));
                }
                selectable(Row::new(left), i == self.cursor.at)
            })
            .collect();
        let detail = self.leases.get(self.cursor.at).map(|_| self.detail(self.cursor.at)).unwrap_or_default();
        TabView {
            sidebar: Sidebar {
                header: vec![line(seg(
                    format!("{held} held, {stale} stale, {free} free"),
                    tui_kit::MUTED,
                ))],
                body,
                selected: self.cursor.at,
                footer: Vec::new(),
            },
            detail,
            show_detail: tui_kit::is_narrow(w) && self.show_detail,
            scroll: 0,
        }
    }

    fn key(&mut self, key: KeyEvent) -> Flow {
        match key.code {
            KeyCode::Char('j') | KeyCode::Down => self.cursor.down(1, self.leases.len()),
            KeyCode::Char('k') | KeyCode::Up => self.cursor.up(1),
            KeyCode::Enter => self.show_detail = !self.show_detail,
            KeyCode::Esc => self.show_detail = false,
            _ => {}
        }
        Flow::Continue
    }

    fn bindings(&self) -> Vec<Binding<()>> {
        let b = |keys: &'static [&'static str], show: &'static str, short: &'static str, help: &'static str| Binding { action: (), keys, show, short, help };
        vec![
            b(&["j", "down"], "↑↓", "move", "move between leases"),
            b(&["enter"], "enter", "details", "open the selected lease"),
            b(&["r"], "r", "refresh", "refresh the leases"),
        ]
    }

    fn header_right(&self) -> Vec<tui_kit::ratatui::text::Span<'static>> {
        let (held, stale, free) = self.counts();
        vec![seg(format!("{held} held · {stale} stale · {free} free"), tui_kit::MUTED)]
    }
}
