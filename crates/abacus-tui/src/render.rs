//! Shared rendering helpers for the domain tabs.
//!
//! Pure text and drawing helpers only: no domain logic, no I/O. The Go
//! cockpit's `internal/tui` helpers (SearchAge, gauges, sparklines, token
//! text) live here so each tab module renders the same shapes.

use std::time::Duration;

use tui_kit::ratatui::Frame;
use tui_kit::ratatui::layout::Rect;
use tui_kit::ratatui::style::Style;
use tui_kit::ratatui::text::{Line, Span};
use tui_kit::ratatui::widgets::{Block, BorderType, Borders, Paragraph, Wrap};
use tui_kit::theme::{AMBER, FAINT, MUTED, PINK, RAISED, RULE, SELECTED, TEXT, seg};
use tui_kit::{Row, field};

/// How long ago `d` was, as the search results say it: `just now`, `3m`, `15h`, `2d`.
pub fn search_age(d: Duration) -> String {
    if d < Duration::from_secs(60) {
        "just now".to_string()
    } else if d < Duration::from_secs(3600) {
        format!("{}m", d.as_secs() / 60)
    } else if d < Duration::from_secs(48 * 3600) {
        format!("{}h", d.as_secs() / 3600)
    } else {
        format!("{}d", d.as_secs() / 86_400)
    }
}

/// A short duration: `25m`, `2h` or `3d` — the largest whole unit.
pub fn short_duration(d: Duration) -> String {
    if d < Duration::from_secs(3600) {
        format!("{}m", d.as_secs().div_ceil(60).max(1))
    } else if d < Duration::from_secs(48 * 3600) {
        format!("{}h", d.as_secs() / 3600)
    } else {
        format!("{}d", d.as_secs() / 86_400)
    }
}

/// A token count in short form: `950`, `1.2k`, `84k`, `1.5M`.
pub fn token_text(n: i64) -> String {
    if n < 1_000 {
        n.to_string()
    } else if n < 10_000 {
        format!("{:.1}k", n as f64 / 1_000.0)
    } else if n < 1_000_000 {
        format!("{}k", n / 1_000)
    } else {
        format!("{:.1}M", n as f64 / 1e6)
    }
}

/// A `w`-cell gauge for a percentage: `▰▰▱▱` filled to `pct`, `····` when unknown.
pub fn gauge(pct: Option<f64>, w: usize) -> String {
    match pct {
        None => "·".repeat(w),
        Some(p) => {
            let filled = (p.clamp(0.0, 100.0) / 100.0 * w as f64 + 0.5) as usize;
            let filled = filled.min(w);
            format!("{}{}", "▰".repeat(filled), "▱".repeat(w - filled))
        }
    }
}

/// A percentage as `35%`, or `?` when unknown.
pub fn pct_text(pct: Option<f64>) -> String {
    match pct {
        Some(p) => format!("{:.0}%", p),
        None => "?".to_string(),
    }
}

/// One block per point, scaled to the largest value; the newest `w` points when
/// there are more. Mirrors the Go `spark`.
pub fn spark(pts: &[i64], w: usize) -> String {
    if w < 1 || pts.is_empty() {
        return String::new();
    }
    let pts = if pts.len() > w { &pts[pts.len() - w..] } else { pts };
    let top = pts.iter().copied().max().unwrap_or(1).max(1);
    let blocks = ['▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'];
    pts.iter()
        .map(|v| {
            let idx = ((*v as f64 / top as f64) * 7.0) as usize;
            blocks[idx.min(7)]
        })
        .collect()
}

/// Scale a slice of numbers into sparkline rows, newest `w` points only.
pub fn spark_points(pts: &[f64], w: usize) -> Vec<u64> {
    if w < 1 || pts.is_empty() {
        return Vec::new();
    }
    let pts = if pts.len() > w { &pts[pts.len() - w..] } else { pts };
    pts.iter().map(|v| v.max(0.0) as u64).collect()
}

/// A detail-pane field row: `name    value`, value as a dash when empty.
pub fn field_row(name: &str, value: &str) -> Row {
    field(name, seg(if value.is_empty() { "-" } else { value }, TEXT))
}

/// A muted section heading row.
pub fn heading(text: &str) -> Row {
    tui_kit::detail::section(text)
}

/// A muted note row.
pub fn muted(text: &str) -> Row {
    line_muted(text)
}

fn line_muted(text: &str) -> Row {
    Row::new(vec![seg(text, MUTED)])
}

/// A faint `+N more` marker, as the Go `moreMarker` draws it.
pub fn more_marker(hidden: usize) -> Row {
    Row::new(vec![seg(format!("  ↕ +{hidden} more"), FAINT)])
}

/// The glyph before a queue run's state (Go `runStateGlyph`).
pub fn run_glyph(state: &str) -> &'static str {
    match state {
        "running" => "●",
        "failed" => "×",
        "deferred" => "◐",
        "pending" => "◌",
        "settled" | "canceled" => "○",
        _ => "·",
    }
}

/// The glyph before an agent's state (Go `agentGlyph`).
pub fn agent_glyph(state: &str) -> &'static str {
    match state {
        "waiting" => "◐",
        "error" => "×",
        "running" => "●",
        "idle" => "○",
        "unknown" => "?",
        "stopped" => "·",
        _ => "·",
    }
}

/// `orDash`: an empty optional field shows as a dash.
pub fn or_dash(s: &str) -> &str {
    if s.is_empty() {
        "-"
    } else {
        s
    }
}

/// Draw a bordered pane and return its inner rect. `title` appears after a
/// small triangle, as in the Go cockpit.
pub fn pane(frame: &mut Frame, area: Rect, title: &str, focused: bool) -> Rect {
    let border = if focused {
        Style::new().fg(PINK)
    } else {
        Style::new().fg(RULE)
    };
    let block = Block::default()
        .borders(Borders::ALL)
        .border_type(BorderType::Rounded)
        .border_style(border)
        .title(Line::from(vec![
            Span::styled("─ ", Style::new().fg(RULE)),
            Span::styled(
                if focused { "▸ " } else { "" },
                Style::new().fg(PINK),
            ),
            Span::styled(title.to_string(), Style::new().fg(TEXT)),
            Span::styled(" ", Style::new().fg(RULE)),
        ]));
    let inner = block.inner(area);
    frame.render_widget(block, area);
    if inner.width > 2 {
        Rect::new(inner.x + 1, inner.y, inner.width - 2, inner.height)
    } else {
        inner
    }
}

/// A plain single-line paragraph.
pub fn draw_line(frame: &mut Frame, area: Rect, line: Line<'static>) {
    frame.render_widget(Paragraph::new(line), area);
}

/// Draw pre-built rows into an area without wrapping.
pub fn draw_lines(frame: &mut Frame, area: Rect, lines: Vec<Line<'static>>) {
    frame.render_widget(Paragraph::new(lines), area);
}

/// Draw wrapped prose into an area.
pub fn draw_wrapped(frame: &mut Frame, area: Rect, lines: Vec<Line<'static>>) {
    frame.render_widget(Paragraph::new(lines).wrap(Wrap { trim: false }), area);
}

/// Split a wide body into a left pane and a right detail pane separated by
/// one blank column. Narrow terminals get the whole area.
pub fn split_panes(area: Rect) -> (Rect, Option<Rect>) {
    if area.width >= 100 {
        let left_w = (area.width * 60 / 100).max(40);
        let left = Rect::new(area.x, area.y, left_w, area.height);
        let right = Rect::new(area.x + left_w + 1, area.y, area.width - left_w - 1, area.height);
        (left, Some(right))
    } else {
        (area, None)
    }
}

/// Text line helper.
pub fn text(text: impl Into<String>, fg: tui_kit::ratatui::style::Color) -> Line<'static> {
    Line::from(Span::styled(text.into(), Style::new().fg(fg)))
}

/// Bold text line helper.
pub fn strong(text: impl Into<String>, fg: tui_kit::ratatui::style::Color) -> Line<'static> {
    Line::from(Span::styled(
        text.into(),
        Style::new().fg(fg).add_modifier(tui_kit::ratatui::style::Modifier::BOLD),
    ))
}

/// A selected-row background patch.
pub fn selected_style() -> Style {
    Style::new().bg(SELECTED)
}

/// Render a clipped footer line on the raised strip.
pub fn draw_strip(frame: &mut Frame, area: Rect, spans: Vec<Span<'static>>, bg: tui_kit::ratatui::style::Color) {
    let line = Line::from(spans).style(Style::new().bg(bg));
    frame.render_widget(Paragraph::new(line).style(Style::new().bg(RAISED)), area);
}

/// A full-width horizontal rule.
pub fn draw_rule(frame: &mut Frame, area: Rect) {
    let line = "─".repeat(area.width as usize);
    frame.render_widget(
        Paragraph::new(Line::from(Span::styled(line, Style::new().fg(RULE)))).style(Style::new().bg(RAISED)),
        area,
    );
}

/// A static label line used in second-level headers.
pub fn faint(text: impl Into<String>) -> Line<'static> {
    Line::from(Span::styled(text.into(), Style::new().fg(FAINT)))
}

/// A field line with a fixed label column.
pub fn field_line(name: &str, value: impl Into<String>) -> Line<'static> {
    let value = value.into();
    let value = if value.is_empty() { "-".to_string() } else { value };
    Line::from(vec![
        Span::styled(format!("{:<11}", name), Style::new().fg(MUTED)),
        Span::styled(value, Style::new().fg(TEXT)),
    ])
}

/// A section heading line.
pub fn section_line(text: impl Into<String>) -> Line<'static> {
    Line::from(Span::styled(
        text.into(),
        Style::new().fg(AMBER).add_modifier(tui_kit::ratatui::style::Modifier::BOLD),
    ))
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::Duration as D;

    #[test]
    fn ages_match_go_search_age() {
        assert_eq!(search_age(D::from_secs(30)), "just now");
        assert_eq!(search_age(D::from_secs(90)), "1m");
        assert_eq!(search_age(D::from_secs(15 * 3600)), "15h");
        assert_eq!(search_age(D::from_secs(49 * 3600)), "2d");
    }

    #[test]
    fn short_durations() {
        assert_eq!(short_duration(D::from_secs(30)), "1m");
        assert_eq!(short_duration(D::from_secs(2 * 3600)), "2h");
        assert_eq!(short_duration(D::from_secs(3 * 86_400)), "3d");
    }

    #[test]
    fn token_text_scales() {
        assert_eq!(token_text(950), "950");
        assert_eq!(token_text(1_200), "1.2k");
        assert_eq!(token_text(84_000), "84k");
        assert_eq!(token_text(1_500_000), "1.5M");
    }

    #[test]
    fn gauge_fills_and_unknown_is_dots() {
        assert_eq!(gauge(Some(50.0), 4), "▰▰▱▱");
        assert_eq!(gauge(Some(100.0), 4), "▰▰▰▰");
        assert_eq!(gauge(None, 4), "····");
        assert_eq!(pct_text(None), "?");
        assert_eq!(pct_text(Some(35.0)), "35%");
    }

    #[test]
    fn spark_scales_to_max() {
        assert_eq!(spark(&[0, 1, 2], 3), "▁▄█");
        assert_eq!(spark(&[1, 2, 3, 4], 2), "▆█"); // newest two only
        assert_eq!(spark(&[], 4), "");
    }

    #[test]
    fn glyphs() {
        assert_eq!(run_glyph("running"), "●");
        assert_eq!(run_glyph("deferred"), "◐");
        assert_eq!(run_glyph("mystery"), "·");
        assert_eq!(agent_glyph("waiting"), "◐");
        assert_eq!(agent_glyph("error"), "×");
        assert_eq!(or_dash(""), "-");
        assert_eq!(or_dash("x"), "x");
    }
}
