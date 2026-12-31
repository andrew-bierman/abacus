//! The Agents tab: every running coding agent, with rate limits.
//!
//! Demo data matches `abacus-go agents --demo --json`. Sort is attention
//! (needs a person first), then recent, harness and repo; `f` cycles the
//! states present, `H` the harnesses present, `/` filters by words.

use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent, KeyModifiers};
use tui_kit::{Binding, Cursor, Flow, Row, Sidebar, blank, bold, line, seg, selectable};

use crate::{Tab, TabView};
use crate::render::{agent_glyph, gauge, pct_text, spark, token_text};

#[derive(Clone, Debug)]
pub struct Agent {
    pub id: String,
    pub harness: String,
    pub pid: Option<u32>,
    pub session_id: Option<String>,
    pub repo: String,
    pub branch: String,
    pub cwd: String,
    pub model: Option<String>,
    pub state: String,
    pub task: Option<String>,
    pub last_activity: Option<String>,
    pub tokens: Option<i64>,
    pub context_pct: Option<f64>,
    pub context_tokens: Option<i64>,
    pub context_window: Option<i64>,
    pub turn_tokens: Vec<i64>,
    pub git_added: usize,
    pub git_modified: usize,
    pub term_command: Option<String>,
    pub source: String,
    pub ports: Vec<(u16, u32, String)>,
    pub children: Vec<(u32, String)>,
    pub subagents: Vec<(String, String, i64)>,
}

#[derive(Clone, Debug)]
pub struct RateLimit {
    pub harness: String,
    pub five_hour_pct: Option<f64>,
    pub seven_day_pct: Option<f64>,
    pub long_window_pct: Option<f64>,
    pub long_window_minutes: Option<u64>,
    pub stale: bool,
}

pub struct AgentsTab {
    agents: Vec<Agent>,
    rate_limits: Vec<RateLimit>,
    token_rate: i64,
    cursor: Cursor,
    sort: usize,
    state_filter: Option<String>,
    harness_filter: Option<String>,
    query: String,
    editing: bool,
    show_detail: bool,
    detail_focus: bool,
    detail_scroll: usize,
    width: u16,
}

const SORTS: [&str; 4] = ["attention", "recent", "harness", "repo"];

fn attention_rank(state: &str) -> u8 {
    match state {
        "waiting" => 0,
        "error" => 1,
        "running" => 2,
        "idle" => 3,
        "unknown" => 4,
        "stopped" => 5,
        _ => 6,
    }
}

impl AgentsTab {
    pub fn demo_placeholder() -> Self { Self::demo() }

    pub fn demo() -> Self {
        let mut agents = vec![
            Agent {
                id: "codex:41310".into(), harness: "codex".into(), pid: Some(41310), session_id: Some("demo-s2".into()),
                repo: "mill".into(), branch: "main".into(), cwd: "/work/mill".into(), model: Some("codex-demo-1".into()),
                state: "waiting".into(), task: Some("Package the wheat module".into()), last_activity: Some("2026-12-31T05:43:14Z".into()),
                tokens: Some(4321), context_pct: Some(18.0), context_tokens: Some(36000), context_window: Some(200000),
                turn_tokens: vec![900, 1500, 1921], git_added: 0, git_modified: 0,
                term_command: Some("tmux switch-client -t %5".into()), source: "monitor".into(),
                ports: vec![], children: vec![], subagents: vec![],
            },
            Agent {
                id: "claude-code:demo-s4".into(), harness: "claude-code".into(), pid: None, session_id: Some("demo-s4".into()),
                repo: "attic".into(), branch: "chore/deps".into(), cwd: "/work/attic".into(), model: Some("claude-demo-1".into()),
                state: "error".into(), task: Some("Bump the lockfile".into()), last_activity: Some("2026-12-31T05:41:49Z".into()),
                tokens: None, context_pct: None, context_tokens: None, context_window: None,
                turn_tokens: vec![], git_added: 0, git_modified: 0,
                term_command: None, source: "transcript".into(),
                ports: vec![], children: vec![], subagents: vec![],
            },
            Agent {
                id: "claude-code:41022".into(), harness: "claude-code".into(), pid: Some(41022), session_id: Some("demo-s1".into()),
                repo: "orchard".into(), branch: "feat/pear-counter".into(), cwd: "/work/orchard".into(), model: Some("claude-demo-1".into()),
                state: "running".into(), task: Some("Add a pear counter to the orchard report".into()), last_activity: Some("2026-12-31T05:44:45Z".into()),
                tokens: Some(152300), context_pct: Some(72.0), context_tokens: Some(144000), context_window: Some(200000),
                turn_tokens: vec![4200, 6100, 5300, 9800, 7400, 12100, 8800, 15200, 11000, 6900, 13400, 18700, 9500, 21000, 14200, 8100, 16800, 12500],
                git_added: 2, git_modified: 5,
                term_command: Some("tmux switch-client -t %3".into()), source: "monitor".into(),
                ports: vec![(5173, 41188, "node dev-server.js".into())],
                children: vec![(41187, "go build ./...".into()), (41188, "node dev-server.js".into())],
                subagents: vec![("Survey the orchard".into(), "done".into(), 12400), ("Check the harvest tests".into(), "working".into(), 8200)],
            },
            Agent {
                id: "claude-code:41555".into(), harness: "claude-code".into(), pid: Some(41555), session_id: Some("demo-s3".into()),
                repo: "cellar".into(), branch: "fix/barrel-rename".into(), cwd: "/work/wt/cellar-barrels".into(), model: Some("claude-demo-1".into()),
                state: "idle".into(), task: Some("Rename the barrel type everywhere".into()), last_activity: Some("2026-12-31T05:37:49Z".into()),
                tokens: None, context_pct: None, context_tokens: None, context_window: None,
                turn_tokens: vec![], git_added: 0, git_modified: 0,
                term_command: None, source: "transcript".into(),
                ports: vec![], children: vec![], subagents: vec![],
            },
            Agent {
                id: "opencode:41701".into(), harness: "opencode".into(), pid: Some(41701), session_id: None,
                repo: "barn".into(), branch: "main".into(), cwd: "/work/barn".into(), model: None,
                state: "unknown".into(), task: None, last_activity: None,
                tokens: None, context_pct: None, context_tokens: None, context_window: None,
                turn_tokens: vec![], git_added: 0, git_modified: 0,
                term_command: None, source: "process".into(),
                ports: vec![], children: vec![], subagents: vec![],
            },
            Agent {
                id: "codex:demo-s5".into(), harness: "codex".into(), pid: None, session_id: Some("demo-s5".into()),
                repo: "orchard".into(), branch: "docs".into(), cwd: "/work/orchard".into(), model: Some("codex-demo-1".into()),
                state: "stopped".into(), task: Some("Write the pruning guide".into()), last_activity: Some("2026-12-31T05:32:49Z".into()),
                tokens: None, context_pct: None, context_tokens: None, context_window: None,
                turn_tokens: vec![], git_added: 0, git_modified: 0,
                term_command: None, source: "transcript".into(),
                ports: vec![], children: vec![], subagents: vec![],
            },
        ];
        let _ = &mut agents;
        AgentsTab {
            agents,
            rate_limits: vec![
                RateLimit { harness: "claude-code".into(), five_hour_pct: Some(35.0), seven_day_pct: Some(12.0), long_window_pct: None, long_window_minutes: None, stale: false },
                RateLimit { harness: "codex".into(), five_hour_pct: Some(88.0), seven_day_pct: None, long_window_pct: Some(41.0), long_window_minutes: Some(43200), stale: true },
            ],
            token_rate: 310,
            cursor: Cursor::default(),
            sort: 0,
            state_filter: None,
            harness_filter: None,
            query: String::new(),
            editing: false,
            show_detail: false,
            detail_focus: false,
            detail_scroll: 0,
            width: 80,
        }
    }

    fn visible(&self) -> Vec<usize> {
        let mut idx: Vec<usize> = self
            .agents
            .iter()
            .enumerate()
            .filter(|(_, a)| {
                if let Some(state) = &self.state_filter
                    && &a.state != state
                {
                    return false;
                }
                if let Some(h) = &self.harness_filter
                    && &a.harness != h
                {
                    return false;
                }
                if !self.query.is_empty() {
                    let q = self.query.to_lowercase();
                    let hay = format!("{} {} {} {} {}", a.task.as_deref().unwrap_or(""), a.repo, a.branch, a.harness, a.cwd).to_lowercase();
                    if !hay.contains(&q) {
                        return false;
                    }
                }
                true
            })
            .map(|(i, _)| i)
            .collect();
        idx.sort_by(|&a, &b| {
            let (x, y) = (&self.agents[a], &self.agents[b]);
            let ord = match SORTS[self.sort] {
                "attention" => attention_rank(&x.state).cmp(&attention_rank(&y.state)),
                "recent" => y.last_activity.cmp(&x.last_activity),
                "harness" => x.harness.cmp(&y.harness),
                "repo" => x.repo.cmp(&y.repo),
                _ => std::cmp::Ordering::Equal,
            };
            ord.then_with(|| x.id.cmp(&y.id))
        });
        idx
    }

    fn detail(&self, idx: usize) -> Vec<Row> {
        let a = &self.agents[idx];
        let mut out = vec![
            line(bold(&a.id, tui_kit::TEXT)),
            line(seg(format!("{} {} · {}@{}", agent_glyph(&a.state), a.state, a.repo, a.branch), tui_kit::MUTED)),
            blank(),
        ];
        let field = |name: &str, value: String| Row::new(vec![
            seg(format!("{name:<13}"), tui_kit::MUTED),
            seg(value, tui_kit::TEXT),
        ]);
        out.push(field("task", a.task.clone().unwrap_or_else(|| "-".into())));
        out.push(field("repo", format!("{}@{}", a.repo, a.branch)));
        out.push(field("directory", a.cwd.clone()));
        out.push(field("model", a.model.clone().unwrap_or_else(|| "-".into())));
        out.push(field("pid", a.pid.map(|p| p.to_string()).unwrap_or_else(|| "-".into())));
        out.push(field("last seen", a.last_activity.clone().unwrap_or_else(|| "-".into())));
        out.push(field("tokens", a.tokens.map(token_text).unwrap_or_else(|| "-".into())));
        if let Some(pct) = a.context_pct {
            out.push(Row::new(vec![
                seg(format!("{:<13}", "context"), tui_kit::MUTED),
                seg(format!("{} {}% of {}", gauge(Some(pct), 8), pct_text(Some(pct)), a.context_window.map(|w| w.to_string()).unwrap_or_else(|| "?".into())), tui_kit::TEXT),
            ]));
        }
        if !a.turn_tokens.is_empty() {
            out.push(Row::new(vec![
                seg(format!("{:<13}", "turns"), tui_kit::MUTED),
                seg(spark(&a.turn_tokens, 24), tui_kit::TEXT),
            ]));
        }
        out.push(field("sources", a.source.clone()));
        if let Some(cmd) = &a.term_command {
            out.push(field("terminal", cmd.clone()));
        }
        if !a.ports.is_empty() {
            out.push(blank());
            out.push(line(bold("Ports", tui_kit::FAINT)));
            for (port, pid, cmd) in &a.ports {
                out.push(line(seg(format!("{port}  pid {pid}  {cmd}"), tui_kit::TEXT)));
            }
        }
        if !a.children.is_empty() {
            out.push(blank());
            out.push(line(bold("Children", tui_kit::FAINT)));
            for (pid, cmd) in &a.children {
                out.push(line(seg(format!("{pid}  {cmd}"), tui_kit::TEXT)));
            }
        }
        if !a.subagents.is_empty() {
            out.push(blank());
            out.push(line(bold("Subagents", tui_kit::FAINT)));
            for (name, state, tokens) in &a.subagents {
                out.push(line(seg(format!("{name}  {state}  {} tok", token_text(*tokens)), tui_kit::TEXT)));
            }
        }
        out
    }
}

impl Tab for AgentsTab {
    fn id(&self) -> &'static str {
        "agents"
    }

    fn title(&self) -> &'static str {
        "Agents"
    }

    fn render(&mut self, w: u16, _h: u16) -> TabView {
        self.width = w;
        let visible = self.visible();
        self.cursor.clamp(visible.len());
        let mut header: Vec<Row> = Vec::new();
        for rl in &self.rate_limits {
            let mut text = format!("{}  5h {} {}%", rl.harness, gauge(rl.five_hour_pct, 8), pct_text(rl.five_hour_pct));
            if let Some(pct) = rl.seven_day_pct {
                text.push_str(&format!("  7d {} {}%", gauge(Some(pct), 8), pct_text(Some(pct))));
            }
            if let Some(pct) = rl.long_window_pct {
                let name = match rl.long_window_minutes {
                    Some(m) if m >= 1440 => format!("{}d", m / 1440),
                    Some(m) => format!("{}h", m / 60),
                    None => "30d".into(),
                };
                text.push_str(&format!("  {name} {} {}%", gauge(Some(pct), 8), pct_text(Some(pct))));
            }
            if rl.stale {
                text.push_str("  stale");
            }
            header.push(line(seg(text, tui_kit::MUTED)));
        }
        header.push(line(seg(
            format!("sort: {}  ~ guessed from files", SORTS[self.sort]),
            tui_kit::FAINT,
        )));
        let body: Vec<Row> = visible
            .iter()
            .enumerate()
            .map(|(i, &idx)| {
                let a = &self.agents[idx];
                let inferred = a.source != "monitor";
                let mark = if inferred { "~" } else { "" };
                selectable(
                    Row::new(vec![
                        seg(format!("{} {}{}  ", agent_glyph(&a.state), a.state, mark), tui_kit::TEXT),
                        seg(format!("{}@{}", a.repo, a.branch), tui_kit::TEXT),
                    ]),
                    i == self.cursor.at,
                )
            })
            .collect();
        let detail = visible.get(self.cursor.at).map(|&idx| self.detail(idx)).unwrap_or_default();
        TabView {
            sidebar: Sidebar {
                header,
                body,
                selected: self.cursor.at,
                footer: Vec::new(),
            },
            detail,
            show_detail: tui_kit::is_narrow(w) && self.show_detail,
            scroll: if self.detail_focus { self.detail_scroll } else { 0 },
        }
    }

    fn key(&mut self, key: KeyEvent) -> Flow {
        if self.editing {
            match key.code {
                KeyCode::Enter => self.editing = false,
                KeyCode::Esc => {
                    self.query.clear();
                    self.editing = false;
                }
                KeyCode::Backspace => {
                    self.query.pop();
                }
                KeyCode::Char(c) if !key.modifiers.contains(KeyModifiers::CONTROL) => self.query.push(c),
                _ => {}
            }
            self.cursor.at = 0;
            return Flow::Continue;
        }
        if self.detail_focus {
            match key.code {
                KeyCode::Char('j') | KeyCode::Down => self.detail_scroll += 1,
                KeyCode::Char('k') | KeyCode::Up => self.detail_scroll = self.detail_scroll.saturating_sub(1),
                KeyCode::Esc | KeyCode::Enter => self.detail_focus = false,
                _ => {}
            }
            return Flow::Continue;
        }
        match key.code {
            KeyCode::Char('j') | KeyCode::Down => self.cursor.down(1, self.visible().len()),
            KeyCode::Char('k') | KeyCode::Up => self.cursor.up(1),
            KeyCode::Char('s') => {
                self.sort = (self.sort + 1) % SORTS.len();
                self.cursor.at = 0;
            }
            KeyCode::Char('f') => {
                let states: Vec<&str> = {
                    let mut v: Vec<&str> = self.agents.iter().map(|a| a.state.as_str()).collect();
                    v.sort_unstable();
                    v.dedup();
                    v
                };
                let next = match &self.state_filter {
                    None => states.first().map(|s| s.to_string()),
                    Some(cur) => {
                        let pos = states.iter().position(|s| *s == cur.as_str()).unwrap_or(0);
                        states.get((pos + 1) % states.len()).map(|s| s.to_string())
                    }
                };
                self.state_filter = next;
                self.cursor.at = 0;
            }
            KeyCode::Char('H') => {
                let harnesses: Vec<&str> = {
                    let mut v: Vec<&str> = self.agents.iter().map(|a| a.harness.as_str()).collect();
                    v.sort_unstable();
                    v.dedup();
                    v
                };
                let next = match &self.harness_filter {
                    None => harnesses.first().map(|s| s.to_string()),
                    Some(cur) => {
                        let pos = harnesses.iter().position(|s| *s == cur.as_str()).unwrap_or(0);
                        harnesses.get((pos + 1) % harnesses.len()).map(|s| s.to_string())
                    }
                };
                self.harness_filter = next;
                self.cursor.at = 0;
            }
            KeyCode::Char('/') => self.editing = true,
            KeyCode::Enter => {
                if tui_kit::is_narrow(self.width) {
                    self.show_detail = !self.show_detail;
                } else {
                    self.detail_focus = true;
                    self.detail_scroll = 0;
                }
            }
            KeyCode::Esc => {
                if self.show_detail {
                    self.show_detail = false;
                } else if self.state_filter.is_some() {
                    self.state_filter = None;
                } else if self.harness_filter.is_some() {
                    self.harness_filter = None;
                } else if !self.query.is_empty() {
                    self.query.clear();
                }
            }
            _ => {}
        }
        Flow::Continue
    }

    fn bindings(&self) -> Vec<Binding<()>> {
        let b = |keys: &'static [&'static str], show: &'static str, short: &'static str, help: &'static str| Binding { action: (), keys, show, short, help };
        vec![
            b(&["j", "down"], "↑↓", "move", "move between agents"),
            b(&["s"], "s", "sort", "cycle attention / recent / harness / repo"),
            b(&["f"], "f", "state filter", "cycle the state filter"),
            b(&["H"], "H", "harness filter", "cycle the harness filter"),
            b(&["/"], "/", "filter", "filter by task, repo, branch, harness or directory"),
            b(&["enter"], "enter", "details", "open the selected agent"),
        ]
    }

    fn header_right(&self) -> Vec<tui_kit::ratatui::text::Span<'static>> {
        vec![seg(format!("{} agents · {} tok/s", self.agents.len(), self.token_rate), tui_kit::MUTED)]
    }
}
