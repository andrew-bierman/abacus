use abacus_tui::{AgentsTab, BoardTab, FactoryTab, LeasesTab, QueuesTab, Tab};
use tui_kit::snapshot;

fn render<T: Tab + 'static>(tab: T) -> String {
    let mut app = abacus_tui::Cockpit::new(vec![Box::new(tab) as Box<dyn Tab>], 0, true);
    snapshot::text(&mut app, 120, 30)
}

#[test]
fn board_shows_channels_threads_and_tasks() {
    let text = render(BoardTab::demo());
    assert!(text.contains("dev/web"), "{text}");
    assert!(text.contains("checkout times out"), "{text}");
    assert!(text.contains("fix CVE-123"), "{text}");
}

#[test]
fn leases_shows_held_stale_free() {
    let text = render(LeasesTab::demo());
    assert!(text.contains("dm-zoj"), "{text}");
    assert!(text.contains("2 held, 1 stale, 1 free"), "{text}");
    assert!(text.contains("bot-scheduler-01"), "{text}");
}

#[test]
fn queues_shows_runs_queue_and_attention() {
    let text = render(QueuesTab::demo());
    assert!(text.contains("T-1"), "{text}");
    assert!(text.contains("Queue 2"), "{text}");
    assert!(text.contains("gate_failed"), "{text}");
    assert!(text.contains("Needs attention 1"), "{text}");
}

#[test]
fn agents_shows_attention_sort_and_rate_limits() {
    let text = render(AgentsTab::demo());
    assert!(text.contains("mill@main"), "{text}");
    assert!(text.contains("sort: attention"), "{text}");
    assert!(text.contains("35%"), "{text}");
    assert!(text.contains("88%"), "{text}");
}

#[test]
fn factory_shows_needs_you_and_lanes() {
    let text = render(FactoryTab::demo());
    assert!(text.contains("Needs You / Blocked (5)"), "{text}");
    assert!(text.contains("Live Lanes 8 · 2 hosts"), "{text}");
    assert!(text.contains("operators-mac"), "{text}");
    assert!(text.contains("blocked by api-9"), "{text}");
    assert!(text.contains("Card Stream"), "{text}");
}
