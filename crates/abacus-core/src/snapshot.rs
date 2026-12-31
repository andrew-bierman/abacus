//! The tracker snapshot: one read of the tracker, from which every task view
//! (list, detail, tree, kanban) is derived. Mirrors `internal/core/tasks_view.go`.

use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TaskDep {
    #[serde(rename = "dependsOn")]
    pub depends_on: String,
    #[serde(rename = "type")]
    pub type_: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub gate: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TaskComment {
    pub author: String,
    pub text: String,
    #[serde(rename = "createdAt")]
    pub created_at: DateTime<Utc>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TaskIssue {
    pub id: String,
    pub title: String,
    #[serde(default)]
    pub description: String,
    #[serde(default)]
    pub design: String,
    #[serde(default)]
    pub notes: String,
    #[serde(default)]
    pub acceptance: String,
    pub status: String,
    pub priority: i64,
    #[serde(default)]
    pub type_: String,
    #[serde(default)]
    pub assignee: String,
    #[serde(default)]
    pub labels: Vec<String>,
    #[serde(rename = "createdAt")]
    pub created_at: DateTime<Utc>,
    #[serde(rename = "updatedAt")]
    pub updated_at: DateTime<Utc>,
    #[serde(default, rename = "closedAt")]
    pub closed_at: Option<DateTime<Utc>>,
    #[serde(default, rename = "deferUntil")]
    pub defer_until: Option<DateTime<Utc>>,
    #[serde(default)]
    pub close_reason: String,
    #[serde(default)]
    pub deps: Vec<TaskDep>,
    #[serde(default)]
    pub comments: Vec<TaskComment>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub workspace: String,
    #[serde(default)]
    pub reported_deps: i64,
    #[serde(default)]
    pub reported_comments: i64,
    #[serde(default)]
    pub has_reported_deps: bool,
    #[serde(default)]
    pub has_description: bool,
    #[serde(default)]
    pub comment_count: i64,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TaskSnapshot {
    pub issues: Vec<TaskIssue>,
    #[serde(rename = "readAt")]
    pub read_at: DateTime<Utc>,
    #[serde(default)]
    pub tracker: String,
    #[serde(default)]
    pub root: String,
    #[serde(default)]
    pub warnings: Vec<String>,
    #[serde(default)]
    pub deps_unknown: bool,
    #[serde(default)]
    pub slimmed: bool,
    #[serde(default)]
    pub unread: Vec<String>,
}

impl TaskSnapshot {
    /// Drop free text, keeping whether there was a description and how many
    /// comments there were. Lists, trees and boards read the same from it.
    pub fn slim(&self) -> Self {
        if self.slimmed {
            return self.clone();
        }
        let mut out = self.clone();
        for it in &mut out.issues {
            it.has_description = it.has_description || !it.description.trim().is_empty();
            it.comment_count = it.comment_count.max(it.comments.len() as i64);
            it.description.clear();
            it.design.clear();
            it.notes.clear();
            it.acceptance.clear();
            it.comments.clear();
        }
        out.slimmed = true;
        out
    }
}

/// One task in the list: stored fields plus values derived from the whole
/// snapshot (blocked / ready / parent / child progress).
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TaskRow {
    pub id: String,
    pub title: String,
    pub status: String,
    pub priority: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub type_: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub assignee: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub labels: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub created_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub updated_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub defer_until: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub age: String,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub blocked_by: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub blocks: i64,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub blocked: bool,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub ready: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub parent: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub held_by: String,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub child_done: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub child_total: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub comments: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub workspace: String,
}

fn i64_is_zero(v: &i64) -> bool {
    *v == 0
}
fn bool_is_false(v: &bool) -> bool {
    !*v
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct ReadingProgress {
    pub done: i64,
    pub total: i64,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TaskListReport {
    #[serde(flatten)]
    pub header: crate::types::Header,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub query: String,
    pub preset: String,
    pub sort: String,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub descending: bool,
    pub rows: Vec<TaskRow>,
    pub matched: i64,
    pub total: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub offset: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub limit: i64,
    pub ready: i64,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub deps_unknown: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub tracker: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub read_at: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub warnings: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub progress: Option<ReadingProgress>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TaskRef {
    pub id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub title: String,
    pub status: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TaskCommentView {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub author: String,
    pub text: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub created_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub age: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TaskDetailReport {
    #[serde(flatten)]
    pub header: crate::types::Header,
    pub row: TaskRow,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub description: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub design: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub notes: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub acceptance: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub close_reason: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub closed_at: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub comments: Vec<TaskCommentView>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub parent: Option<TaskRef>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub blocked_by: Vec<TaskRef>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub blocks: Vec<TaskRef>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub children: Vec<TaskRef>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TaskTreeRow {
    #[serde(flatten)]
    pub row: TaskRow,
    pub depth: i64,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub has_children: bool,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub folded: bool,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub hidden: i64,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub context: bool,
    /// Drawing prefix (branch lines and fold mark); a render hint, not JSON.
    #[serde(skip, default)]
    pub guide: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TaskTreeReport {
    #[serde(flatten)]
    pub header: crate::types::Header,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub query: String,
    pub preset: String,
    pub sort: String,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub descending: bool,
    pub rows: Vec<TaskTreeRow>,
    pub matched: i64,
    pub total: i64,
    pub shown: i64,
    pub ready: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub folded: i64,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub folds_paused: bool,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub orphans: i64,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub parent_cycles: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub tracker: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub read_at: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub warnings: Vec<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct KanbanCard {
    pub id: String,
    pub title: String,
    pub status: String,
    pub priority: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub type_: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub assignee: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub age: String,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub blocked_by: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub blocks: i64,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub blocked: bool,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub ready: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub workspace: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct KanbanColumn {
    pub key: String,
    pub title: String,
    pub count: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub p0p1: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub blocked: i64,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub folded: bool,
    pub cards: Vec<KanbanCard>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct KanbanReport {
    #[serde(flatten)]
    pub header: crate::types::Header,
    pub group: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub query: String,
    pub columns: Vec<KanbanColumn>,
    pub shown: i64,
    pub total: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub closed_hidden: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub tracker: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub read_at: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub warnings: Vec<String>,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub deps_unknown: bool,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TaskHistoryEvent {
    pub at: DateTime<Utc>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub actor: String,
    pub kind: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub detail: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TaskHistoryReport {
    pub id: String,
    pub events: Vec<TaskHistoryEvent>,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub truncated: bool,
    pub read_at: DateTime<Utc>,
}
