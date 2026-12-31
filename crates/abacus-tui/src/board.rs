//! The Board tab: channels, recent threads and open tasks.
//!
//! Demo data matches `abacus-go board --demo --json`; swap for the
//! `abacus-core` board report when it lands.

use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent};
use tui_kit::{Binding, Cursor, Flow, Row, Sidebar, blank, bold, line, seg, selectable};

use crate::{Tab, TabView};

#[derive(Clone, Debug)]
pub struct Thread {
    pub id: String,
    pub channel: String,
    pub author: String,
    pub at: String,
    pub text: String,
    pub replies: usize,
    pub last: Option<Box<Thread>>,
}

#[derive(Clone, Debug)]
pub struct BoardTask {
    pub id: String,
    pub channel: String,
    pub text: String,
    pub state: String,
    pub claimant: Option<String>,
    pub until: Option<String>,
}

pub struct BoardTab {
    channels: Vec<(String, Option<usize>)>,
    threads: Vec<Thread>,
    tasks: Vec<BoardTask>,
    cursor: Cursor,
    show_detail: bool,
}

impl BoardTab {
    pub fn demo_placeholder() -> Self { Self::demo() }

    pub fn demo() -> Self {
        BoardTab {
            channels: vec![
                ("dev/web".into(), Some(3)),
                ("work".into(), Some(3)),
                ("dev".into(), Some(1)),
                ("ops".into(), None),
            ],
            threads: vec![
                Thread {
                    id: "15".into(),
                    channel: "dev/web".into(),
                    author: "ada".into(),
                    at: "2026-11-22T20:12:05Z".into(),
                    text: "checkout times out for carts over 40 items, started after the 14:02 deploy".into(),
                    replies: 2,
                    last: Some(Box::new(Thread {
                        id: "17".into(),
                        channel: "dev/web".into(),
                        author: "ada/claude".into(),
                        at: "2026-11-22T20:14:40Z".into(),
                        text: "rolled back to d4e5f6; watching the error rate".into(),
                        replies: 0,
                        last: None,
                    })),
                },
                Thread {
                    id: "2".into(),
                    channel: "dev".into(),
                    author: "ada".into(),
                    at: "2026-11-22T19:01:00Z".into(),
                    text: "deploys are green again".into(),
                    replies: 0,
                    last: None,
                },
            ],
            tasks: vec![
                BoardTask {
                    id: "16".into(),
                    channel: "work".into(),
                    text: "fix CVE-123 in acme/web".into(),
                    state: "claimed".into(),
                    claimant: Some("codex via ada".into()),
                    until: Some("2026-11-22T21:09:29Z".into()),
                },
                BoardTask {
                    id: "6".into(),
                    channel: "work".into(),
                    text: "review the fix".into(),
                    state: "ready".into(),
                    claimant: None,
                    until: None,
                },
            ],
            cursor: Cursor::default(),
            show_detail: false,
        }
    }

    fn detail(&self, idx: usize) -> Vec<Row> {
        let t = &self.threads[idx];
        let mut out = vec![
            line(bold(format!("#{}  {}", t.id, t.text), tui_kit::TEXT)),
            line(seg(format!("{} · {} · {}", t.channel, t.author, t.at), tui_kit::MUTED)),
            blank(),
        ];
        if let Some(last) = &t.last {
            out.push(line(seg(format!("last reply #{} · {} · {}", last.id, last.author, last.at), tui_kit::MUTED)));
            out.push(line(seg(last.text.clone(), tui_kit::TEXT)));
        } else {
            out.push(line(seg(format!("{} replies", t.replies), tui_kit::MUTED)));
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

    fn render(&mut self, w: u16, _h: u16) -> TabView {
        self.cursor.clamp(self.threads.len());
        let mut body: Vec<Row> = Vec::new();
        body.push(line(bold("Channels", tui_kit::FAINT)));
        for (path, n) in &self.channels {
            let label = match n {
                Some(count) => format!("{path} ({count})"),
                None => path.clone(),
            };
            body.push(line(seg(label, tui_kit::TEXT)));
        }
        body.push(blank());
        body.push(line(bold("Recent threads", tui_kit::FAINT)));
        for (i, t) in self.threads.iter().enumerate() {
            body.push(selectable(
                Row::new(vec![
                    seg(format!("#{}  ", t.id), tui_kit::TEXT),
                    seg(format!("{}  ", t.channel), tui_kit::MUTED),
                    seg(t.text.clone(), tui_kit::TEXT),
                ]),
                i == self.cursor.at,
            ));
        }
        body.push(blank());
        body.push(line(bold("Tasks", tui_kit::FAINT)));
        for task in &self.tasks {
            body.push(line(seg(
                format!("#{}  {}  {}", task.id, task.state, task.text),
                tui_kit::TEXT,
            )));
        }
        let detail = self.threads.get(self.cursor.at).map(|_| self.detail(self.cursor.at)).unwrap_or_default();
        TabView {
            sidebar: Sidebar {
                header: vec![line(seg(
                    format!("{} channels, {} recent threads, {} open tasks", self.channels.len(), self.threads.len(), self.tasks.len()),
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
            KeyCode::Char('j') | KeyCode::Down => self.cursor.down(1, self.threads.len()),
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
            b(&["j", "down"], "↑↓", "move", "move between threads"),
            b(&["enter"], "enter", "details", "open the selected thread"),
            b(&["r"], "r", "refresh", "refresh the board"),
        ]
    }

    fn header_right(&self) -> Vec<tui_kit::ratatui::text::Span<'static>> {
        vec![seg(
            format!("{} channels · {} threads", self.channels.len(), self.threads.len()),
            tui_kit::MUTED,
        )]
    }
}
