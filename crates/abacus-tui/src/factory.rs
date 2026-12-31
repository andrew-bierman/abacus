//! The Factory tab: the fleet at a glance. Needs You / Blocked rail,
//! host lanes and moving cards, built from `abacus_core::FactorySnapshot`.

use std::collections::{HashMap, HashSet};

use abacus_core::{
    FactoryAttentionItem, FactoryEvent, FactoryHostLane, FactoryInput, FactoryLaneItem,
    FactorySnapshot, Origin, Tone, agents_at, build_factory_snapshot, queues_report,
};
use chrono::Utc;
use tui_kit::ratatui::Frame;
use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent, KeyModifiers};
use tui_kit::ratatui::layout::Rect;
use tui_kit::ratatui::style::{Modifier, Style};
use tui_kit::ratatui::text::{Line, Span};
use tui_kit::{AMBER, Binding, BLUE, FAINT, Flow, GREEN, MUTED, PINK, RED, TEXT, fit};
use unicode_width::UnicodeWidthStr;

use crate::Tab;
use crate::render::{draw_line, draw_lines, pane, split_panes};

const H_RULE: u16 = 16;
const H_SUMMARY: u16 = 24;
const PANEL_MIN_H: usize = 3;
const PANEL_CHROME_H: usize = 2;
const PANEL_CHROME_W: usize = 4;

#[derive(Clone, Copy, PartialEq, Eq)]
enum Pane {
    Lanes,
    Attention,
    Events,
}

struct LaneRow {
    key: String,
    is_header: bool,
    lane: FactoryHostLane,
    item: Option<FactoryLaneItem>,
}

pub struct FactoryTab {
    snapshot: FactorySnapshot,
    pane: Pane,
    cursor: usize,
    attn_cursor: usize,
    event_cursor: usize,
    host_filter: Option<String>,
    attention_only: bool,
    query: String,
    editing: bool,
    drilled: bool,
    collapsed: HashSet<String>,
    demo: bool,
}

fn tone_color(tone: Tone) -> tui_kit::ratatui::style::Color {
    match tone {
        Tone::Ok => GREEN,
        Tone::Fail => RED,
        Tone::Warn => AMBER,
        Tone::Info => BLUE,
        Tone::Muted => MUTED,
    }
}

fn badge(text: &str, tone: Tone) -> Span<'static> {
    Span::styled(format!(" {text} "), Style::new().fg(tone_color(tone)))
}

fn row_style(tone: Tone) -> Style {
    Style::new().fg(tone_color(tone))
}

fn or_dash(s: &str) -> &str {
    if s.is_empty() { "-" } else { s }
}

fn is_attention_item(it: &FactoryLaneItem) -> bool {
    if it.stalled || it.tone == Tone::Fail || it.tone == Tone::Warn {
        return true;
    }
    matches!(
        it.state.trim().to_lowercase().as_str(),
        "blocked" | "failed" | "waiting" | "error" | "deferred"
    )
}

fn lane_has_attention(l: &FactoryHostLane) -> bool {
    if l.offline || l.stalled_count > 0 || l.blocked_count > 0 {
        return true;
    }
    l.items.iter().any(is_attention_item)
}

fn wrap_rows(rows: Vec<String>, w: usize) -> Vec<String> {
    let mut out = Vec::new();
    for r in rows {
        if r.width() <= w {
            out.push(r);
            continue;
        }
        for l in tui_kit::wrap(&r, w, usize::MAX) {
            out.push(fit(&l, w));
        }
    }
    out
}

fn origin_rows(o: &Origin) -> Vec<String> {
    let mut rows = Vec::new();
    if !o.ssh_host.is_empty() {
        rows.push(format!("lambe host: {}", o.ssh_host));
    }
    if !o.instance.is_empty() {
        rows.push(format!("instance: {}", o.instance));
    }
    if !o.read_only.is_empty() {
        rows.push(format!("read-only: {}", o.read_only));
    }
    rows
}

fn scroll_top(n: usize, cursor: usize, h: usize, top: usize) -> usize {
    let low = top.max(cursor + 1).saturating_sub(h).min(n.saturating_sub(h));
    low.min(cursor)
}

fn window_more(lines: &[String], cursor: usize, h: usize, top: usize) -> (Vec<String>, usize, usize) {
    let n = lines.len();
    if h == 0 || n <= h {
        return (lines.to_vec(), 0, 0);
    }
    let h = h.saturating_sub(1).max(1);
    let lo = scroll_top(n, cursor, h, top);
    let hi = (lo + h).min(n);
    (lines[lo..hi].to_vec(), lo, n - (hi - lo))
}

impl FactoryTab {
    pub fn demo() -> Self {
        let now = Utc::now();
        let queues = queues_report();
        let agents = agents_at(now);
        let mut run_age = HashMap::new();
        let mut run_actor = HashMap::new();
        for r in &queues.runs {
            if !r.last_event_age.is_empty() {
                run_age.insert(r.issue.clone(), r.last_event_age.clone());
            }
            if !r.actor.is_empty() {
                run_actor.insert(r.issue.clone(), r.actor.clone());
            }
        }
        let mut attention_since = HashMap::new();
        for a in &queues.attention {
            if !a.since.is_empty() {
                attention_since.insert(a.issue.clone(), a.since.clone());
            }
        }
        let mut queue_blockers = HashMap::new();
        for q in &queues.queue {
            if !q.blockers.is_empty() {
                queue_blockers.insert(q.id.clone(), q.blockers.clone());
            }
        }
        let snapshot = build_factory_snapshot(FactoryInput {
            queues,
            agents,
            now,
            run_age,
            run_actor,
            attention_since,
            queue_blockers,
            ..Default::default()
        });
        FactoryTab {
            snapshot,
            pane: Pane::Lanes,
            cursor: 0,
            attn_cursor: 0,
            event_cursor: 0,
            host_filter: None,
            attention_only: false,
            query: String::new(),
            editing: false,
            drilled: false,
            collapsed: HashSet::new(),
            demo: true,
        }
    }

    fn available_hosts(&self) -> Vec<String> {
        let mut seen = HashSet::new();
        let mut out = Vec::new();
        for l in &self.snapshot.lanes {
            let h = l.host.trim();
            if h.is_empty() || !seen.insert(h.to_lowercase()) {
                continue;
            }
            out.push(h.to_string());
        }
        out
    }

    fn filtered_lanes(&self) -> Vec<FactoryHostLane> {
        let needle = self.query.to_lowercase();
        let mut out = Vec::new();
        for l in &self.snapshot.lanes {
            if let Some(h) = &self.host_filter
                && !l.host.eq_ignore_ascii_case(h)
            {
                continue;
            }
            if self.attention_only && !lane_has_attention(l) {
                continue;
            }
            if needle.is_empty() && !self.attention_only {
                out.push(l.clone());
                continue;
            }
            let host_matches = !needle.is_empty() && l.host.to_lowercase().contains(&needle);
            if host_matches && !self.attention_only {
                out.push(l.clone());
                continue;
            }
            let kept: Vec<FactoryLaneItem> = l
                .items
                .iter()
                .filter(|it| {
                    if self.attention_only && !is_attention_item(it) {
                        return false;
                    }
                    if needle.is_empty() || host_matches {
                        return true;
                    }
                    let hay = [
                        it.id.as_str(),
                        &it.title,
                        &it.host,
                        &it.step,
                        &it.state,
                        &it.workflow,
                        &it.actor,
                    ]
                    .join(" ")
                    .to_lowercase();
                    hay.contains(&needle)
                })
                .cloned()
                .collect();
            if !kept.is_empty() || (l.offline && (needle.is_empty() || host_matches)) {
                let mut cp = l.clone();
                cp.items = kept;
                out.push(cp);
            }
        }
        out
    }

    fn filtered_attention(&self) -> Vec<FactoryAttentionItem> {
        let needle = self.query.to_lowercase();
        if self.host_filter.is_none() && needle.is_empty() {
            return self.snapshot.attention.clone();
        }
        self.snapshot
            .attention
            .iter()
            .filter(|a| {
                if let Some(h) = &self.host_filter
                    && !a.host.eq_ignore_ascii_case(h)
                    && !a.id.eq_ignore_ascii_case(h)
                {
                    return false;
                }
                if needle.is_empty() {
                    return true;
                }
                let hay = [
                    a.kind.as_str(),
                    &a.id,
                    &a.host,
                    &a.reason,
                    &a.detail,
                ]
                .join(" ")
                .to_lowercase();
                hay.contains(&needle)
            })
            .cloned()
            .collect()
    }

    fn filtered_events(&self) -> Vec<FactoryEvent> {
        let needle = self.query.to_lowercase();
        if self.host_filter.is_none() && needle.is_empty() {
            return self.snapshot.events.clone();
        }
        self.snapshot
            .events
            .iter()
            .filter(|ev| {
                if let Some(h) = &self.host_filter
                    && !ev.host.eq_ignore_ascii_case(h)
                {
                    return false;
                }
                if needle.is_empty() {
                    return true;
                }
                let hay = [
                    ev.id.as_str(),
                    &ev.title,
                    &ev.from_stage,
                    &ev.to_stage,
                    &ev.host,
                    &ev.detail,
                ]
                .join(" ")
                .to_lowercase();
                hay.contains(&needle)
            })
            .cloned()
            .collect()
    }

    fn lane_rows(&self, lanes: &[FactoryHostLane]) -> Vec<LaneRow> {
        let mut out = Vec::new();
        for l in lanes {
            if self.collapsed.contains(&l.host) {
                out.push(LaneRow {
                    key: format!("host:{}", l.host),
                    is_header: true,
                    lane: l.clone(),
                    item: None,
                });
                continue;
            }
            for it in &l.items {
                out.push(LaneRow {
                    key: it.key.clone(),
                    is_header: false,
                    lane: l.clone(),
                    item: Some(it.clone()),
                });
            }
        }
        out
    }

    fn visible_items_count(lanes: &[FactoryHostLane]) -> usize {
        lanes.iter().map(|l| l.items.len()).sum()
    }

    fn pane_order(&self) -> Vec<Pane> {
        let mut order = vec![Pane::Lanes];
        if !self.filtered_attention().is_empty() {
            order.push(Pane::Attention);
        }
        if !self.filtered_events().is_empty() {
            order.push(Pane::Events);
        }
        order
    }

    fn current_count(&self) -> usize {
        match self.pane {
            Pane::Lanes => {
                let lanes = self.filtered_lanes();
                self.lane_rows(&lanes).len()
            }
            Pane::Attention => self.filtered_attention().len(),
            Pane::Events => self.filtered_events().len(),
        }
    }

    fn clamp_cursors(&mut self) {
        let lanes = self.filtered_lanes();
        let rows = self.lane_rows(&lanes).len();
        let attn = self.filtered_attention().len();
        let events = self.filtered_events().len();
        self.cursor = self.cursor.min(rows.saturating_sub(1));
        self.attn_cursor = self.attn_cursor.min(attn.saturating_sub(1));
        self.event_cursor = self.event_cursor.min(events.saturating_sub(1));
        match self.pane {
            Pane::Attention if attn == 0 => self.pane = Pane::Lanes,
            Pane::Events if events == 0 => self.pane = Pane::Lanes,
            _ => {}
        }
    }

    fn move_cursor(&mut self, delta: isize) {
        let count = self.current_count();
        if count == 0 {
            return;
        }
        let slot = match self.pane {
            Pane::Lanes => &mut self.cursor,
            Pane::Attention => &mut self.attn_cursor,
            Pane::Events => &mut self.event_cursor,
        };
        let next = (*slot as isize + delta).clamp(0, count as isize - 1);
        *slot = next as usize;
    }

    fn cycle_host(&mut self, delta: isize) {
        let hosts = self.available_hosts();
        if hosts.is_empty() {
            self.host_filter = None;
            return;
        }
        let cur = match self.host_filter.as_deref() {
            Some(h) => hosts
                .iter()
                .position(|x| x.eq_ignore_ascii_case(h))
                .map_or(0, |i| i + 1),
            None => 0,
        };
        let total = hosts.len() + 1;
        let next = ((cur as isize + delta).rem_euclid(total as isize)) as usize;
        self.host_filter = if next == 0 {
            None
        } else {
            Some(hosts[next - 1].clone())
        };
        self.cursor = 0;
        self.clamp_cursors();
    }

    fn cycle_pane(&mut self, delta: isize) {
        let order = self.pane_order();
        if order.len() <= 1 {
            self.pane = Pane::Lanes;
            return;
        }
        let cur = order.iter().position(|p| *p == self.pane).unwrap_or(0);
        let next = ((cur as isize + delta).rem_euclid(order.len() as isize)) as usize;
        self.pane = order[next];
        self.drilled = false;
    }

    fn focus_lane_by_id(&mut self, id: &str) {
        let found = self.snapshot.lanes.iter().find_map(|l| {
            l.items
                .iter()
                .find(|it| it.id.eq_ignore_ascii_case(id))
                .map(|it| (l.host.clone(), it.key.clone()))
        });
        let Some((host, key)) = found else {
            return;
        };
        self.collapsed.remove(&host);
        if let Some(h) = &self.host_filter
            && !h.eq_ignore_ascii_case(&host)
        {
            self.host_filter = None;
        }
        let lanes = self.filtered_lanes();
        let rows = self.lane_rows(&lanes);
        let mut idx = rows
            .iter()
            .position(|r| !r.is_header && r.key == key);
        if idx.is_none() {
            self.query.clear();
            self.attention_only = false;
            let lanes = self.filtered_lanes();
            let rows = self.lane_rows(&lanes);
            idx = rows.iter().position(|r| !r.is_header && r.key == key);
        }
        if let Some(i) = idx {
            self.pane = Pane::Lanes;
            self.drilled = false;
            self.cursor = i;
        }
    }

    fn jump_next_attention(&mut self) {
        self.pane = Pane::Lanes;
        self.drilled = false;
        let lanes = self.filtered_lanes();
        let rows = self.lane_rows(&lanes);
        if rows.is_empty() {
            return;
        }
        for step in 1..=rows.len() {
            let i = (self.cursor + step) % rows.len();
            if let Some(it) = &rows[i].item
                && is_attention_item(it)
            {
                self.cursor = i;
                return;
            }
        }
    }

    fn detail_lines(&self, it: &FactoryLaneItem, w: usize) -> Vec<String> {
        let mut rows = vec![
            format!("kind: {}  host: {}", it.kind, or_dash(&it.host)),
            format!("state: {}  step: {}", it.state, or_dash(&it.step)),
        ];
        if !it.workflow.is_empty() || !it.actor.is_empty() {
            rows.push(format!(
                "workflow: {}  actor: {}",
                or_dash(&it.workflow),
                or_dash(&it.actor)
            ));
        }
        if !it.duration.is_empty() {
            rows.push(format!("age: {}", it.duration));
        }
        if !it.title.is_empty() {
            rows.push(format!("task: {}", it.title));
        }
        if !it.detail.is_empty() {
            rows.push(format!("path: {}", it.detail));
        }
        rows.extend(origin_rows(&it.origin));
        wrap_rows(rows, w)
    }

    fn host_detail_lines(&self, l: &FactoryHostLane, w: usize) -> Vec<String> {
        let status = if l.offline { "offline" } else { "online" };
        let mut rows = vec![
            format!("host: {}  status: {}", l.host, status),
            format!(
                "items: {}  active: {}  stalled: {}  blocked: {}",
                l.items.len(),
                l.active_count,
                l.stalled_count,
                l.blocked_count
            ),
        ];
        if !l.quota_summary.is_empty() {
            rows.push(format!("quota: {}", l.quota_summary));
        }
        if !l.spend_summary.is_empty() {
            rows.push(format!("spend: {}", l.spend_summary));
        }
        if !l.items.is_empty() {
            let ids: Vec<&str> = l.items.iter().take(4).map(|x| x.id.as_str()).collect();
            let more = if l.items.len() > 4 {
                format!(" (+{} more)", l.items.len() - 4)
            } else {
                String::new()
            };
            rows.push(format!("hidden: {}{}", ids.join(", "), more));
        }
        wrap_rows(rows, w)
    }

    fn attention_detail_lines(&self, a: &FactoryAttentionItem, w: usize) -> Vec<String> {
        let mut rows = vec![
            format!("kind: {}  host: {}", a.kind, or_dash(&a.host)),
            format!("reason: {}", or_dash(&a.reason)),
        ];
        if !a.detail.is_empty() {
            rows.push(format!("detail: {}", a.detail));
        }
        if !a.since.is_empty() {
            rows.push(format!("since: {}", a.since));
        }
        rows.extend(origin_rows(&a.origin));
        wrap_rows(rows, w)
    }

    fn event_detail_lines(&self, ev: &FactoryEvent, w: usize) -> Vec<String> {
        let mut rows = vec![
            format!("transition: {} → {}", ev.from_stage, ev.to_stage),
            format!("host: {}  at: {}", or_dash(&ev.host), or_dash(&ev.at)),
        ];
        if !ev.title.is_empty() {
            rows.push(format!("title: {}", ev.title));
        }
        if !ev.detail.is_empty() {
            rows.push(format!("detail: {}", ev.detail));
        }
        wrap_rows(rows, w)
    }

    fn host_filter_line(&self, width: usize) -> Line<'static> {
        let mut spans = vec![Span::styled("hosts: ", Style::new().fg(MUTED))];
        let all_style = if self.host_filter.is_none() {
            Style::new().fg(PINK).add_modifier(Modifier::BOLD)
        } else {
            Style::new().fg(MUTED)
        };
        spans.push(Span::styled("[All]", all_style));
        for h in self.available_hosts() {
            let lane = self
                .snapshot
                .lanes
                .iter()
                .find(|l| l.host.eq_ignore_ascii_case(&h));
            let mut tag = h.clone();
            if let Some(l) = lane {
                if l.offline {
                    tag.push_str(" (offline)");
                } else {
                    let bang = if l.stalled_count > 0 || l.blocked_count > 0 {
                        "!"
                    } else {
                        ""
                    };
                    tag.push_str(&format!(" ({}{})", l.items.len(), bang));
                }
            } else {
                tag.push_str(" (0)");
            }
            let selected = self
                .host_filter
                .as_deref()
                .is_some_and(|f| f.eq_ignore_ascii_case(&h));
            let style = if selected {
                Style::new().fg(PINK).add_modifier(Modifier::BOLD)
            } else {
                Style::new().fg(TEXT)
            };
            spans.push(Span::styled(" ".to_string(), Style::new().fg(TEXT)));
            spans.push(Span::styled(format!("[{tag}]"), style));
        }
        let line = Line::from(spans);
        let text: String = line.spans.iter().map(|s| s.content.as_ref()).collect();
        if text.width() <= width {
            line
        } else {
            Line::from(Span::styled(fit(&text, width), Style::new().fg(TEXT)))
        }
    }

    fn rail_rows(&self, attn: &[FactoryAttentionItem], width: usize, h: u16) -> (Vec<Line<'static>>, String) {
        let focused = self.pane == Pane::Attention;
        let inner = width.saturating_sub(PANEL_CHROME_W).max(1);
        if attn.is_empty() {
            let line = Line::from(vec![
                badge("clear", Tone::Ok),
                Span::styled(" 0 needs you / blocked", Style::new().fg(MUTED)),
            ]);
            return (vec![line], "Needs You / Blocked (0)".into());
        }
        if h > 0 && h < H_RULE {
            let idx = if focused {
                self.attn_cursor.min(attn.len() - 1)
            } else {
                0
            };
            let first = &attn[idx];
            let text = format!(
                " needs you  {} · {}: {} ",
                attn.len(),
                first.id,
                first.reason
            );
            return (
                vec![Line::from(Span::styled(fit(&text, width), row_style(Tone::Fail)))],
                "Needs You / Blocked".into(),
            );
        }
        let mut max_rows = attn.len().min(4);
        if h > 0 && h < H_SUMMARY {
            max_rows = attn.len().min(2);
        }
        let mut all_rows: Vec<(String, Style)> = Vec::new();
        for (i, a) in attn.iter().enumerate() {
            let prefix = if focused {
                if i == self.attn_cursor { "▸ " } else { "  " }
            } else {
                ""
            };
            let host = if a.host.is_empty() {
                String::new()
            } else {
                format!(" @{}", a.host)
            };
            let detail = if a.detail.is_empty() {
                a.reason.clone()
            } else {
                format!("{} · {}", a.reason, a.detail)
            };
            let text = format!("{prefix} {}  {}{}  {}", a.kind, a.id, host, detail);
            let style = if focused && i == self.attn_cursor {
                Style::new().fg(PINK).add_modifier(Modifier::BOLD)
            } else {
                row_style(a.tone)
            };
            let fitted = fit(&text, inner);
            all_rows.push((fitted, style));
        }
        let plain: Vec<String> = all_rows.iter().map(|(s, _)| s.clone()).collect();
        let mut rows: Vec<Line<'static>> = Vec::new();
        if plain.len() > max_rows {
            let anchor = if focused { self.attn_cursor } else { 0 };
            let (vis, _, hidden) = window_more(&plain, anchor, max_rows + 1, 0);
            for s in vis {
                let style = all_rows
                    .iter()
                    .find(|(x, _)| *x == s)
                    .map_or(Style::new().fg(TEXT), |(_, st)| *st);
                rows.push(Line::from(Span::styled(s, style)));
            }
            if hidden > 0 {
                rows.push(Line::from(Span::styled(
                    format!("  ↕ +{hidden} more"),
                    Style::new().fg(FAINT),
                )));
            }
        } else {
            for (s, style) in &all_rows {
                rows.push(Line::from(Span::styled(s.clone(), *style)));
            }
        }
        let mut title = format!("Needs You / Blocked ({})", attn.len());
        if focused {
            title.push_str(" · focused");
        }
        (rows, title)
    }

    fn lane_body(
        &self,
        lanes: &[FactoryHostLane],
        inner_w: usize,
        inner_h: usize,
        rows: &[LaneRow],
    ) -> Vec<Line<'static>> {
        if lanes.is_empty() {
            let msg = if let Some(h) = &self.host_filter {
                format!("no lanes on host \"{h}\"")
            } else if !self.query.is_empty() {
                format!("no lanes matching \"{}\"", self.query)
            } else {
                "no active host lanes".to_string()
            };
            return vec![Line::from(Span::styled(fit(&msg, inner_w), Style::new().fg(MUTED)))];
        }
        let focused = self.pane == Pane::Lanes;
        let mut all: Vec<(String, Style, bool)> = Vec::new();
        let mut cursor_line = 0usize;
        let mut row_idx = 0usize;
        let id_w_raw = lanes
            .iter()
            .flat_map(|l| l.items.iter())
            .map(|it| it.id.width())
            .max()
            .unwrap_or(0);
        let id_w = id_w_raw.min((inner_w / 3).max(8));
        for lane in lanes {
            let collapsed = self.collapsed.contains(&lane.host);
            let mut hdr = format!("{} ({} active", lane.host, lane.active_count);
            if lane.stalled_count > 0 {
                hdr.push_str(&format!(", {} stalled", lane.stalled_count));
            }
            if lane.blocked_count > 0 {
                hdr.push_str(&format!(", {} blocked", lane.blocked_count));
            }
            if lane.offline {
                hdr.push_str(", offline");
            }
            hdr.push(')');
            if !lane.quota_summary.is_empty() {
                hdr.push_str(&format!("  ·  {}", lane.quota_summary));
            }
            if !lane.spend_summary.is_empty() {
                hdr.push_str(&format!("  ·  {}", lane.spend_summary));
            }
            if collapsed {
                let mut prefix = "  ".to_string();
                if row_idx == self.cursor {
                    if focused {
                        prefix = "▸ ".into();
                    } else {
                        prefix = "· ".into();
                    }
                    cursor_line = all.len();
                }
                let line = format!("{prefix}[+{}] {hdr}", lane.items.len());
                let style = if focused && row_idx == self.cursor {
                    Style::new().fg(PINK).add_modifier(Modifier::BOLD)
                } else if lane.offline {
                    row_style(Tone::Fail)
                } else {
                    Style::new().fg(TEXT)
                };
                all.push((fit(&line, inner_w), style, false));
                row_idx += 1;
                continue;
            }
            let style = if lane.offline {
                row_style(Tone::Fail)
            } else {
                Style::new().fg(TEXT)
            };
            all.push((fit(&hdr, inner_w), style, true));
            for it in &lane.items {
                let mut prefix = "  ".to_string();
                if row_idx == self.cursor {
                    if focused {
                        prefix = "▸ ".into();
                    } else {
                        prefix = "· ".into();
                    }
                    cursor_line = all.len();
                }
                let badge_text = if it.stalled {
                    "stalled"
                } else {
                    it.state.as_str()
                };
                let id = fit(&it.id, id_w);
                let pad = id_w.saturating_sub(id.width());
                // Match the Go badge's one-space pad on both sides, then two-space joins.
                let mut parts = vec![
                    format!("{prefix}{id}{}", " ".repeat(pad)),
                    format!(" {} ", badge_text),
                ];
                if !it.step.is_empty() {
                    parts.push(it.step.clone());
                }
                if !it.duration.is_empty() {
                    parts.push(it.duration.clone());
                }
                if !it.origin.read_only.is_empty() {
                    parts.push("read-only".into());
                }
                if !it.title.is_empty() {
                    parts.push(it.title.clone());
                }
                let row = parts.join("  ");
                let sel = focused && row_idx == self.cursor;
                let style = if sel {
                    Style::new().fg(PINK).add_modifier(Modifier::BOLD)
                } else {
                    Style::new().fg(TEXT)
                };
                all.push((fit(&row, inner_w), style, false));
                row_idx += 1;
            }
        }
        let plain: Vec<String> = all.iter().map(|(s, _, _)| s.clone()).collect();
        let mut out = Vec::new();
        if inner_h > 0 && plain.len() > inner_h {
            let (vis, _, hidden) = window_more(&plain, cursor_line, inner_h, 0);
            for s in vis {
                let entry = all.iter().find(|(x, _, _)| *x == s);
                let style = entry.map_or(Style::new().fg(TEXT), |(_, st, _)| *st);
                out.push(Line::from(Span::styled(s, style)));
            }
            if hidden > 0 {
                out.push(Line::from(Span::styled(
                    format!("  ↕ +{hidden} more"),
                    Style::new().fg(FAINT),
                )));
            }
        } else {
            for (s, style, _) in &all {
                out.push(Line::from(Span::styled(s.clone(), *style)));
            }
        }
        let _ = rows;
        out
    }

    fn right_lines(
        &self,
        rows: &[LaneRow],
        attn: &[FactoryAttentionItem],
        events: &[FactoryEvent],
        inner_w: usize,
        inner_h: usize,
    ) -> Vec<Line<'static>> {
        let mut lines: Vec<Line<'static>> = Vec::new();
        match self.pane {
            Pane::Attention => {
                if let Some(a) = attn.get(self.attn_cursor) {
                    lines.push(Line::from(Span::styled(
                        fit(&format!("Needs You: {}", a.id), inner_w),
                        Style::new().fg(TEXT),
                    )));
                    for l in self.attention_detail_lines(a, inner_w) {
                        lines.push(Line::from(Span::styled(l, Style::new().fg(TEXT))));
                    }
                    lines.push(Line::default());
                }
            }
            Pane::Events => {
                if let Some(ev) = events.get(self.event_cursor) {
                    lines.push(Line::from(Span::styled(
                        fit(&format!("Selected Card: {}", ev.id), inner_w),
                        Style::new().fg(TEXT),
                    )));
                    for l in self.event_detail_lines(ev, inner_w) {
                        lines.push(Line::from(Span::styled(l, Style::new().fg(TEXT))));
                    }
                    lines.push(Line::default());
                }
            }
            Pane::Lanes => {
                if let Some(r) = rows.get(self.cursor) {
                    if r.is_header {
                        lines.push(Line::from(Span::styled(
                            fit(&format!("Host: {}", r.lane.host), inner_w),
                            Style::new().fg(TEXT),
                        )));
                        for l in self.host_detail_lines(&r.lane, inner_w) {
                            lines.push(Line::from(Span::styled(l, Style::new().fg(TEXT))));
                        }
                        lines.push(Line::default());
                    } else if let Some(it) = &r.item {
                        lines.push(Line::from(Span::styled(
                            fit(&format!("Selected: {}", it.id), inner_w),
                            Style::new().fg(TEXT),
                        )));
                        for l in self.detail_lines(it, inner_w) {
                            lines.push(Line::from(Span::styled(l, Style::new().fg(TEXT))));
                        }
                        lines.push(Line::default());
                    }
                }
            }
        }
        lines.push(Line::from(Span::styled(
            fit("Card Stream", inner_w),
            Style::new().fg(TEXT),
        )));
        let event_focused = self.pane == Pane::Events;
        let mut event_cursor_line = 0usize;
        if events.is_empty() {
            lines.push(Line::from(Span::styled(
                fit("no recent card transitions", inner_w),
                Style::new().fg(MUTED),
            )));
        } else {
            for (i, ev) in events.iter().enumerate() {
                let prefix = if event_focused {
                    if i == self.event_cursor {
                        event_cursor_line = lines.len();
                        "▸ "
                    } else {
                        "  "
                    }
                } else {
                    ""
                };
                let stage = format!("{} → {}", ev.from_stage, ev.to_stage);
                let mut row = format!("{prefix}{}  {stage}", ev.id);
                if !ev.host.is_empty() {
                    row.push_str(&format!("  @{}", ev.host));
                }
                if !ev.at.is_empty() {
                    row.push_str(&format!("  {}", ev.at));
                }
                let fitted = fit(&row, inner_w);
                let style = if event_focused && i == self.event_cursor {
                    Style::new().fg(PINK).add_modifier(Modifier::BOLD)
                } else {
                    Style::new().fg(TEXT)
                };
                lines.push(Line::from(Span::styled(fitted, style)));
            }
        }
        if inner_h > 0 && lines.len() > inner_h {
            let plain: Vec<String> = lines
                .iter()
                .map(|l| l.spans.iter().map(|s| s.content.as_ref()).collect())
                .collect();
            let anchor = if event_focused { event_cursor_line } else { 0 };
            let (vis, _, hidden) = window_more(&plain, anchor, inner_h, 0);
            let mut out = Vec::new();
            for s in vis {
                out.push(Line::from(Span::styled(s, Style::new().fg(TEXT))));
            }
            if hidden > 0 {
                out.push(Line::from(Span::styled(
                    format!("  ↕ +{hidden} more"),
                    Style::new().fg(FAINT),
                )));
            }
            return out;
        }
        lines
    }

    fn iter_bindings(&self) -> Vec<Binding<()>> {
        let b = |keys: &'static [&'static str], show: &'static str, short: &'static str, help: &'static str| Binding {
            action: (),
            keys,
            show,
            short,
            help,
        };
        let count = self.current_count();
        let enter_short = if self.pane != Pane::Lanes && count > 0 {
            "focus lane"
        } else {
            "details"
        };
        let mut out = vec![b(&["up", "k", "down", "j"], "↑/↓", "move", "move between items")];
        let enter_enabled = !self.drilled && count > 0;
        if enter_enabled {
            out.push(b(&["enter"], "enter", enter_short, "show item details"));
        }
        let can_back = self.drilled
            || self.pane != Pane::Lanes
            || !self.query.is_empty()
            || self.host_filter.is_some()
            || self.attention_only;
        if can_back {
            out.push(b(&["esc"], "esc", "back", "clear filters or leave the pane"));
        }
        out.push(b(&["/"], "/", "filter", "filter lanes and cards"));
        out.push(b(&["!"], "!", "attention only", "show only lanes that need attention"));
        out.push(b(&["a"], "a", "next attention", "jump to the next attention item"));
        if self.available_hosts().len() > 1 || self.host_filter.is_some() {
            out.push(b(&["h", "H"], "h/H", "host filter", "cycle the host filter"));
        }
        if self.pane_order().len() > 1 {
            out.push(b(&["[", "]"], "[/]", "switch pane", "move focus between Factory panes"));
        }
        if self.pane == Pane::Lanes && count > 0 {
            out.push(b(&["c"], "c", "collapse lane", "collapse the selected host lane"));
        }
        out
    }

    fn typed_key(&mut self, key: KeyEvent) {
        match key.code {
            KeyCode::Esc => {
                self.editing = false;
                self.query.clear();
            }
            KeyCode::Enter => {
                self.editing = false;
            }
            KeyCode::Backspace => {
                self.query.pop();
            }
            KeyCode::Char(c) if !key.modifiers.contains(KeyModifiers::CONTROL) => {
                self.query.push(c);
            }
            _ => {}
        }
        self.clamp_cursors();
    }
}

impl Tab for FactoryTab {
    fn id(&self) -> &'static str {
        "factory"
    }
    fn title(&self) -> &'static str {
        "Factory"
    }
    fn direct(&self) -> bool {
        true
    }
    fn bindings(&self) -> Vec<Binding<()>> {
        self.iter_bindings()
    }

    fn key(&mut self, key: KeyEvent) -> Flow {
        if self.editing {
            self.typed_key(key);
            return Flow::Continue;
        }
        match key.code {
            KeyCode::Up | KeyCode::Char('k') => self.move_cursor(-1),
            KeyCode::Down | KeyCode::Char('j') => self.move_cursor(1),
            KeyCode::PageUp => self.move_cursor(-8),
            KeyCode::PageDown => self.move_cursor(8),
            KeyCode::Home => self.move_cursor(-(self.current_count() as isize)),
            KeyCode::End => self.move_cursor(self.current_count() as isize),
            KeyCode::Enter => match self.pane {
                Pane::Attention => {
                    if let Some(a) = self.filtered_attention().get(self.attn_cursor) {
                        let id = a.id.clone();
                        self.focus_lane_by_id(&id);
                    }
                }
                Pane::Events => {
                    if let Some(ev) = self.filtered_events().get(self.event_cursor) {
                        let id = ev.id.clone();
                        self.focus_lane_by_id(&id);
                    }
                }
                Pane::Lanes => {
                    let lanes = self.filtered_lanes();
                    let rows = self.lane_rows(&lanes);
                    if let Some(r) = rows.get(self.cursor) {
                        if r.is_header {
                            let host = r.lane.host.clone();
                            if !self.collapsed.remove(&host) {
                                self.collapsed.insert(host);
                            }
                        } else if r.item.is_some() {
                            self.drilled = true;
                        }
                    }
                }
            },
            KeyCode::Esc => {
                if self.drilled {
                    self.drilled = false;
                } else if self.pane != Pane::Lanes {
                    self.pane = Pane::Lanes;
                } else if !self.query.is_empty() {
                    self.query.clear();
                } else if self.host_filter.is_some() {
                    self.host_filter = None;
                } else if self.attention_only {
                    self.attention_only = false;
                }
                self.clamp_cursors();
            }
            KeyCode::Char('/') => {
                self.editing = true;
                self.drilled = false;
            }
            KeyCode::Char('!') => {
                self.attention_only = !self.attention_only;
                self.cursor = 0;
                self.clamp_cursors();
            }
            KeyCode::Char('a') => self.jump_next_attention(),
            KeyCode::Char('h') => self.cycle_host(1),
            KeyCode::Char('H') => self.cycle_host(-1),
            KeyCode::Char('[') => self.cycle_pane(-1),
            KeyCode::Char(']') => self.cycle_pane(1),
            KeyCode::Char('c') if self.pane == Pane::Lanes => {
                let lanes = self.filtered_lanes();
                let rows = self.lane_rows(&lanes);
                if let Some(r) = rows.get(self.cursor) {
                    let host = r.lane.host.clone();
                    if !self.collapsed.remove(&host) {
                        self.collapsed.insert(host);
                    }
                    self.clamp_cursors();
                }
            }
            _ => {}
        }
        Flow::Continue
    }

    fn draw(&mut self, frame: &mut Frame, area: Rect) {
        self.clamp_cursors();
        let w = area.width;
        let h = area.height;
        let mut top_lines: Vec<Line<'static>> = Vec::new();
        if self.editing || !self.query.is_empty() {
            let prompt = if self.editing {
                format!("filter: /{}_", self.query)
            } else {
                format!("filter: /{}", self.query)
            };
            top_lines.push(Line::from(Span::styled(
                fit(&prompt, w as usize),
                Style::new().fg(PINK),
            )));
        }
        if self.attention_only {
            top_lines.push(Line::from(Span::styled(
                fit("mode: attention only (! to show all)", w as usize),
                row_style(Tone::Warn),
            )));
        }
        let hosts = self.available_hosts();
        if (!hosts.is_empty() && hosts.len() > 1 || self.host_filter.is_some()) && h >= H_RULE {
            top_lines.push(self.host_filter_line(w as usize));
        }
        if top_lines.len() >= h as usize {
            for (y, line) in (area.y..).zip(top_lines.into_iter().take(h as usize)) {
                draw_line(frame, Rect::new(area.x, y, w, 1), line);
            }
            return;
        }

        let attn = self.filtered_attention();
        let (mut rail_rows, rail_title) = self.rail_rows(&attn, w as usize, h);
        let mut max_rail = (h as usize / 3).max(1);
        if top_lines.len() + rail_rows.len() + PANEL_CHROME_H > (h as usize).saturating_sub(PANEL_MIN_H)
            && h as usize > PANEL_MIN_H + 1
        {
            max_rail = (h as usize)
                .saturating_sub(PANEL_MIN_H + top_lines.len())
                .max(1);
        }
        if rail_rows.len() + PANEL_CHROME_H > max_rail {
            let keep = max_rail.saturating_sub(PANEL_CHROME_H).max(1);
            rail_rows.truncate(keep);
        }
        let mut y = area.y;
        for line in top_lines {
            draw_line(frame, Rect::new(area.x, y, w, 1), line);
            y += 1;
        }
        let rail_h = (rail_rows.len() + PANEL_CHROME_H) as u16;
        let rail_area = Rect::new(area.x, y, w, rail_h.min(area.y + area.height - y));
        let _ = pane(frame, rail_area, &rail_title, self.pane == Pane::Attention);
        let inner = Rect::new(rail_area.x + 2, rail_area.y + 1, rail_area.width.saturating_sub(4), rail_area.height.saturating_sub(2));
        draw_lines(frame, inner, rail_rows);
        y += rail_h;
        let used = (y - area.y) as usize;
        let rem = (h as usize).saturating_sub(used);
        if rem == 0 {
            return;
        }
        let panes_area = Rect::new(area.x, y, w, rem as u16);
        let lanes = self.filtered_lanes();
        let rows = self.lane_rows(&lanes);
        let events = self.filtered_events();

        if self.drilled
            && self.pane == Pane::Lanes
            && let Some(row) = rows.get(self.cursor)
            && let Some(it) = &row.item
        {
            let inner_w = (w as usize).saturating_sub(PANEL_CHROME_W).max(1);
            let mut detail = self.detail_lines(it, inner_w);
            detail.push(String::new());
            detail.push("Card Stream".into());
            for ev in &events {
                if ev.id == it.id {
                    detail.push(format!("{} → {}  {}", ev.from_stage, ev.to_stage, ev.detail));
                }
            }
            let lines: Vec<Line<'static>> = detail
                .into_iter()
                .map(|s| Line::from(Span::styled(s, Style::new().fg(TEXT))))
                .collect();
            let area_p = Rect::new(panes_area.x, panes_area.y, panes_area.width, panes_area.height);
            let inner = pane(frame, area_p, &format!("Run {}", it.id), true);
            draw_lines(frame, inner, lines);
            return;
        }

        let (left, right) = split_panes(panes_area);
        let lane_items = Self::visible_items_count(&lanes);
        let mut lane_title = format!("Live Lanes {lane_items} · {} hosts", lanes.len());
        if let Some(hf) = &self.host_filter {
            lane_title.push_str(&format!(" · @{hf}"));
        }
        if self.demo {
            lane_title.push_str(" · demo data");
        }
        let left_inner = pane(frame, left, &lane_title, self.pane == Pane::Lanes);
        let lane_body = self.lane_body(
            &lanes,
            left_inner.width as usize,
            left_inner.height as usize,
            &rows,
        );
        draw_lines(frame, left_inner, lane_body);

        if let Some(right) = right {
            let mut right_title = format!("Moving Cards {}", events.len());
            if self.pane == Pane::Events {
                right_title.push_str(" · focused");
            }
            let right_inner = pane(frame, right, &right_title, self.pane == Pane::Events);
            let right_body = self.right_lines(
                &rows,
                &attn,
                &events,
                right_inner.width as usize,
                right_inner.height as usize,
            );
            draw_lines(frame, right_inner, right_body);
        }
    }
}
