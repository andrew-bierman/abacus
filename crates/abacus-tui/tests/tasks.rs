use abacus_tui::{Cockpit, Tab, TasksTab};
use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent, KeyModifiers};
use tui_kit::snapshot;

fn key(code: KeyCode) -> KeyEvent {
    KeyEvent::new(code, KeyModifiers::NONE)
}

fn tasks_cockpit() -> Cockpit {
    let tabs: Vec<Box<dyn Tab>> = vec![Box::new(TasksTab::demo())];
    Cockpit::new(tabs, 0, true)
}

#[test]
fn list_shows_tasks_sorted_by_priority() {
    let mut app = tasks_cockpit();
    let text = snapshot::text(&mut app, 120, 30);
    assert!(text.contains("ac-12"), "first row is P0: {text}");
    assert!(text.contains("wire the lease heartbeat"), "{text}");
    assert!(text.contains("12 of 14"), "open quick filter counts: {text}");
    assert!(text.contains("sort: priority"), "{text}");
}

#[test]
fn tree_shows_epic_children_with_branches() {
    let mut tab = TasksTab::demo();
    assert_eq!(tab.key(key(KeyCode::Char('T'))), tui_kit::Flow::Continue);
    let mut app = Cockpit::new(vec![Box::new(tab) as Box<dyn Tab>], 0, true);
    let text = snapshot::text(&mut app, 120, 30);
    assert!(text.contains("Fleet workspace"), "epic shown: {text}");
    assert!(text.contains("├─") || text.contains("└─"), "branch lines: {text}");
    assert!(text.contains("1/5"), "epic progress: {text}");
}

#[test]
fn kanban_shows_status_columns() {
    let mut tab = TasksTab::demo();
    tab.key(key(KeyCode::Char('v')));
    let mut app = Cockpit::new(vec![Box::new(tab) as Box<dyn Tab>], 0, true);
    let text = snapshot::text(&mut app, 120, 30);
    assert!(text.contains("Open"), "{text}");
    assert!(text.contains("In progress"), "{text}");
    assert!(text.contains("Blocked"), "{text}");
    assert!(text.contains("Closed"), "{text}");
}

#[test]
fn quick_filter_cycles_to_ready() {
    let mut tab = TasksTab::demo();
    tab.key(key(KeyCode::Char('f')));
    let mut app = Cockpit::new(vec![Box::new(tab) as Box<dyn Tab>], 0, true);
    let text = snapshot::text(&mut app, 120, 30);
    assert!(text.contains("3 of 14"), "ready count: {text}");
    assert!(text.contains("[ready]"), "{text}");
}

#[test]
fn query_filters_by_title() {
    let mut tab = TasksTab::demo();
    tab.key(key(KeyCode::Char('/')));
    for c in "lease".chars() {
        tab.key(key(KeyCode::Char(c)));
    }
    tab.key(key(KeyCode::Enter));
    let mut app = Cockpit::new(vec![Box::new(tab) as Box<dyn Tab>], 0, true);
    let text = snapshot::text(&mut app, 120, 30);
    assert!(text.contains("lease"), "{text}");
    assert!(!text.contains("queue attention digest"), "non-match hidden: {text}");
}

#[test]
fn sort_cycles_and_reverse() {
    let mut tab = TasksTab::demo();
    tab.key(key(KeyCode::Char('s')));
    let mut app = Cockpit::new(vec![Box::new(tab) as Box<dyn Tab>], 0, true);
    let text = snapshot::text(&mut app, 120, 30);
    assert!(text.contains("sort: title"), "{text}");
    let mut tab = TasksTab::demo();
    tab.key(key(KeyCode::Char('S')));
    let mut app = Cockpit::new(vec![Box::new(tab) as Box<dyn Tab>], 0, true);
    let text = snapshot::text(&mut app, 120, 30);
    assert!(text.contains("sort: priority ↓"), "{text}");
}

#[test]
fn detail_shows_selected_task_fields() {
    let mut app = tasks_cockpit();
    let text = snapshot::text(&mut app, 120, 30);
    assert!(text.contains("wire the lease heartbeat"), "{text}");
    assert!(text.contains("assignee"), "detail field: {text}");
    assert!(text.contains("ada"), "{text}");
}
