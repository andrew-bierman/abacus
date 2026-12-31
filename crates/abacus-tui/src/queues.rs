//! The Queues tab: runs, queue, attention and history.
//!
//! Demo data matches `abacus-go queues --demo --json`.

use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent};
use tui_kit::{Binding, Cursor, Flow, Row, Sidebar, blank, bold, line, seg, selectable};

use crate::{Tab, TabView};
use crate::render::run_glyph;

#[derive(Clone, Debug)]
pub struct Run {
    pub issue: String,
    pub state: String,
    pub phase: String,
    pub machine: String,
    pub workflow: Option<String>,
    pub stalled: bool,
}

#[derive(Clone, Debug)]
pub struct QueueItem {
    pub id: String,
    pub title: String,
    pub blocked: bool,
}

#[derive(Clone, Debug)]
pub struct Attention {
    pub issue: String,
    pub reason: String,
    pub detail: String,
}

#[derive(Clone, Debug)]
pub struct HistoryItem {
    pub issue: String,
    pub title: Option<String>,
    pub outcome: String,
    pub updated_at: String,
}

pub struct QueuesTab {
    runs: Vec<Run>,
    queue: Vec<QueueItem>,
    attention: Vec<Attention>,
    history: Vec<HistoryItem>,
    cursor: Cursor,
    show_detail: bool,
}

impl QueuesTab {
    pub fn demo_placeholder() -> Self { Self::demo() }

    pub fn demo() -> Self {
        QueuesTab {
            runs: vec![
                Run { issue: "T-1".into(), state: "running".into(), phase: "gating".into(), machine: "operators-mac".into(), workflow: Some("general".into()), stalled: false },
                Run { issue: "T-2".into(), state: "deferred".into(), phase: "deferred".into(), machine: "operators-mac".into(), workflow: None, stalled: false },
                Run { issue: "T-3".into(), state: "running".into(), phase: "running".into(), machine: "operators-mac".into(), workflow: Some("review".into()), stalled: true },
            ],
            queue: vec![
                QueueItem { id: "Q-1".into(), title: "ready task".into(), blocked: false },
                QueueItem { id: "Q-2".into(), title: "blocked task".into(), blocked: true },
            ],
            attention: vec![Attention {
                issue: "T-2".into(),
                reason: "gate_failed".into(),
                detail: "gh:pr rejected: merge conflict".into(),
            }],
            history: vec![
                HistoryItem { issue: "H-2".into(), title: Some("gate red task".into()), outcome: "stopped: gate red".into(), updated_at: "2026-11-19T12:00:00Z".into() },
                HistoryItem { issue: "H-1".into(), title: Some("restart interrupted task".into()), outcome: "interrupted".into(), updated_at: "2026-11-19T11:00:00Z".into() },
                HistoryItem { issue: "H-3".into(), title: None, outcome: "completed".into(), updated_at: "2026-11-19T10:00:00Z".into() },
            ],
            cursor: Cursor::default(),
            show_detail: false,
        }
    }

    fn detail(&self, idx: usize) -> Vec<Row> {
        let r = &self.runs[idx];
        let mut out = vec![
            line(bold(&r.issue, tui_kit::TEXT)),
            line(seg(format!("{} {} · phase {}", run_glyph(&r.state), r.state, r.phase), tui_kit::MUTED)),
            blank(),
            Row::new(vec![seg(format!("{:<13}", "machine"), tui_kit::MUTED), seg(r.machine.clone(), tui_kit::TEXT)]),
            Row::new(vec![seg(format!("{:<13}", "workflow"), tui_kit::MUTED), seg(r.workflow.clone().unwrap_or_else(|| "-".into()), tui_kit::TEXT)]),
            Row::new(vec![seg(format!("{:<13}", "stalled"), tui_kit::MUTED), seg(if r.stalled { "yes" } else { "no" }.to_string(), tui_kit::TEXT)]),
        ];
        if !self.attention.is_empty() {
            out.push(blank());
            out.push(line(bold("Needs attention", tui_kit::FAINT)));
            for a in &self.attention {
                out.push(line(seg(format!("{}  {}  {}", a.issue, a.reason, a.detail), tui_kit::TEXT)));
            }
        }
        out
    }
}

impl Tab for QueuesTab {
    fn id(&self) -> &'static str {
        "queues"
    }

    fn title(&self) -> &'static str {
        "Queues"
    }

    fn render(&mut self, w: u16, _h: u16) -> TabView {
        self.cursor.clamp(self.runs.len());
        let mut body: Vec<Row> = Vec::new();
        for (i, r) in self.runs.iter().enumerate() {
            let mut left = vec![
                seg(format!("{}  ", r.issue), tui_kit::TEXT),
                seg(format!("{} {}", run_glyph(&r.state), r.state), tui_kit::TEXT),
            ];
            if r.stalled {
                left.push(seg("  (stalled)", tui_kit::AMBER));
            }
            body.push(selectable(Row::new(left), i == self.cursor.at));
        }
        body.push(blank());
        body.push(line(bold(format!("Queue {}", self.queue.len()), tui_kit::FAINT)));
        for q in &self.queue {
            body.push(line(seg(
                format!("{}  {}  {}", q.id, if q.blocked { "(blocked)" } else { "ready" }, q.title),
                tui_kit::TEXT,
            )));
        }
        body.push(blank());
        body.push(line(bold(format!("Needs attention {}", self.attention.len()), tui_kit::FAINT)));
        for a in &self.attention {
            body.push(line(seg(format!("{}  {}  {}", a.issue, a.reason, a.detail), tui_kit::TEXT)));
        }
        body.push(blank());
        body.push(line(bold(format!("History {}", self.history.len()), tui_kit::FAINT)));
        for h in &self.history {
            body.push(line(seg(
                format!("{}  {}  {}", h.issue, h.outcome, h.title.as_deref().unwrap_or("-")),
                tui_kit::MUTED,
            )));
        }
        let detail = self.runs.get(self.cursor.at).map(|_| self.detail(self.cursor.at)).unwrap_or_default();
        TabView {
            sidebar: Sidebar {
                header: vec![line(seg(format!("{} runs · demo data", self.runs.len()), tui_kit::MUTED))],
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
            KeyCode::Char('j') | KeyCode::Down => self.cursor.down(1, self.runs.len()),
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
            b(&["j", "down"], "↑↓", "move", "move between runs"),
            b(&["enter"], "enter", "details", "open the selected run"),
            b(&["r"], "r", "refresh", "refresh the queues"),
        ]
    }

    fn header_right(&self) -> Vec<tui_kit::ratatui::text::Span<'static>> {
        vec![seg(format!("{} runs · demo data", self.runs.len()), tui_kit::MUTED)]
    }
}
