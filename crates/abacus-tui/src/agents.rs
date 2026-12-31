//! The Agents tab: every coding agent the fleet can see, with rate limits,
//! context and terminal detail. Everything comes from `abacus_core::AgentsReport`.

use abacus_core::{Agent, AgentsReport, RateLimit, WorkspaceItem, WorkspaceReport, demo_agents, demo_workspace};
use chrono::{DateTime, Duration, Utc};
use tui_kit::ratatui::Frame;
use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent, KeyModifiers};
use tui_kit::ratatui::layout::Rect;
use tui_kit::ratatui::style::Style;
use tui_kit::ratatui::text::{Line, Span};
use tui_kit::{Binding, Flow, MUTED, PINK, TEXT};
use unicode_width::UnicodeWidthStr;

use crate::Tab;
use crate::render::{
    agent_glyph, draw_lines, gauge, pane, pct_text, short_duration, spark, split_panes, token_text,
};

const SORTS: [&str; 4] = ["attention", "recent", "harness", "repo"];

fn harness_title(id: &str) -> &str {
    match id {
        "claude-code" => "Claude Code",
        "codex" => "Codex",
        "gemini" => "Gemini CLI",
        "opencode" => "OpenCode",
        "aider" => "Aider",
        "pi" => "pi",
        "copilot" => "Copilot CLI",
        "qwen" => "Qwen Code",
        "grok" => "Grok",
        "hermes" => "Hermes",
        _ => id,
    }
}

fn guess(a: &Agent) -> bool {
    a.source != "monitor" && a.source != "hook"
}

fn agent_age(last_activity: &str, now: DateTime<Utc>) -> String {
    let Ok(t) = DateTime::parse_from_rfc3339(last_activity) else {
        return String::new();
    };
    let d = now.signed_duration_since(t.with_timezone(&Utc));
    if d < Duration::zero() {
        "0s".into()
    } else if d < Duration::minutes(1) {
        format!("{}s", d.num_seconds())
    } else if d < Duration::hours(1) {
        format!("{}m", d.num_minutes())
    } else if d < Duration::hours(48) {
        format!("{}h", d.num_hours())
    } else {
        format!("{}d", d.num_hours() / 24)
    }
}

fn agent_where(a: &Agent) -> String {
    let mut w = a.repo.clone();
    if !a.branch.is_empty() {
        w.push('@');
        w.push_str(&a.branch);
    }
    if w.is_empty() && !a.cwd.is_empty() {
        w = std::path::Path::new(&a.cwd)
            .file_name()
            .map(|s| s.to_string_lossy().into_owned())
            .unwrap_or_default();
    }
    w
}

fn evidence(a: &Agent) -> String {
    if guess(a) {
        format!("~{}", a.source)
    } else {
        a.source.clone()
    }
}

#[derive(Clone, Copy)]
struct Col {
    min: usize,
    max: usize,
    prio: u8,
    right: bool,
}

fn agent_table(inner_width: usize) -> Vec<Col> {
    let mut cols = vec![
        Col { min: 10, max: 10, prio: 0, right: false },
        Col { min: 11, max: 11, prio: 1, right: false },
        Col { min: 10, max: 26, prio: 0, right: false },
        Col { min: 12, max: 0, prio: 2, right: false },
        Col { min: 4, max: 4, prio: 1, right: true },
        Col { min: 9, max: 9, prio: 3, right: false },
        Col { min: 10, max: 11, prio: 4, right: false },
    ];
    let mut spare = inner_width as isize - 10;
    for c in &cols[..6] {
        spare -= c.min as isize;
    }
    if spare > 0 {
        let spare = spare as usize;
        cols[2].min = (cols[2].min + spare / 2).min(26);
        cols[3].min = (cols[3].min + spare - spare / 2).min(24);
    }
    cols
}

fn fit_widths(cols: &[Col], widest: &[usize], w: usize) -> Vec<usize> {
    let mut cols: Vec<Col> = cols.to_vec();
    for (i, c) in cols.iter_mut().enumerate() {
        let most = widest.get(i).copied().unwrap_or(1).max(1);
        let least = c.min.max(1);
        c.min = least.min(most);
        if c.max > 0 {
            c.max = c.max.min(most).max(c.min);
        }
    }
    let mut out = vec![0usize; cols.len()];
    if w == 0 || cols.is_empty() {
        return out;
    }
    let gap = 2usize;
    let mut order: Vec<usize> = (0..cols.len()).collect();
    order.sort_by_key(|&i| cols[i].prio);
    let mut n = order.len();
    let mut need: usize = gap * (n - 1) + cols.iter().map(|c| c.min.max(1)).sum::<usize>();
    while n > 1 && need > w {
        n -= 1;
        need -= cols[order[n]].min.max(1) + gap;
    }
    if n == 1 && cols[order[0]].min.max(1) > w {
        out[order[0]] = w;
        return out;
    }
    let mut extra = w - need;
    for &i in &order[..n] {
        out[i] = cols[i].min.max(1);
    }
    for &i in &order[..n] {
        if cols[i].max > 0 && extra > 0 {
            let add = extra.min(cols[i].max.max(cols[i].min) - cols[i].min);
            out[i] += add;
            extra -= add;
        }
    }
    let open: Vec<usize> = order[..n].iter().copied().filter(|&i| cols[i].max == 0).collect();
    for (k, &i) in open.iter().enumerate() {
        let share = extra / open.len() + usize::from(k < extra % open.len());
        out[i] += share;
    }
    out
}

fn pad_cell(text: &str, width: usize, right: bool) -> String {
    let cell = tui_kit::fit(text, width);
    let pad = width.saturating_sub(cell.as_str().width());
    if right {
        format!("{}{}", " ".repeat(pad), cell)
    } else {
        format!("{}{}", cell, " ".repeat(pad))
    }
}

fn fit_display(text: &str, width: usize) -> String {
    tui_kit::fit(text, width)
}

fn wrap_words(text: &str, width: usize) -> Vec<String> {
    if width == 0 {
        return Vec::new();
    }
    let mut out: Vec<String> = Vec::new();
    let mut line = String::new();
    for word in text.split_whitespace() {
        let w = word.width();
        if !line.is_empty() && line.width() + 1 + w > width {
            out.push(std::mem::take(&mut line));
        }
        if !line.is_empty() {
            line.push(' ');
        }
        if w > width {
            line.push_str(&tui_kit::fit(word, width));
        } else {
            line.push_str(word);
        }
    }
    if !line.is_empty() {
        out.push(line);
    }
    if out.is_empty() {
        out.push(String::new());
    }
    out
}

fn valid_item_id(id: &str) -> bool {
    let mut chars = id.chars();
    let Some(first) = chars.next() else {
        return false;
    };
    if !first.is_ascii_alphanumeric() {
        return false;
    }
    chars.all(|c| c.is_ascii_alphanumeric() || c == '.' || c == '_' || c == '-')
}

fn agent_name(a: &Agent) -> &str {
    if a.worktree.is_empty() {
        &a.repo
    } else {
        &a.worktree
    }
}

pub struct AgentsTab {
    report: AgentsReport,
    workspace: WorkspaceReport,
    cursor: usize,
    sort: usize,
    state_filter: Option<String>,
    harness_filter: Option<String>,
    query: String,
    editing: bool,
    drilled: bool,
    detail_scroll: usize,
}

impl AgentsTab {
    pub fn demo() -> Self {
        let report = demo_agents();
        let mut names = std::collections::HashMap::new();
        for a in &report.agents {
            *names.entry(agent_name(a).to_string()).or_insert(0usize) += 1;
        }
        let mut items = Vec::new();
        for a in &report.agents {
            let name = agent_name(a);
            if valid_item_id(name) && names.get(name).copied() == Some(1) {
                items.push(WorkspaceItem::new("agent", name));
            }
        }
        let workspace = demo_workspace(&items);
        AgentsTab {
            report,
            workspace,
            cursor: 0,
            sort: 0,
            state_filter: None,
            harness_filter: None,
            query: String::new(),
            editing: false,
            drilled: false,
            detail_scroll: 0,
        }
    }

    fn states(&self) -> Vec<String> {
        let mut out = Vec::new();
        for s in ["waiting", "error", "running", "idle", "unknown", "stopped"] {
            if self.report.agents.iter().any(|a| a.state == s) {
                out.push(s.to_string());
            }
        }
        out
    }

    fn harnesses(&self) -> Vec<String> {
        let mut out = Vec::new();
        for a in &self.report.agents {
            if !out.contains(&a.harness) {
                out.push(a.harness.clone());
            }
        }
        out
    }

    fn visible(&self) -> Vec<&Agent> {
        let q = self.query.to_lowercase();
        let mut list: Vec<&Agent> = self
            .report
            .agents
            .iter()
            .filter(|a| {
                if let Some(st) = &self.state_filter
                    && &a.state != st
                {
                    return false;
                }
                if let Some(h) = &self.harness_filter
                    && &a.harness != h
                {
                    return false;
                }
                if !q.is_empty() {
                    let hay = format!(
                        "{} {} {} {} {}",
                        a.task, a.repo, a.branch, a.harness, a.cwd
                    )
                    .to_lowercase();
                    if !hay.contains(&q) {
                        return false;
                    }
                }
                true
            })
            .collect();
        match SORTS[self.sort] {
            "recent" => list.sort_by(|a, b| b.last_activity.cmp(&a.last_activity)),
            "harness" => list.sort_by(|a, b| a.harness.cmp(&b.harness)),
            "repo" => list.sort_by(|a, b| a.repo.cmp(&b.repo)),
            _ => {}
        }
        list
    }

    fn strip_lines(&self, width: usize, now: DateTime<Utc>) -> Vec<Line<'static>> {
        let mut out = Vec::new();
        for l in &self.report.rate_limits {
            let mut parts: Vec<String> = Vec::new();
            parts.push(quota_title(l));
            if let Some(p) = l.five_hour_pct {
                parts.push(self.limit_part(
                    &window_label(l.short_window_minutes, "5h"),
                    p,
                    &l.five_hour_resets_at,
                    l.stale,
                    now,
                ));
            }
            if let Some(p) = l.seven_day_pct {
                parts.push(self.limit_part(
                    &window_label(l.long_window_minutes, "7d"),
                    p,
                    &l.seven_day_resets_at,
                    l.stale,
                    now,
                ));
            }
            if parts.len() > 1 {
                if l.stale {
                    parts.push("stale".into());
                }
                out.push(Line::from(Span::styled(
                    fit_display(&parts.join("  "), width),
                    Style::new().fg(TEXT),
                )));
            }
        }
        let n = self.report.orphan_ports.len();
        if n > 0 {
            let ports: Vec<String> = self
                .report
                .orphan_ports
                .iter()
                .map(|p| p.port.to_string())
                .collect();
            let noun = if n == 1 { "port" } else { "ports" };
            out.push(Line::from(Span::styled(
                fit_display(
                    &format!(
                        "{n} {noun} still open after their agent ended: {}",
                        ports.join(", ")
                    ),
                    width,
                ),
                Style::new().fg(tui_kit::AMBER),
            )));
        }
        out
    }

    fn limit_part(
        &self,
        label: &str,
        pct: f64,
        resets: &str,
        stale: bool,
        now: DateTime<Utc>,
    ) -> String {
        let bar = gauge(Some(pct), 8);
        let pct_text = pct_text(Some(pct));
        if stale {
            return format!("{label} {bar} {pct_text}");
        }
        let mut out = format!("{label} {bar} {pct_text}");
        if let Ok(t) = DateTime::parse_from_rfc3339(resets) {
            let d = t.with_timezone(&Utc).signed_duration_since(now);
            if d > Duration::zero() {
                out.push_str(&format!(" ↻{}", short_duration(d.to_std().unwrap_or_default())));
            }
        }
        out
    }

    fn filter_line(&self) -> String {
        let mut parts = Vec::new();
        if let Some(s) = &self.state_filter {
            parts.push(format!("state:{s}"));
        }
        if let Some(h) = &self.harness_filter {
            parts.push(format!("harness:{h}"));
        }
        if self.editing || !self.query.is_empty() {
            let caret = if self.editing { "▏" } else { "" };
            parts.push(format!("/{}{}", self.query, caret));
        }
        parts.push(format!("sort: {}", SORTS[self.sort]));
        parts.push("~ guessed from files".into());
        parts.join("  ")
    }

    fn list_lines(&self, inner_width: usize, height: usize, now: DateTime<Utc>) -> Vec<Line<'static>> {
        let visible = self.visible();
        if visible.is_empty() {
            let msg = if self.report.agents.is_empty() {
                "no agents detected — start a local coding agent"
            } else {
                "no agent matches the filters (esc clears them)"
            };
            let y = height.saturating_sub(1) / 2;
            let mut out: Vec<Line<'static>> = vec![Line::default(); y];
            out.push(Line::from(Span::styled(
                fit_display(msg, inner_width),
                Style::new().fg(MUTED),
            )));
            return out;
        }
        let table_w = inner_width.saturating_sub(2).max(1);
        let cols = agent_table(table_w);
        let mut raws: Vec<Vec<String>> = Vec::with_capacity(visible.len());
        let mut guesses: Vec<bool> = Vec::with_capacity(visible.len());
        for a in &visible {
            let age = agent_age(&a.last_activity, now);
            raws.push(vec![
                a.state.clone(),
                harness_title(&a.harness).to_string(),
                agent_where(a),
                a.task.clone(),
                age,
                pct_text(a.context_pct),
                a.source.clone(),
            ]);
            guesses.push(guess(a));
        }
        let mut widest = vec![1usize; cols.len()];
        for (i, raw) in raws.iter().enumerate() {
            let g = usize::from(guesses[i]);
            widest[0] = widest[0].max(raw[0].width() + 2 + g);
            widest[1] = widest[1].max(raw[1].width());
            widest[2] = widest[2].max(raw[2].width());
            widest[3] = widest[3].max(raw[3].width());
            widest[4] = widest[4].max(raw[4].width());
            widest[5] = widest[5].max(raw[5].width().max(3) + 5);
            widest[6] = widest[6].max(raw[6].width() + g);
        }
        let widths = fit_widths(&cols, &widest, table_w);
        let content_w = inner_width;
        let mut out = Vec::with_capacity(visible.len());
        let span = height.min(visible.len());
        let lo = self
            .cursor
            .saturating_sub(span.saturating_sub(1))
            .min(visible.len().saturating_sub(span));
        let hi = (lo + span).min(visible.len());
        for (idx, a) in visible.iter().enumerate().take(hi).skip(lo) {
            let selected = idx == self.cursor;
            let age = agent_age(&a.last_activity, now);
            let pct = pct_text(a.context_pct);
            let state = format!(
                "{} {}{}",
                agent_glyph(&a.state),
                a.state,
                if guess(a) { "~" } else { "" }
            );
            let where_text = agent_where(a);
            let bar = gauge(a.context_pct, 4);
            let ctx = format!("{} {:<3}", bar, pct);
            let cells = [
                state,
                harness_title(&a.harness).to_string(),
                if where_text.is_empty() { "-".into() } else { where_text },
                if a.task.is_empty() { "-".into() } else { a.task.clone() },
                if age.is_empty() { "-".into() } else { age },
                ctx,
                evidence(a),
            ];
            let mut line = String::from(if selected { "▸ " } else { "  " });
            let mut first = true;
            for (i, width) in widths.iter().enumerate() {
                if *width == 0 {
                    continue;
                }
                if !first {
                    line.push_str("  ");
                }
                first = false;
                let cell = if i < cells.len() { cells[i].as_str() } else { "" };
                line.push_str(&pad_cell(cell, *width, cols[i].right));
            }
            let line = fit_display(&line, content_w);
            let style = if selected {
                Style::new().fg(PINK)
            } else {
                Style::new().fg(TEXT)
            };
            out.push(Line::from(Span::styled(line, style)));
        }
        out
    }

    fn detail_lines(&self, a: &Agent, iw: usize, now: DateTime<Utc>) -> Vec<Line<'static>> {
        let field = |label: &str, value: &str| {
            Line::from(vec![
                Span::styled(format!("{label:<11}"), Style::new().fg(MUTED)),
                Span::styled(
                    if value.is_empty() { "-".to_string() } else { value.to_string() },
                    Style::new().fg(TEXT),
                ),
            ])
        };
        let mut out = vec![Line::from(Span::styled(
            format!("{}  {}", harness_title(&a.harness), a.state),
            Style::new().fg(TEXT),
        ))];
        if guess(a) {
            out.push(Line::from(Span::styled(
                format!("state guessed from {}, not reported by the agent", a.source),
                Style::new().fg(MUTED),
            )));
        }
        out.push(Line::default());
        if !a.task.is_empty() {
            let wrapped = wrap_words(&a.task, iw.saturating_sub(11).max(8));
            for (i, ln) in wrapped.iter().enumerate() {
                let label = if i == 0 { "task" } else { "" };
                out.push(Line::from(vec![
                    Span::styled(format!("{label:<11}"), Style::new().fg(MUTED)),
                    Span::styled(ln.clone(), Style::new().fg(TEXT)),
                ]));
            }
        }
        let mut place = a.repo.clone();
        if !a.branch.is_empty() {
            place.push('@');
            place.push_str(&a.branch);
        }
        if !a.worktree.is_empty() {
            place.push_str(&format!(" (worktree {})", a.worktree));
        }
        out.push(field("where", &place));
        out.push(field("directory", &a.cwd));
        let mut ident = a.model.trim().to_string();
        if a.pid > 0 {
            ident.push_str(&format!("  pid {}", a.pid));
        }
        out.push(field("agent", ident.trim()));
        let age = agent_age(&a.last_activity, now);
        let mut act = if age.is_empty() { String::new() } else { format!("{age} ago") };
        if let Some(t) = a.tokens {
            act.push_str(&format!("  {t} tokens"));
        }
        if let Some(c) = a.cost_usd {
            act.push_str(&format!("  ${c:.2}"));
        }
        out.push(field("last seen", act.trim()));
        if let Some(g) = &a.git {
            let changes = if g.added + g.modified > 0 {
                format!("{} added  {} modified", g.added, g.modified)
            } else {
                "clean".into()
            };
            out.push(field("changes", &changes));
        }
        let mut tail = format!(" {}", pct_text(a.context_pct));
        match (a.context_tokens, a.context_window) {
            (Some(t), Some(w)) => {
                tail.push_str(&format!("  {}/{}", token_text(t), token_text(w)));
            }
            (Some(t), None) => {
                tail.push_str(&format!("  {} tokens", token_text(t)));
            }
            _ => {}
        }
        let gauge_w = iw.saturating_sub(11).saturating_sub(tail.width()).clamp(4, 12);
        let ctx_line = format!(
            "{:<11}{}{}",
            "context",
            gauge(a.context_pct, gauge_w),
            tail
        );
        out.push(Line::from(Span::styled(
            fit_display(&ctx_line, iw),
            Style::new().fg(TEXT),
        )));
        if a.turn_tokens.len() >= 2 {
            let peak = a.turn_tokens.iter().copied().max().unwrap_or(0);
            let note = format!(
                "  last {}  peak {}",
                token_text(*a.turn_tokens.last().unwrap()),
                token_text(peak)
            );
            let sw = iw.saturating_sub(11).saturating_sub(note.width()).clamp(4, 24);
            let line = format!(
                "{:<11}{}{}",
                "turns",
                spark(&a.turn_tokens, sw),
                note
            );
            out.push(Line::from(Span::styled(
                fit_display(&line, iw),
                Style::new().fg(TEXT),
            )));
        }
        out.push(field("seen by", &a.sources.join(", ")));
        let name = agent_name(a);
        let unique = valid_item_id(name)
            && self
                .report
                .agents
                .iter()
                .filter(|x| agent_name(x) == name)
                .count()
                == 1;
        if unique {
            let item = WorkspaceItem::new("agent", name);
            let (placed, cands) = self.workspace.for_item(&item);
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
            }
        } else if valid_item_id(name) {
            out.push(Line::from(Span::styled(
                "terminal lookup skipped: another agent shares this name",
                Style::new().fg(MUTED),
            )));
        }
        if let Some(t) = &a.term {
            out.push(field(&t.kind, &t.ref_));
            if !t.command.is_empty() {
                out.push(Line::from(vec![
                    Span::styled(format!("{:<11}", "go there"), Style::new().fg(MUTED)),
                    Span::styled(t.command.clone(), Style::new().fg(TEXT)),
                ]));
            }
        }
        if !a.subagents.is_empty() {
            out.push(Line::default());
            out.push(Line::from(Span::styled("Subagents", Style::new().fg(TEXT))));
            for (i, sa) in a.subagents.iter().enumerate() {
                let branch = if i + 1 == a.subagents.len() { "└─" } else { "├─" };
                let tok = sa.tokens.map(|t| format!("  {t} tok")).unwrap_or_default();
                out.push(Line::from(Span::styled(
                    fit_display(
                        &format!(" {branch} {}  {}{tok}", sa.name, sa.state),
                        iw,
                    ),
                    Style::new().fg(TEXT),
                )));
            }
        }
        if !a.ports.is_empty() {
            out.push(Line::default());
            out.push(Line::from(Span::styled("Ports", Style::new().fg(TEXT))));
            for p in &a.ports {
                out.push(Line::from(Span::styled(
                    format!("  {}  {}", p.port, p.command),
                    Style::new().fg(TEXT),
                )));
            }
        }
        if !a.children.is_empty() {
            out.push(Line::default());
            out.push(Line::from(Span::styled("Child processes", Style::new().fg(TEXT))));
            for c in &a.children {
                let mem = c
                    .mem_kb
                    .map(|m| format!("  {} MB", m / 1024))
                    .unwrap_or_default();
                out.push(Line::from(Span::styled(
                    fit_display(&format!("  {}{mem}", c.command), iw),
                    Style::new().fg(TEXT),
                )));
            }
        }
        out
    }
}

fn quota_title(l: &RateLimit) -> String {
    let mut title = harness_title(&l.harness).to_string();
    if !l.account.is_empty() {
        title.push(' ');
        title.push_str(&l.account);
    }
    if !l.plan.is_empty() {
        title.push_str(&format!(" ({})", l.plan));
    }
    title
}

fn window_label(minutes: i64, def: &str) -> String {
    if minutes <= 0 {
        def.to_string()
    } else if minutes % (24 * 60) == 0 {
        format!("{}d", minutes / (24 * 60))
    } else if minutes % 60 == 0 {
        format!("{}h", minutes / 60)
    } else {
        format!("{minutes}m")
    }
}

impl Tab for AgentsTab {
    fn id(&self) -> &'static str {
        "agents"
    }

    fn title(&self) -> &'static str {
        "Agents"
    }

    fn direct(&self) -> bool {
        true
    }

    fn draw(&mut self, frame: &mut Frame, area: Rect) {
        let now = Utc::now();
        let count = self.visible().len();
        self.cursor = self.cursor.min(count.saturating_sub(1));
        let visible = self.visible();
        let width = area.width as usize;
        let mut top: Vec<Line<'static>> = Vec::new();
        if area.height >= 24 {
            top.extend(self.strip_lines(width, now));
        }
        top.push(Line::from(Span::styled(
            fit_display(&self.filter_line(), width),
            Style::new().fg(MUTED),
        )));
        let top_h = top.len() as u16;
        let body = Rect::new(area.x, area.y + top_h, area.width, area.height.saturating_sub(top_h));
        draw_lines(frame, Rect::new(area.x, area.y, area.width, top_h), top);
        if body.height == 0 {
            return;
        }
        let total = self.report.agents.len();
        let mut title = format!("Agents {}", visible.len());
        if visible.len() != total {
            title.push_str(&format!("/{total}"));
        }
        if let Some(rate) = self.report.token_rate {
            title.push_str(&format!(" · {rate:.0} tok/s"));
        }
        let (left, right) = split_panes(body);
        let narrow = right.is_none();
        if narrow && self.drilled {
            let inner = pane(frame, left, "Agent", true);
            if let Some(a) = visible.get(self.cursor) {
                let detail = self.detail_lines(a, inner.width as usize, now);
                let skip = self.detail_scroll.min(detail.len().saturating_sub(1));
                draw_lines(frame, inner, detail.into_iter().skip(skip).collect());
            }
            return;
        }
        let inner = pane(frame, left, &title, true);
        let lines = self.list_lines(inner.width as usize, inner.height as usize, now);
        draw_lines(frame, inner, lines);
        if let Some(right) = right {
            let inner = pane(frame, right, "Agent", false);
            if let Some(a) = visible.get(self.cursor) {
                let detail = self.detail_lines(a, inner.width as usize, now);
                let skip = self.detail_scroll.min(detail.len().saturating_sub(1));
                draw_lines(frame, inner, detail.into_iter().skip(skip).collect());
            }
        }
    }

    fn render(&mut self, _w: u16, _h: u16) -> crate::TabView {
        crate::TabView::default()
    }

    fn key(&mut self, key: KeyEvent) -> Flow {
        if self.editing {
            match key.code {
                KeyCode::Esc | KeyCode::Enter => self.editing = false,
                KeyCode::Backspace => {
                    self.query.pop();
                }
                KeyCode::Char(c) if !key.modifiers.contains(KeyModifiers::CONTROL) => {
                    self.query.push(c);
                }
                _ => {}
            }
            return Flow::Continue;
        }
        match key.code {
            KeyCode::Char('j') | KeyCode::Down => self.cursor += 1,
            KeyCode::Char('k') | KeyCode::Up => self.cursor = self.cursor.saturating_sub(1),
            KeyCode::PageDown => self.cursor += 8,
            KeyCode::PageUp => self.cursor = self.cursor.saturating_sub(8),
            KeyCode::Enter => self.drilled = !self.drilled,
            KeyCode::Esc => {
                if self.drilled {
                    self.drilled = false;
                } else if !self.query.is_empty() {
                    self.query.clear();
                } else if self.state_filter.take().is_some() {
                } else {
                    self.harness_filter = None;
                }
            }
            KeyCode::Char('/') => {
                self.editing = true;
                self.drilled = false;
            }
            KeyCode::Char('f') => {
                let opts = self.states();
                let mut all: Vec<Option<String>> = vec![None];
                all.extend(opts.into_iter().map(Some));
                let cur = all.iter().position(|x| *x == self.state_filter).unwrap_or(0);
                self.state_filter = all[(cur + 1) % all.len()].clone();
                self.cursor = 0;
            }
            KeyCode::Char('H') => {
                let mut all: Vec<Option<String>> = vec![None];
                all.extend(self.harnesses().into_iter().map(Some));
                let cur = all.iter().position(|x| *x == self.harness_filter).unwrap_or(0);
                self.harness_filter = all[(cur + 1) % all.len()].clone();
                self.cursor = 0;
            }
            KeyCode::Char('s') => {
                self.sort = (self.sort + 1) % SORTS.len();
                self.cursor = 0;
            }
            KeyCode::Char('J') => self.detail_scroll += 1,
            KeyCode::Char('K') => self.detail_scroll = self.detail_scroll.saturating_sub(1),
            _ => {}
        }
        let n = self.visible().len();
        if n > 0 {
            self.cursor = self.cursor.min(n - 1);
        } else {
            self.cursor = 0;
        }
        Flow::Continue
    }

    fn bindings(&self) -> Vec<Binding<()>> {
        let b = |keys: &'static [&'static str], show: &'static str, short: &'static str, help: &'static str| {
            Binding { action: (), keys, show, short, help }
        };
        vec![
            b(&["j", "down"], "↑/↓", "move", "move between agents"),
            b(&["enter"], "enter", "details", "show the agent detail"),
            b(&["esc"], "esc", "back", "clear filters or leave the detail"),
            b(&["/"], "/", "filter", "filter agents by words"),
            b(&["f"], "f", "state", "cycle state filter"),
            b(&["H"], "H", "harness", "cycle harness filter"),
            b(&["s"], "s", "sort", "cycle sort order"),
            b(&["J", "K"], "J/K", "scroll detail", "scroll the detail pane"),
            b(&["p"], "p", "preset", "cycle handover preset"),
            b(&["h"], "h", "handover", "copy a handover command"),
            b(&["r"], "r", "refresh", "refresh agents"),
        ]
    }

    fn bindings_for(&self, width: usize) -> Vec<Binding<()>> {
        let b = |keys: &'static [&'static str], show: &'static str, short: &'static str, help: &'static str| {
            Binding { action: (), keys, show, short, help }
        };
        let count = self.visible().len();
        let mut out = vec![b(&["j", "down"], "↑/↓", "move", "move between agents")];
        if width < 100 && !self.drilled && count > 0 {
            out.push(b(&["enter"], "enter", "details", "show the agent detail"));
        }
        let can_back = self.drilled
            || !self.query.is_empty()
            || self.state_filter.is_some()
            || self.harness_filter.is_some();
        if can_back {
            out.push(b(&["esc"], "esc", "back", "clear filters or leave the detail"));
        }
        out.extend([
            b(&["/"], "/", "filter", "filter agents by words"),
            b(&["f"], "f", "state", "cycle state filter"),
            b(&["H"], "H", "harness", "cycle harness filter"),
            b(&["s"], "s", "sort", "cycle sort order"),
            b(&["J", "K"], "J/K", "scroll detail", "scroll the detail pane"),
            b(&["p"], "p", "preset", "cycle handover preset"),
            b(&["h"], "h", "handover", "copy a handover command"),
            b(&["r"], "r", "refresh", "refresh agents"),
        ]);
        out
    }
}
