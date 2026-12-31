//! Domain core: on-disk formats and contracts. No terminal code.
//!
//! The TUI renders only the typed reports here: [`demo`] fixtures for
//! `--demo`, [`View`] derivations from a [`TaskSnapshot`], and the
//! [`build_factory_snapshot`] builder. JSON field names and values match
//! the Go binary's `--demo --json` output (see `tests/json_parity.rs`).

pub mod demo;
pub mod factory;
pub mod graph;
pub mod json;
pub mod snapshot;
pub mod tree;
pub mod types;
pub mod view;
pub mod workspace;

pub use demo::{
    agents_at, board_report, demo_agents, demo_snapshot, factory_at, insights_report,
    leases_report, queues_report, task_history_at, task_snapshot, tasks_report,
};
pub use factory::{build_factory_snapshot, FactoryInput};
pub use graph::*;
pub use json::report_json;
pub use snapshot::{
    KanbanCard, KanbanColumn, KanbanReport, ReadingProgress, TaskComment, TaskCommentView,
    TaskDep, TaskDetailReport, TaskHistoryEvent, TaskHistoryReport, TaskIssue, TaskListReport,
    TaskRef, TaskRow, TaskSnapshot, TaskTreeReport, TaskTreeRow,
};
pub use tree::guide;
pub use types::*;
pub use view::{age, sort_rows, Sort, SortKey, View};
pub use workspace::*;
