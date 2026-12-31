//! Typed domain reports the cockpit renders. Field order and `json` names follow
//! `internal/core` in the Go sources; top-level documents get `schema_version`
//! (and `demo`) via [`crate::json::report_json`], as Go's `ReportJSON` does.

use serde::{Deserialize, Serialize};

pub const SCHEMA_VERSION: i64 = 1;
pub const SOURCE_LIVE: &str = "live";
pub const SOURCE_SNAPSHOT: &str = "snapshot";
pub const SOURCE_GRAPH: &str = "graph analysis";
pub const SOURCE_TRACKER: &str = "tracker subset";

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, Default)]
#[serde(rename_all = "kebab-case")]
pub enum Connection {
    #[default]
    Connected,
    NotConnected,
    Degraded,
    NeedsSetup,
}

impl Connection {
    pub fn label(self) -> &'static str {
        match self {
            Self::Connected => "connected",
            Self::NotConnected => "not-connected",
            Self::Degraded => "degraded",
            Self::NeedsSetup => "needs-setup",
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, Default)]
pub enum Tone {
    #[serde(rename = "ok")]
    Ok,
    #[serde(rename = "fail")]
    Fail,
    #[serde(rename = "warn")]
    Warn,
    #[serde(rename = "info")]
    Info,
    #[serde(rename = "muted")]
    #[default]
    Muted,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct Guide {
    pub domain: String,
    pub step: String,
    pub message: String,
    pub action: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub detail: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct Header {
    pub domain: String,
    pub title: String,
    pub state: Connection,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub source: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub summary: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub reason: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub how_to_connect: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub setup: Option<Guide>,
}

impl Header {
    pub fn new(domain: &str, title: &str, state: Connection) -> Self {
        Self {
            domain: domain.to_string(),
            title: title.to_string(),
            state,
            ..Default::default()
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TaskCounts {
    pub total: i64,
    pub open: i64,
    pub in_progress: i64,
    pub blocked: i64,
    pub deferred: i64,
    pub closed: i64,
    pub ready: i64,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct Task {
    pub id: String,
    pub title: String,
    pub status: String,
    pub priority: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub type_: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub assignee: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub updated_at: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub labels: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub depends_on: Vec<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TasksReport {
    #[serde(flatten)]
    pub header: Header,
    pub counts: TaskCounts,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub workspaces: Vec<ProjectInfo>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub recent: Vec<Task>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub insights: Option<InsightsReport>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub unreadable: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub not_set_up: Vec<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct ProjectInfo {
    pub name: String,
    pub dir: String,
    pub source: String,
    pub state: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub problem: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub suggest: String,
    pub tasks: i64,
    pub open: i64,
    pub ready: i64,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct Ranked {
    pub id: String,
    pub value: f64,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct Pick {
    pub id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub title: String,
    #[serde(default, skip_serializing_if = "f64_is_zero")]
    pub score: f64,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub reasons: Vec<String>,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub unblocks: i64,
}

fn f64_is_zero(v: &f64) -> bool {
    *v == 0.0
}
fn i64_is_zero(v: &i64) -> bool {
    *v == 0
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct Track {
    pub id: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub items: Vec<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct InsightsReport {
    #[serde(flatten)]
    pub header: Header,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub top_picks: Vec<Pick>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub blockers: Vec<Pick>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub critical_path: Vec<Ranked>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub bottlenecks: Vec<Ranked>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub influencers: Vec<Ranked>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub cycles: Vec<Vec<String>>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub tracks: Vec<Track>,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub total_actionable: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub total_blocked: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub critical_path_note: String,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub empty: bool,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub graph_nodes: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub graph_edges: i64,
}

fn bool_is_false(v: &bool) -> bool {
    !*v
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct Lease {
    pub resource: String,
    pub state: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub holder: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub expires_at: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct LeasesReport {
    #[serde(flatten)]
    pub header: Header,
    pub leases: Vec<Lease>,
}

impl LeasesReport {
    pub fn summarize(&self) -> String {
        let (mut held, mut stale, mut free) = (0, 0, 0);
        for l in &self.leases {
            match l.state.as_str() {
                "held" => held += 1,
                "stale" => stale += 1,
                "free" => free += 1,
                _ => {}
            }
        }
        format!("{held} held, {stale} stale, {free} free")
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct Origin {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub instance: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub ssh_host: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub read_only: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct QueueRun {
    pub issue: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub state: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub phase: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub machine: String,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub stalled: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub workflow: String,
    #[serde(skip, default)]
    pub session: String,
    #[serde(skip, default)]
    pub attempt: i64,
    #[serde(skip, default)]
    pub actor: String,
    #[serde(skip, default)]
    pub last_event_age: String,
    #[serde(flatten)]
    pub origin: Origin,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct QueueItem {
    pub id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub title: String,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub blocked: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub machine: String,
    #[serde(skip, default)]
    pub blockers: Vec<String>,
    #[serde(flatten)]
    pub origin: Origin,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct Attention {
    pub issue: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub reason: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub detail: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub machine: String,
    #[serde(skip, default)]
    pub since: String,
    #[serde(flatten)]
    pub origin: Origin,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct HistoryItem {
    pub issue: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub title: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub outcome: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub updated_at: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct QueuesReport {
    #[serde(flatten)]
    pub header: Header,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub runs: Vec<QueueRun>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub queue: Vec<QueueItem>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub attention: Vec<Attention>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub history: Vec<HistoryItem>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub offline_hosts: Vec<String>,
}

impl QueuesReport {
    pub fn summarize(&self) -> String {
        if self.header.source == SOURCE_TRACKER {
            format!(
                "{} runs, {} need attention ({}, no live daemon)",
                self.runs.len(),
                self.attention.len(),
                SOURCE_TRACKER
            )
        } else {
            format!(
                "{} runs, {} queued, {} need attention",
                self.runs.len(),
                self.queue.len(),
                self.attention.len()
            )
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct BoardChannel {
    pub path: String,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub threads: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub messages: i64,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct BoardMessage {
    pub id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub channel: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub author: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub text: String,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub cut: bool,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct BoardThread {
    pub root: BoardMessage,
    pub replies: i64,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub last: Option<BoardMessage>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct BoardTask {
    pub id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub channel: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub text: String,
    pub state: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub claimant: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub until: String,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub cut: bool,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct BoardReport {
    #[serde(flatten)]
    pub header: Header,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub channels: Vec<BoardChannel>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub threads: Vec<BoardThread>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub tasks: Vec<BoardTask>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub truncated: String,
}

impl BoardReport {
    pub fn summarize(&self) -> String {
        let count = |n: usize, one: &str, many: &str| {
            if n == 1 {
                format!("1 {one}")
            } else {
                format!("{n} {many}")
            }
        };
        format!(
            "{}, {}, {}",
            count(self.channels.len(), "channel", "channels"),
            count(self.threads.len(), "recent thread", "recent threads"),
            count(self.tasks.len(), "open task", "open tasks")
        )
    }
}

// ---- Agents ----

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct TermRef {
    pub kind: String,
    #[serde(rename = "ref")]
    pub ref_: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub command: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct AgentPort {
    pub port: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub pid: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub command: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct AgentChild {
    pub pid: i64,
    pub command: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub mem_kb: Option<i64>,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub port: i64,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct Subagent {
    pub name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub state: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tokens: Option<i64>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct AgentGit {
    pub added: i64,
    pub modified: i64,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct Agent {
    pub id: String,
    pub harness: String,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub pid: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub session_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub repo: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub branch: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub worktree: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub cwd: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model: String,
    pub state: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub task: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_activity: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tokens: Option<i64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub cost_usd: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub context_pct: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub context_tokens: Option<i64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub context_window: Option<i64>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub turn_tokens: Vec<i64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub git: Option<AgentGit>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub term: Option<TermRef>,
    pub source: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub sources: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub ports: Vec<AgentPort>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub children: Vec<AgentChild>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub subagents: Vec<Subagent>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct RateLimit {
    pub harness: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub account: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub plan: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub five_hour_pct: Option<f64>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub five_hour_resets_at: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub seven_day_pct: Option<f64>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub seven_day_resets_at: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub five_hour_expected_pct: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub five_hour_ahead_of_pace: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub five_hour_will_last_to_reset: Option<bool>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub five_hour_projected_exhaustion_at: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub seven_day_expected_pct: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub seven_day_ahead_of_pace: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub seven_day_will_last_to_reset: Option<bool>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub seven_day_projected_exhaustion_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub source_host: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub updated_at: String,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub short_window_minutes: i64,
    #[serde(default, skip_serializing_if = "i64_is_zero")]
    pub long_window_minutes: i64,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub stale: bool,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct HostVitals {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub cpu_percent: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub mem_used: Option<i64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub mem_total: Option<i64>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub load: Vec<f64>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct AgentsReport {
    #[serde(flatten)]
    pub header: Header,
    pub agents: Vec<Agent>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub rate_limits: Vec<RateLimit>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub orphan_ports: Vec<AgentPort>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub token_rate: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub host: Option<HostVitals>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub notes: Vec<String>,
}

impl AgentsReport {
    pub fn summarize(&self) -> String {
        let (mut running, mut waiting, mut idle) = (0, 0, 0);
        for a in &self.agents {
            match a.state.as_str() {
                "running" => running += 1,
                "waiting" => waiting += 1,
                "idle" => idle += 1,
                _ => {}
            }
        }
        format!(
            "{} agents: {running} running, {waiting} waiting, {idle} idle",
            self.agents.len()
        )
    }
}

// ---- Factory ----

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct FactoryAttentionItem {
    pub kind: String,
    pub id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub host: String,
    pub reason: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub detail: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub since: String,
    pub tone: Tone,
    #[serde(flatten)]
    pub origin: Origin,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct FactoryLaneItem {
    pub key: String,
    pub kind: String,
    pub id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub title: String,
    pub host: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub step: String,
    pub state: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub workflow: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub actor: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub duration: String,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub stalled: bool,
    pub tone: Tone,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub detail: String,
    #[serde(flatten)]
    pub origin: Origin,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct FactoryHostLane {
    pub host: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub quota_summary: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub spend_summary: String,
    #[serde(default, skip_serializing_if = "bool_is_false")]
    pub offline: bool,
    pub active_count: i64,
    pub blocked_count: i64,
    pub stalled_count: i64,
    pub items: Vec<FactoryLaneItem>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct FactoryEvent {
    pub id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub title: String,
    pub from_stage: String,
    pub to_stage: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub host: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub detail: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub at: String,
    pub tone: Tone,
    #[serde(flatten)]
    pub origin: Origin,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct FactorySnapshot {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub collected_at: String,
    pub attention: Vec<FactoryAttentionItem>,
    pub lanes: Vec<FactoryHostLane>,
    pub events: Vec<FactoryEvent>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub offline_hosts: Vec<String>,
    pub total_runs: i64,
    pub total_agents: i64,
    pub needs_you_count: i64,
    pub host_count: i64,
}
