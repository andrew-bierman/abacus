//! The Factory tab: host lanes, needs-you attention and moving cards.
//!
//! Demo data matches `abacus-go factory --demo --json`. The sidebar lists
//! the needs-you rail; the detail shows the selected item and its host lane.

use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent};
use tui_kit::{Binding, Cursor, Flow, Row, Sidebar, blank, bold, line, seg, selectable};

use crate::{Tab, TabView};

#[derive(Clone, Debug)]
pub struct FactoryItem {
    pub key: String,
    pub kind: String,
    pub id: String,
    pub host: String,
    pub title: Option<String>,
    pub step: Option<String>,
    pub state: String,
    pub actor: Option<String>,
    pub tone: String,
    pub detail: Option<String>,
    pub stalled: bool,
}

#[derive(Clone, Debug)]
pub struct AttentionItem {
    pub kind: String,
    pub id: String,
    pub host: Option<String>,
    pub reason: String,
    pub detail: String,
    pub tone: String,
}

#[derive(Clone, Debug)]
pub struct FactoryEvent {
    pub id: String,
    pub title: Option<String>,
    pub from_stage: String,
    pub to_stage: String,
    pub host: Option<String>,
    pub detail: String,
    pub tone: String,
}

pub struct FactoryTab {
    lanes: Vec<(String, Vec<FactoryItem>)>,
    attention: Vec<AttentionItem>,
    events: Vec<FactoryEvent>,
    cursor: Cursor,
    host_filter: Option<String>,
    attention_only: bool,
    show_detail: bool,
}

impl FactoryTab {
    pub fn demo_placeholder() -> Self { Self::demo() }

    pub fn demo() -> Self {
        let item = |key: &str, kind: &str, id: &str, host: &str, state: &str, tone: &str| FactoryItem {
            key: key.into(),
            kind: kind.into(),
            id: id.into(),
            host: host.into(),
            title: None,
            step: None,
            state: state.into(),
            actor: None,
            tone: tone.into(),
            detail: None,
            stalled: false,
        };
        let mut lanes = vec![
            (
                "operators-mac".to_string(),
                vec![
                    {
                        let mut it = item("run:operators-mac:T-3", "run", "T-3", "operators-mac", "running", "fail");
                        it.step = Some("running".into());
                        it.stalled = true;
                        it
                    },
                    {
                        let mut it = item("run:operators-mac:T-1", "run", "T-1", "operators-mac", "running", "ok");
                        it.step = Some("gating".into());
                        it
                    },
                    {
                        let mut it = item("run:operators-mac:T-2", "run", "T-2", "operators-mac", "deferred", "warn");
                        it.step = Some("deferred".into());
                        it
                    },
                ],
            ),
            (
                "local".to_string(),
                vec![
                    {
                        let mut it = item("agent:local:claude-code:demo-s4", "agent", "attic", "local", "error", "fail");
                        it.title = Some("Bump the lockfile".into());
                        it.step = Some("chore/deps".into());
                        it.actor = Some("claude-code".into());
                        it.detail = Some("/work/attic".into());
                        it
                    },
                    {
                        let mut it = item("agent:local:claude-code:41022", "agent", "orchard", "local", "running", "ok");
                        it.title = Some("Add a pear counter to the orchard report".into());
                        it.step = Some("feat/pear-counter".into());
                        it.actor = Some("claude-code".into());
                        it.detail = Some("/work/orchard".into());
                        it
                    },
                    {
                        let mut it = item("task:local:ac-12", "task", "ac-12", "local", "in_progress", "info");
                        it.title = Some("wire the lease heartbeat".into());
                        it.actor = Some("ada".into());
                        it
                    },
                    {
                        let mut it = item("task:local:ac-25", "task", "ac-25", "local", "blocked", "warn");
                        it.title = Some("doctor: stale export warning".into());
                        it.actor = Some("ada".into());
                        it
                    },
                ],
            ),
        ];
        let _ = &mut lanes;
        FactoryTab {
            lanes,
            attention: vec![
                AttentionItem { kind: "needs-input".into(), id: "T-2".into(), host: Some("operators-mac".into()), reason: "gate_failed".into(), detail: "gh:pr rejected: merge conflict".into(), tone: "fail".into() },
                AttentionItem { kind: "needs-input".into(), id: "mill".into(), host: Some("local".into()), reason: "waiting for input".into(), detail: "Package the wheat module".into(), tone: "warn".into() },
                AttentionItem { kind: "stalled".into(), id: "T-3".into(), host: Some("operators-mac".into()), reason: "stalled".into(), detail: "running".into(), tone: "fail".into() },
                AttentionItem { kind: "failed".into(), id: "attic".into(), host: Some("local".into()), reason: "agent error".into(), detail: "Bump the lockfile".into(), tone: "fail".into() },
                AttentionItem { kind: "blocked".into(), id: "Q-2".into(), host: None, reason: "blocked".into(), detail: "blocked task".into(), tone: "warn".into() },
                AttentionItem { kind: "blocked".into(), id: "ac-25".into(), host: Some("local".into()), reason: "blocked".into(), detail: "doctor: stale export warning".into(), tone: "warn".into() },
                AttentionItem { kind: "blocked".into(), id: "ac-27".into(), host: Some("local".into()), reason: "blocked".into(), detail: "board thread digest".into(), tone: "warn".into() },
            ],
            events: vec![
                FactoryEvent { id: "T-2".into(), title: None, from_stage: "In progress".into(), to_stage: "Needs input".into(), host: Some("operators-mac".into()), detail: "gate_failed".into(), tone: "fail".into() },
                FactoryEvent { id: "T-1".into(), title: None, from_stage: "Backlog".into(), to_stage: "In progress".into(), host: Some("operators-mac".into()), detail: "gating".into(), tone: "ok".into() },
                FactoryEvent { id: "H-2".into(), title: Some("gate red task".into()), from_stage: "PR".into(), to_stage: "Done".into(), host: None, detail: "stopped: gate red".into(), tone: "muted".into() },
                FactoryEvent { id: "ac-12".into(), title: Some("wire the lease heartbeat".into()), from_stage: "Backlog".into(), to_stage: "In progress".into(), host: Some("local".into()), detail: String::new(), tone: "info".into() },
            ],
            cursor: Cursor::default(),
            host_filter: None,
            attention_only: false,
            show_detail: false,
        }
    }

    fn visible_attention(&self) -> Vec<usize> {
        self.attention
            .iter()
            .enumerate()
            .filter(|(_, a)| {
                if let Some(host) = &self.host_filter {
                    a.host.as_deref() == Some(host.as_str())
                } else {
                    true
                }
            })
            .map(|(i, _)| i)
            .collect()
    }

    fn detail(&self, idx: usize) -> Vec<Row> {
        let a = &self.attention[idx];
        let mut out = vec![
            line(bold(&a.id, tui_kit::TEXT)),
            line(seg(format!("{} · {} · {}", a.kind, a.reason, a.host.as_deref().unwrap_or("-")), tui_kit::MUTED)),
            blank(),
            line(seg(a.detail.clone(), tui_kit::TEXT)),
            blank(),
            line(bold("Host lanes", tui_kit::FAINT)),
        ];
        for (host, items) in &self.lanes {
            if self.host_filter.as_deref() == Some(host.as_str()) || self.host_filter.is_none() {
                out.push(line(seg(format!("{host} · {} items", items.len()), tui_kit::TEXT)));
                for it in items {
                    out.push(line(seg(
                        format!("  {}  {}  {}", it.id, it.state, it.title.as_deref().unwrap_or(it.step.as_deref().unwrap_or("-"))),
                        tui_kit::MUTED,
                    )));
                }
            }
        }
        out.push(blank());
        out.push(line(bold("Moving cards", tui_kit::FAINT)));
        for e in &self.events {
            out.push(line(seg(
                format!("{}  {} → {}", e.id, e.from_stage, e.to_stage),
                tui_kit::TEXT,
            )));
        }
        out
    }
}

impl Tab for FactoryTab {
    fn id(&self) -> &'static str {
        "factory"
    }

    fn title(&self) -> &'static str {
        "Factory"
    }

    fn render(&mut self, w: u16, _h: u16) -> TabView {
        let visible = self.visible_attention();
        self.cursor.clamp(visible.len());
        let body: Vec<Row> = visible
            .iter()
            .enumerate()
            .map(|(i, &idx)| {
                let a = &self.attention[idx];
                selectable(
                    Row::new(vec![
                        seg(format!("{}  ", a.kind), tui_kit::TEXT),
                        seg(a.id.clone(), tui_kit::TEXT),
                        seg(format!("  {}", a.detail), tui_kit::MUTED),
                    ]),
                    i == self.cursor.at,
                )
            })
            .collect();
        let detail = visible.get(self.cursor.at).map(|&idx| self.detail(idx)).unwrap_or_default();
        TabView {
            sidebar: Sidebar {
                header: vec![line(seg(
                    format!("{} needs you · {} hosts", self.attention.len(), self.lanes.len()),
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
            KeyCode::Char('j') | KeyCode::Down => self.cursor.down(1, self.visible_attention().len()),
            KeyCode::Char('k') | KeyCode::Up => self.cursor.up(1),
            KeyCode::Char('h') | KeyCode::Char('H') => {
                let hosts: Vec<&str> = self.lanes.iter().map(|(h, _)| h.as_str()).collect();
                self.host_filter = match &self.host_filter {
                    None => hosts.first().map(|s| s.to_string()),
                    Some(cur) => {
                        let pos = hosts.iter().position(|s| *s == cur.as_str()).unwrap_or(0);
                        hosts.get((pos + 1) % hosts.len()).map(|s| s.to_string())
                    }
                };
                self.cursor.at = 0;
            }
            KeyCode::Char('!') => self.attention_only = !self.attention_only,
            KeyCode::Enter => self.show_detail = !self.show_detail,
            KeyCode::Esc => self.show_detail = false,
            _ => {}
        }
        Flow::Continue
    }

    fn bindings(&self) -> Vec<Binding<()>> {
        let b = |keys: &'static [&'static str], show: &'static str, short: &'static str, help: &'static str| Binding { action: (), keys, show, short, help };
        vec![
            b(&["j", "down"], "↑↓", "move", "move between needs-you items"),
            b(&["h"], "h/H", "host filter", "cycle the host filter"),
            b(&["!"], "!", "attention only", "toggle attention-only mode"),
            b(&["enter"], "enter", "details", "open the selected item"),
            b(&["r"], "r", "refresh", "refresh the factory"),
        ]
    }

    fn header_right(&self) -> Vec<tui_kit::ratatui::text::Span<'static>> {
        vec![seg(
            format!("{} needs you · {} hosts", self.attention.len(), self.lanes.len()),
            tui_kit::MUTED,
        )]
    }
}
