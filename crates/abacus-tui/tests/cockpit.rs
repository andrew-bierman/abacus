use abacus_tui::{Cockpit, PlaceholderTab, Tab};
use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent, KeyModifiers};
use tui_kit::{App, Flow, snapshot};

fn key(code: KeyCode) -> KeyEvent {
    KeyEvent::new(code, KeyModifiers::NONE)
}

fn cockpit(initial: usize, demo: bool) -> Cockpit {
    let tabs: Vec<Box<dyn Tab>> = [
        ("board", "Board"),
        ("tasks", "Tasks"),
        ("leases", "Leases"),
        ("queues", "Queues"),
        ("agents", "Agents"),
        ("factory", "Factory"),
    ]
    .into_iter()
    .map(|(id, title)| Box::new(PlaceholderTab::new(id, title)) as Box<dyn Tab>)
    .collect();
    Cockpit::new(tabs, initial, demo)
}

#[test]
fn header_shows_tabs_and_active_bracket() {
    let mut app = cockpit(1, false);
    let text = snapshot::text(&mut app, 80, 12);
    let first = text.lines().next().unwrap_or("");
    assert!(first.contains("abacus"), "header brand: {first}");
    assert!(first.contains("[Tasks]"), "active tab bracketed: {first}");
    assert!(first.contains("Board"), "other tabs shown: {first}");
    assert!(!first.contains("demo"), "no demo marker when live: {first}");
}

#[test]
fn demo_marker_in_header() {
    let mut app = cockpit(0, true);
    let text = snapshot::text(&mut app, 80, 12);
    assert!(text.lines().next().unwrap_or("").contains("demo"));
}

#[test]
fn tab_and_digits_switch_tabs() {
    let mut app = cockpit(0, false);
    assert_eq!(app.key(key(KeyCode::Tab)), Flow::Continue);
    assert_eq!(app.active_index(), 1);
    assert_eq!(app.key(key(KeyCode::Char('5'))), Flow::Continue);
    assert_eq!(app.active_index(), 4);
    assert_eq!(app.key(key(KeyCode::BackTab)), Flow::Continue);
    assert_eq!(app.active_index(), 3);
    assert_eq!(app.key(key(KeyCode::Char('9'))), Flow::Continue);
    assert_eq!(app.active_index(), 3, "out-of-range digit is ignored");
}

#[test]
fn q_and_ctrl_c_quit() {
    let mut app = cockpit(0, false);
    assert_eq!(app.key(key(KeyCode::Char('q'))), Flow::Exit);
    let mut app = cockpit(0, false);
    let ctrl_c = KeyEvent::new(KeyCode::Char('c'), KeyModifiers::CONTROL);
    assert_eq!(app.key(ctrl_c), Flow::Exit);
}

#[test]
fn help_overlay_lists_global_keys() {
    let mut app = cockpit(0, false);
    assert_eq!(app.key(key(KeyCode::Char('?'))), Flow::Continue);
    let text = snapshot::text(&mut app, 80, 30);
    assert!(text.contains("Keys"), "help title: {text}");
    assert!(text.contains("next domain tab"), "global help text: {text}");
    assert_eq!(app.key(key(KeyCode::Esc)), Flow::Continue);
    let text = snapshot::text(&mut app, 80, 12);
    assert!(!text.contains("next domain tab"), "help closed: {text}");
}

#[test]
fn narrow_terminal_shows_sidebar_only() {
    let mut app = cockpit(0, false);
    let text = snapshot::text(&mut app, 40, 12);
    assert!(text.lines().next().unwrap_or("").contains("Board"));
    // Placeholder detail is not shown on a narrow terminal.
    assert!(!text.contains("not ported yet"));
}
