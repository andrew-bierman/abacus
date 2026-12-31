use std::process::ExitCode;

use abacus_tui::{AgentsTab, BoardTab, Cockpit, FactoryTab, LeasesTab, PlaceholderTab, QueuesTab, Tab, TasksTab, tab_index};
use clap::{CommandFactory, Parser, Subcommand};

#[derive(Parser, Debug)]
#[command(name = "abacus", version, about = "The fleet cockpit")]
struct Cli {
    #[command(subcommand)]
    command: Option<Command>,
}

#[derive(Subcommand, Debug)]
enum Command {
    /// Interactive cockpit; --demo uses invented fixture data.
    Tui {
        /// Use invented fixture data (also ABACUS_DEMO=1).
        #[arg(long)]
        demo: bool,
        /// Tab to open first: board, tasks, leases, queues, agents, factory.
        #[arg(long)]
        tab: Option<String>,
    },
}

fn demo_enabled(flag: bool, env: Option<&str>) -> bool {
    flag || env == Some("1")
}

fn main() -> ExitCode {
    let cli = Cli::parse();
    let Some(Command::Tui { demo, tab }) = cli.command else {
        // No subcommand: clap's help, exit 0 (as the Go binary does).
        Cli::command().print_help().ok();
        println!();
        return ExitCode::SUCCESS;
    };
    let demo = demo_enabled(demo, std::env::var("ABACUS_DEMO").ok().as_deref());
    if !demo {
        eprintln!("abacus: real data is not ported yet; run with --demo (or ABACUS_DEMO=1)");
        return ExitCode::from(1);
    }
    let initial = match tab.as_deref() {
        None => 0,
        Some(name) => match tab_index(name) {
            Some(idx) => idx,
            None => {
                eprintln!("tui: --tab takes board, tasks, leases, queues, agents, factory, cards or doctor (or diagnostics)");
                return ExitCode::from(2);
            }
        },
    };
    let titles = [
        ("board", "Board"),
        ("tasks", "Tasks"),
        ("leases", "Leases"),
        ("queues", "Queues"),
        ("agents", "Agents"),
        ("factory", "Factory"),
    ];
    let tasks_tab = TasksTab::demo();
    let summary = format!("fleet · {}", tasks_tab.summary());
    let mut tabs: Vec<Box<dyn Tab>> = Vec::new();
    let mut tasks_tab: Option<TasksTab> = Some(tasks_tab);
    for (id, title) in titles {
        match id {
            "board" => tabs.push(Box::new(BoardTab::demo())),
            "tasks" => tabs.push(Box::new(tasks_tab.take().expect("tasks tab"))),
            "leases" => tabs.push(Box::new(LeasesTab::demo())),
            "queues" => tabs.push(Box::new(QueuesTab::demo())),
            "agents" => tabs.push(Box::new(AgentsTab::demo())),
            "factory" => tabs.push(Box::new(FactoryTab::demo())),
            _ => tabs.push(Box::new(PlaceholderTab::new(id, title))),
        }
    }
    let mut cockpit = Cockpit::new(tabs, initial, demo).with_fleet_summary(summary);
    if tab.as_deref().is_some_and(|t| t.eq_ignore_ascii_case("doctor") || t.eq_ignore_ascii_case("diagnostics")) {
        cockpit = cockpit.doctor();
    }
    if let Err(err) = tui_kit::run(&mut cockpit) {
        eprintln!("abacus: {err}");
        return ExitCode::FAILURE;
    }
    ExitCode::SUCCESS
}


#[cfg(test)]
mod tests {
    use super::demo_enabled;

    #[test]
    fn demo_flag_enables_demo_data() {
        assert!(demo_enabled(true, None));
        assert!(demo_enabled(true, Some("0")));
    }

    #[test]
    fn abacus_demo_env_enables_demo_data() {
        assert!(demo_enabled(false, Some("1")));
        assert!(!demo_enabled(false, None));
        assert!(!demo_enabled(false, Some("0")));
    }
}
