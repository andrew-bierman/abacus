//! Board tab: channels, recent threads and open tasks, with the selected
//! one in full in the detail pane. Ports `internal/tui/board_section.go`'s
//! `connectedView` / `threadBody` / `taskBody`.
//!
//! The report structs mirror the Go `core.BoardReport` JSON field names.
//! They are local until @core lands the shared `abacus-core` types, then
//! `From<abacus_core::BoardReport>` conversions replace them.

use serde::Deserialize;
use tui_kit::ratatui::crossterm::event::KeyEvent;
use tui_kit::theme::{FAINT, MUTED, TEXT, seg};
use tui_kit::{Binding, Flow, Row, Sidebar, blank, line};

use crate::render::{or_dash, search_age};
use crate::{Tab, TabView};

#[derive(Debug, Clone, Default, Deserialize)]
pub struct BoardChannel {
    pub path: String,
    #[serde(default)]
    pub threads: i64,
    #[serde(default)]
    pub messages: i64,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct BoardMessage {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub channel: String,
    #[serde(default)]
    pub author: String,
    #[serde(default)]
    pub at: String,
    #[serde(default)]
    pub text: String,
    #[serde(default)]
    pub cut: bool,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct BoardThread {
    pub root: BoardMessage,
    #[serde(default)]
    pub replies: i64,
    #[serde(default)]
    pub last: Option<Box<BoardMessage>>,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct BoardTask {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub channel: String,
    #[serde(default)]
    pub text: String,
    #[serde(default)]
    pub state: String,
    #[serde(default)]
    pub claimant: String,
    #[serde(default)]
    pub until: String,
    #[serde(default)]
    pub cut: bool,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct BoardReport {
    #[serde(default)]
    pub domain: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub state: String,
    #[serde(default)]
    pub source: String,
    #[serde(default)]
    pub summary: String,
    #[serde(default)]
    pub reason: String,
    #[serde(default)]
    pub channels: Vec<BoardChannel>,
    #[serde(default)]
    pub threads: Vec<BoardThread>,
    #[serde(default)]
    pub tasks: Vec<BoardTask>,
    #[serde(default)]
    pub truncated: String,
}

pub struct BoardTab {
    report: BoardReport,
    cursor: usize,
    drilled: bool,
}

impl BoardTab {
    pub fn new(report: BoardReport) -> Self {
        BoardTab {
            report,
            cursor: 0,
            drilled: false,
        }
    }

    fn row_count(&self) -> usize {
        self.report.threads.len() + self.report.tasks.len()
    }

    fn clamp(&mut self) {
        self.cursor = self.cursor.min(self.row_count().saturating_sub(1));
    }

    /// `#15 in dev/web by ada Nov 22 20:12` — the thread header line.
    fn thread_header(t: &BoardThread) -> String {
        format!(
            "#{} in {} by {} {}",
            t.root.id,
            or_dash(&t.root.channel),
            or_dash(&t.root.author),
            when(&t.root.at)
        )
    }

    fn thread_detail(t: &BoardThread, w: usize) -> Vec<Row> {
        let mut out = vec![line(seg(Self::thread_header(t), TEXT))];
        for l in wrap_text(&t.root.text, w) {
            out.push(line(seg(l, TEXT)));
        }
        if t.replies == 0 {
            out.push(line(seg("no replies", TEXT)));
        } else {
            out.push(line(seg(
                format!("{} {}, latest:", t.replies, if t.replies == 1 { "reply" } else { "replies" }),
                TEXT,
            )));
            if let Some(last) = &t.last {
                out.push(line(seg(
                    format!("#{} by {} {}", last.id, or_dash(&last.author), when(&last.at)),
                    TEXT,
                )));
                for l in wrap_text(&last.text, w) {
                    out.push(line(seg(l, TEXT)));
                }
            }
        }
        out
    }

    fn task_detail(t: &BoardTask, w: usize) -> Vec<Row> {
        let mut out = vec![line(seg(
            format!("task #{} in {}: {}", t.id, or_dash(&t.channel), or_dash(&t.state)),
            TEXT,
        ))];
        if !t.claimant.is_empty() {
            out.push(line(seg(
                format!("held by {} until {}", t.claimant, or_dash(&when(&t.until))),
                TEXT,
            )));
        }
        for l in wrap_text(&t.text, w) {
            out.push(line(seg(l, TEXT)));
        }
        out
    }

    fn detail(&self, w: usize) -> Vec<Row> {
        if self.cursor < self.report.threads.len() {
            Self::thread_detail(&self.report.threads[self.cursor], w)
        } else if let Some(t) = self.report.tasks.get(self.cursor - self.report.threads.len()) {
            Self::task_detail(t, w)
        } else {
            vec![line(seg("select a row", MUTED))]
        }
    }

    fn sidebar(&self) -> Sidebar {
        let mut header: Vec<Row> = Vec::new();
        let title = if self.report.title.is_empty() {
            "Board".to_string()
        } else {
            self.report.title.clone()
        };
        header.push(line(seg(format!("▸ {title}"), TEXT)));
        if !self.report.summary.is_empty() {
            header.push(line(seg(self.report.summary.clone(), MUTED)));
        }
        if !self.report.reason.is_empty() {
            header.push(line(seg(self.report.reason.clone(), MUTED)));
        }
        if !self.report.truncated.is_empty() {
            header.push(line(seg(self.report.truncated.clone(), MUTED)));
        }
        header.push(blank());
        header.push(line(seg("Channels", TEXT)));
        if self.report.channels.is_empty() {
            header.push(line(seg("no channels yet", MUTED)));
        } else {
            let names: Vec<String> = self
                .report
                .channels
                .iter()
                .map(|c| {
                    if c.threads > 0 {
                        format!("{} ({})", c.path, c.threads)
                    } else {
                        c.path.clone()
                    }
                })
                .collect();
            for l in wrap_text(&names.join(" · "), 72) {
                header.push(line(seg(l, MUTED)));
            }
        }
        header.push(blank());
        header.push(line(seg("Recent threads", TEXT)));

        let mut body: Vec<Row> = Vec::new();
        if self.report.threads.is_empty() {
            body.push(line(seg("no threads yet", MUTED)));
        }
        for (i, t) in self.report.threads.iter().enumerate() {
            let selected = i == self.cursor;
            let mut spans = vec![seg(
                format!("{} #{}", if selected { "▸" } else { " " }, t.root.id),
                TEXT,
            )];
            if !t.root.channel.is_empty() {
                spans.push(seg(format!("  {}", t.root.channel), MUTED));
            }
            if !t.root.author.is_empty() {
                spans.push(seg(format!("  {}", t.root.author), MUTED));
            }
            let age = age_of(&t.root.at);
            if !age.is_empty() {
                spans.push(seg(format!("  {age}"), MUTED));
            }
            let first = first_line(&t.root.text);
            if !first.is_empty() {
                spans.push(seg(format!("  {first}"), TEXT));
            }
            body.push(Row::new(spans));
        }
        body.push(blank());
        body.push(line(seg("Tasks", TEXT)));
        if self.report.tasks.is_empty() {
            body.push(line(seg("no open tasks", MUTED)));
        }
        for (j, t) in self.report.tasks.iter().enumerate() {
            let idx = self.report.threads.len() + j;
            let selected = idx == self.cursor;
            let mut spans = vec![seg(
                format!("{} #{}", if selected { "▸" } else { " " }, t.id),
                TEXT,
            )];
            if !t.state.is_empty() {
                spans.push(seg(format!("  {}", t.state), MUTED));
            }
            if !t.claimant.is_empty() {
                spans.push(seg(format!("  {}", t.claimant), MUTED));
            }
            let first = first_line(&t.text);
            if !first.is_empty() {
                spans.push(seg(format!("  {first}"), TEXT));
            }
            body.push(Row::new(spans));
        }
        Sidebar {
            header,
            body,
            selected: self.cursor,
            footer: Vec::new(),
        }
    }
}

impl Tab for BoardTab {
    fn id(&self) -> &'static str {
        "board"
    }

    fn title(&self) -> &'static str {
        "Board"
    }

    fn render(&mut self, w: u16, h: u16) -> TabView {
        self.clamp();
        let detail_w = (w as usize).saturating_sub(4).max(8);
        TabView {
            sidebar: self.sidebar(),
            detail: self.detail(detail_w),
            show_detail: self.drilled,
            scroll: 0,
        }
    }

    fn key(&mut self, key: KeyEvent) -> Flow {
        use tui_kit::ratatui::crossterm::event::KeyCode;
        match key.code {
            KeyCode::Up | KeyCode::Char('k') => {
                self.cursor = self.cursor.saturating_sub(1);
            }
            KeyCode::Down | KeyCode::Char('j') => {
                self.cursor = (self.cursor + 1).min(self.row_count().saturating_sub(1));
            }
            KeyCode::Enter => self.drilled = true,
            KeyCode::Esc => self.drilled = false,
            _ => {}
        }
        Flow::Continue
    }

    fn bindings(&self) -> Vec<Binding<()>> {
        vec![
            Binding {
                action: (),
                keys: &["up", "k"],
                show: "↑/k",
                short: "move",
                help: "move the selection",
            },
            Binding {
                action: (),
                keys: &["enter"],
                show: "enter",
                short: "details",
                help: "show the selected thread or task in full",
            },
            Binding {
                action: (),
                keys: &["esc"],
                show: "esc",
                short: "back",
                help: "back to the list",
            },
        ]
    }
}

/// `Jan 2 15:04` for an RFC 3339 timestamp, or `-` when unparseable.
fn when(iso: &str) -> String {
    chrono::DateTime::parse_from_rfc3339(iso)
        .map(|t| t.format("%b %-d %H:%M").to_string())
        .unwrap_or_else(|_| "-".to_string())
}

/// How long ago an RFC 3339 timestamp was (`15h`, `3m`, `2d`), or `-`.
fn age_of(iso: &str) -> String {
    match chrono::DateTime::parse_from_rfc3339(iso) {
        Ok(t) => search_age((chrono::Utc::now() - t).to_std().unwrap_or_default()),
        Err(_) => String::new(),
    }
}

fn first_line(s: &str) -> String {
    s.trim().lines().next().unwrap_or("").trim().to_string()
}

/// Word-wrap `text` to `w` cells (hard-breaking long words), as the Go
/// `wrap` does. Returns at most the wrapped lines; empty text yields none.
fn wrap_text(text: &str, w: usize) -> Vec<String> {
    if text.is_empty() || w == 0 {
        return Vec::new();
    }
    let mut out = Vec::new();
    for raw in text.split('\n') {
        let mut line = String::new();
        for word in raw.split_whitespace() {
            if !line.is_empty() && line.chars().count() + 1 + word.chars().count() > w {
                out.push(std::mem::take(&mut line));
            }
            if word.chars().count() > w {
                // Hard-break an over-long word.
                let mut rest = word;
                while rest.chars().count() > w {
                    let cut: String = rest.chars().take(w).collect();
                    if !line.is_empty() {
                        out.push(std::mem::take(&mut line));
                    }
                    out.push(cut);
                    rest = &rest[rest.char_indices().nth(w).map(|(i, _)| i).unwrap_or(rest.len())..];
                }
                if !line.is_empty() {
                    line.push(' ');
                }
                line.push_str(rest);
            } else {
                if !line.is_empty() {
                    line.push(' ');
                }
                line.push_str(word);
            }
        }
        if !line.is_empty() {
            out.push(line);
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;
    use tui_kit::theme::BG;

    fn row_text(row: &Row) -> String {
        row.line(120, BG)
            .spans
            .iter()
            .map(|s| s.content.as_ref())
            .collect::<String>()
            .trim_end()
            .to_string()
    }

    fn demo() -> BoardReport {
        serde_json::from_str(
            r#"{
              "domain":"board","title":"Board","state":"connected","source":"live",
              "summary":"4 channels, 2 recent threads, 2 open tasks",
              "channels":[{"path":"dev/web","threads":3},{"path":"work","threads":3},{"path":"dev","threads":1},{"path":"ops"}],
              "threads":[{
                "root":{"id":"15","channel":"dev/web","author":"ada","at":"2026-11-22T20:12:05Z","text":"checkout times out for carts over 40 items, started after the 14:02 deploy"},
                "replies":2,
                "last":{"id":"17","channel":"dev/web","author":"ada/claude","at":"2026-11-22T20:14:40Z","text":"rolled back to d4e5f6; watching the error rate"}
              }],
              "tasks":[
                {"id":"16","channel":"work","text":"fix CVE-123 in acme/web","state":"claimed","claimant":"codex via ada","until":"2026-11-22T21:09:29Z"},
                {"id":"6","channel":"work","text":"review the fix","state":"ready"}
              ]
            }"#,
        )
        .unwrap()
    }

    #[test]
    fn sidebar_lists_channels_threads_and_tasks() {
        let mut tab = BoardTab::new(demo());
        let view = tab.render(80, 30);
        let texts: Vec<String> = view
            .sidebar
            .header
            .iter()
            .chain(view.sidebar.body.iter())
            .map(row_text)
            .collect();
        let joined = texts.join("\n");
        assert!(joined.contains("4 channels, 2 recent threads, 2 open tasks"), "{joined}");
        assert!(joined.contains("dev/web (3)"), "{joined}");
        assert!(joined.contains("#15"), "{joined}");
        assert!(joined.contains("#16"), "{joined}");
        assert!(joined.contains("claimed"), "{joined}");
        assert!(joined.contains("#6"), "{joined}");
    }

    #[test]
    fn detail_shows_selected_thread_with_latest_reply() {
        let mut tab = BoardTab::new(demo());
        let view = tab.render(80, 30);
        let texts: Vec<String> = view.detail.iter().map(row_text).collect();
        let joined = texts.join("\n");
        assert!(joined.contains("#15 in dev/web by ada"), "{joined}");
        assert!(joined.contains("2 replies, latest:"), "{joined}");
        assert!(joined.contains("#17 by ada/claude"), "{joined}");
        assert!(joined.contains("rolled back to d4e5f6"), "{joined}");
    }

    #[test]
    fn cursor_moves_threads_then_tasks_and_detail_follows() {
        let mut tab = BoardTab::new(demo());
        let down = |tab: &mut BoardTab| {
            tab.key(tui_kit::ratatui::crossterm::event::KeyEvent::new(
                tui_kit::ratatui::crossterm::event::KeyCode::Down,
                tui_kit::ratatui::crossterm::event::KeyModifiers::NONE,
            ));
        };
        down(&mut tab); // task #16
        let view = tab.render(80, 30);
        let joined: Vec<String> = view.detail.iter().map(row_text).collect();
        assert!(joined.join("\n").contains("task #16 in work: claimed"), "{joined:?}");
        down(&mut tab); // task #6
        let view = tab.render(80, 30);
        let joined: Vec<String> = view.detail.iter().map(row_text).collect();
        assert!(joined.join("\n").contains("task #6 in work: ready"), "{joined:?}");
        down(&mut tab); // clamps at the last row
        assert_eq!(tab.cursor, 2);
    }

    #[test]
    fn empty_report_says_so() {
        let mut tab = BoardTab::new(BoardReport::default());
        let view = tab.render(80, 30);
        let joined: Vec<String> = view
            .sidebar
            .header
            .iter()
            .chain(view.sidebar.body.iter())
            .map(row_text)
            .collect();
        assert!(joined.join("\n").contains("no channels yet"));
        assert!(joined.join("\n").contains("no threads yet"));
    }

    #[test]
    fn wrap_breaks_long_words() {
        let lines = wrap_text("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa bb", 10);
        assert!(lines.iter().all(|l| l.chars().count() <= 10), "{lines:?}");
        assert!(lines.join(" ").contains("bb"));
    }
}
