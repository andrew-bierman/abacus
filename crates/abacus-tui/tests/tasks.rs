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
    let tab = TasksTab::demo();
    let mut app = Cockpit::new(vec![Box::new(tab) as Box<dyn Tab>], 0, true);
    let text = snapshot::text(&mut app, 132, 36);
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
    assert!(text.contains("Deferred"), "{text}");
    assert!(text.contains("closed 2 hidden"), "{text}");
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
    for c in "verify tool".chars() {
        tab.key(key(KeyCode::Char(c)));
    }
    tab.key(key(KeyCode::Enter));
    let mut app = Cockpit::new(vec![Box::new(tab) as Box<dyn Tab>], 0, true);
    let text = snapshot::text(&mut app, 132, 36);
    assert!(text.contains("verify tool flags"), "{text}");
    assert!(text.contains("1 of 14"), "filtered count: {text}");
    assert!(!text.contains("wire the lease heartbeat"), "non-match hidden: {text}");
}

#[test]
fn sort_cycles_and_reverse() {
    let mut tab = TasksTab::demo();
    tab.key(key(KeyCode::Char('s')));
    let mut app = Cockpit::new(vec![Box::new(tab) as Box<dyn Tab>], 0, true);
    let text = snapshot::text(&mut app, 120, 30);
    assert!(text.contains("sort: created"), "{text}");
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
    assert!(text.contains("Fleet workspace"), "{text}");
    assert!(text.contains("Blocked by (0)"), "detail field: {text}");
    assert!(text.contains("mei"), "{text}");
}

#[test]
fn list_is_a_table_with_header_and_aligned_columns() {
    let mut app = tasks_cockpit();
    let text = snapshot::text(&mut app, 132, 36);
    let header = text
        .lines()
        .find(|l| l.contains("id") && l.contains("title") && l.contains("done"))
        .unwrap_or("");
    assert!(header.contains("st"), "status column: {header}");
    assert!(header.contains("dep") && header.contains("type") && header.contains("who"), "{header}");
    assert!(text.contains("╭─ ▸ Tasks · fleet"), "bordered pane: {text}");
}

#[test]
fn tree_is_default_and_titles_are_not_truncated_at_132() {
    let mut app = tasks_cockpit();
    let text = snapshot::text(&mut app, 132, 36);
    assert!(text.contains("├──") || text.contains("└──"), "tree branches: {text}");
    assert!(text.contains("▾ Fleet workspace"), "fold marker: {text}");
    assert!(text.contains("wire the lease heartbeat"), "full title at 132 cols: {text}");
    assert!(text.contains("doctor: stale export warning"), "full title at 132 cols: {text}");
    assert!(text.contains("verify tool flags against help"), "full title at 132 cols: {text}");
}

#[test]
fn graph_and_insights_views_render() {
    let mut tab = TasksTab::demo();
    tab.key(key(KeyCode::Char('v')));
    tab.key(key(KeyCode::Char('v')));
    let mut app = Cockpit::new(vec![Box::new(tab) as Box<dyn Tab>], 0, true);
    let text = snapshot::text(&mut app, 132, 36);
    assert!(text.contains("Graph · ac-01"), "{text}");
    assert!(text.contains("longest chain: none"), "{text}");
    assert!(text.contains("cycle ac-20 → ac-21 → ac-20"), "{text}");

    let mut tab = TasksTab::demo();
    for _ in 0..3 {
        tab.key(key(KeyCode::Char('v')));
    }
    let mut app = Cockpit::new(vec![Box::new(tab) as Box<dyn Tab>], 0, true);
    let text = snapshot::text(&mut app, 132, 36);
    assert!(text.contains("Insights · graph analysis"), "{text}");
    assert!(text.contains("Next picks"), "{text}");
    assert!(text.contains("Blockers to clear"), "{text}");
}
