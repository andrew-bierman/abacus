//! Render one tab (and optionally one view) into a TestBackend and print it.
//!
//! `cargo run -q -p abacus-tui --example shot -- tasks 132 36`
//! `cargo run -q -p abacus-tui --example shot -- tasks kanban 132 36`

use abacus_tui::{
    AgentsTab, BoardTab, Cockpit, FactoryTab, LeasesTab, QueuesTab, Tab, TasksTab,
};
use tui_kit::App;
use tui_kit::ratatui::crossterm::event::{KeyCode, KeyEvent, KeyModifiers};
use tui_kit::ratatui::style::Color;

fn main() {
    let args: Vec<String> = std::env::args().skip(1).collect();
    if args.len() < 3 {
        eprintln!("usage: shot <tab> [view] <cols> <rows>");
        std::process::exit(2);
    }
    let rows: u16 = args[args.len() - 1].parse().expect("rows");
    let cols: u16 = args[args.len() - 2].parse().expect("cols");
    let tab_name = args[0].as_str();
    let view = args.get(1).filter(|_| args.len() > 3).map(String::as_str);

    let tasks = TasksTab::demo();
    let summary = format!("fleet · {}", tasks.summary());
    let tabs: Vec<Box<dyn Tab>> = vec![
        Box::new(BoardTab::demo_placeholder()),
        Box::new(tasks),
        Box::new(LeasesTab::demo_placeholder()),
        Box::new(QueuesTab::demo_placeholder()),
        Box::new(AgentsTab::demo_placeholder()),
        Box::new(FactoryTab::demo_placeholder()),
    ];
    let idx = match tab_name {
        "board" => 0,
        "tasks" => 1,
        "leases" => 2,
        "queues" => 3,
        "agents" => 4,
        "factory" => 5,
        other => panic!("unknown tab {other}"),
    };
    let initial = match tab_name {
        "tasks" => 0,
        _ => 0,
    };
    let mut app = Cockpit::new(tabs, initial, true).with_fleet_summary(summary);
    // Direct tabs use a flat tab list in the cockpit for now; switch to the
    // requested tab by id.
    let order = ["board", "tasks", "leases", "queues", "agents", "factory"];
    for _ in 0..order.iter().position(|x| *x == tab_name).unwrap() {
        app.key(KeyEvent::new(KeyCode::Tab, KeyModifiers::NONE));
    }
    if let Some(v) = view
        && tab_name == "tasks"
    {
        let presses = match v {
            "list" | "tree" => 0,
            "kanban" => 1,
            "graph" => 2,
            "insights" => 3,
            other => panic!("unknown tasks view {other}"),
        };
        for _ in 0..presses {
            app.key(KeyEvent::new(KeyCode::Char('v'), KeyModifiers::NONE));
        }
        if v == "graph" {
            app.key(KeyEvent::new(KeyCode::Char('g'), KeyModifiers::NONE));
            app.key(KeyEvent::new(KeyCode::Char('g'), KeyModifiers::NONE));
        }
    }
    let _ = (idx, Color::Reset);
    let text = tui_kit::snapshot::text(&mut app, cols, rows);
    println!("{}", text.trim_end_matches('\n'));
}
