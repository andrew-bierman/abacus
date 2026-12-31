use std::process::ExitCode;

use abacus_tui::{Cockpit, PlaceholderTab, Tab, TasksTab, tab_index};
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

fn main() -> ExitCode {
    let cli = Cli::parse();
    let Some(Command::Tui { demo, tab }) = cli.command else {
        // No subcommand: clap's help, exit 0 (as the Go binary does).
        Cli::command().print_help().ok();
        println!();
        return ExitCode::SUCCESS;
    };
    let demo = demo || std::env::var("ABACUS_DEMO").is_ok_and(|v| v == "1");
    let initial = match tab.as_deref() {
        None => 0,
        Some(name) => match tab_index(name) {
            Some(idx) => idx,
            None => {
                eprintln!(
                    "abacus: unknown tab {name:?} (expected one of: board, tasks, leases, queues, agents, factory)"
                );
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
    let mut tabs: Vec<Box<dyn Tab>> = Vec::new();
    for (id, title) in titles {
        if id == "tasks" {
            tabs.push(Box::new(TasksTab::demo()));
        } else {
            tabs.push(Box::new(PlaceholderTab::new(id, title)));
        }
    }
    let mut cockpit = Cockpit::new(tabs, initial, demo);
    if let Err(err) = tui_kit::run(&mut cockpit) {
        eprintln!("abacus: {err}");
        return ExitCode::FAILURE;
    }
    ExitCode::SUCCESS
}
