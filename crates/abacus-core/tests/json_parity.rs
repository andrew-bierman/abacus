use abacus_core::*;
use chrono::{TimeZone, Utc};

fn fixed_now() -> chrono::DateTime<Utc> {
    Utc.with_ymd_and_hms(2026, 12, 31, 4, 20, 0).unwrap()
}

#[test]
fn demo_snapshot_has_fourteen_tasks_with_structure() {
    let snap = task_snapshot(fixed_now());
    assert_eq!(snap.issues.len(), 14);
    assert_eq!(snap.tracker, "fleet");
    let epic = snap.issues.iter().find(|i| i.id == "ac-01").unwrap();
    assert_eq!(epic.status, "open");
    assert!(epic.description.contains("60x24"));
    let hb = snap.issues.iter().find(|i| i.id == "ac-12").unwrap();
    assert_eq!(hb.comments.len(), 2);
    assert_eq!(hb.acceptance, "A resumed session keeps its lease without a stale window.");
    let deferred = snap.issues.iter().find(|i| i.id == "ac-36").unwrap();
    assert!(deferred.defer_until.is_some());
    let closed = snap.issues.iter().find(|i| i.id == "ac-03").unwrap();
    assert_eq!(closed.close_reason, "replaced by the snapshot reader");
}

#[test]
fn view_list_open_preset_matches_go_binary() {
    // Go: `tasks list --demo --json` -> matched 12, ready 3, first row ac-12.
    let snap = task_snapshot(fixed_now());
    let view = View::build(snap, fixed_now());
    let rep = view.list("open", Sort::default_sort(), "");
    assert_eq!(rep.matched, 12);
    assert_eq!(rep.total, 14);
    assert_eq!(rep.ready, 3);
    assert_eq!(rep.preset, "open");
    assert_eq!(rep.sort, "priority");
    assert_eq!(rep.rows[0].id, "ac-12");
    assert_eq!(rep.rows[0].age, "9d");
    assert_eq!(rep.rows[0].blocked_by, 0);
    assert_eq!(rep.rows[0].blocks, 1);
    assert_eq!(rep.rows[0].parent, "ac-01");
    assert_eq!(rep.rows[0].comments, 2);
    let ac01 = rep.rows.iter().find(|r| r.id == "ac-01").unwrap();
    assert_eq!(ac01.child_done, 1);
    assert_eq!(ac01.child_total, 5);
    assert!(ac01.ready);
    let ac20 = rep.rows.iter().find(|r| r.id == "ac-20").unwrap();
    assert!(ac20.blocked);
    assert_eq!(ac20.blocked_by, 1);
    assert_eq!(ac20.blocks, 1);
    let ac09 = rep.rows.iter().find(|r| r.id == "ac-09").unwrap();
    assert!(ac09.blocked);
    assert_eq!(ac09.blocked_by, 1);
}

#[test]
fn view_counts_match_demo_summary() {
    let snap = task_snapshot(fixed_now());
    let view = View::build(snap, fixed_now());
    let c = view.counts();
    assert_eq!(
        c,
        TaskCounts {
            total: 14,
            open: 6,
            in_progress: 3,
            blocked: 2,
            deferred: 1,
            closed: 2,
            ready: 3,
        }
    );
}

#[test]
fn view_detail_and_history() {
    let snap = task_snapshot(fixed_now());
    let view = View::build(snap, fixed_now());
    let d = view.detail("ac-12").unwrap();
    assert_eq!(d.row.id, "ac-12");
    assert_eq!(d.comments.len(), 2);
    assert_eq!(d.parent.as_ref().unwrap().id, "ac-01");
    assert!(d.description.contains("heartbeat"));
    let hist = task_history_at(fixed_now(), "ac-12", 0).unwrap();
    assert_eq!(hist.events.len(), 4); // created + 2 comments + status_changed
    assert_eq!(hist.events[0].kind, "commented");
    assert!(task_history_at(fixed_now(), "nope", 0).is_err());
}

#[test]
fn kanban_status_grouping() {
    let snap = task_snapshot(fixed_now());
    let view = View::build(snap, fixed_now());
    let rep = view.kanban("status", "", false);
    let keys: Vec<&str> = rep.columns.iter().map(|c| c.key.as_str()).collect();
    assert_eq!(keys, vec!["open", "in_progress", "blocked", "deferred", "closed"]);
    assert_eq!(rep.shown, 14);
    let closed = rep.columns.iter().find(|c| c.key == "closed").unwrap();
    assert_eq!(closed.count, 2);
    assert!(closed.folded);
}

#[test]
fn json_parity_against_go_shapes() {
    // Leases: Go `leases --demo --json` (summary, order, fields).
    let leases = leases_report();
    assert_eq!(leases.header.summary, "2 held, 1 stale, 1 free");
    assert_eq!(leases.header.state, Connection::Connected);
    let v: serde_json::Value = serde_json::to_value(&leases).unwrap();
    assert_eq!(v["leases"][0]["resource"], "dm-zoj");
    assert_eq!(v["leases"][0]["expires_at"], "12m");
    assert!(v["leases"][3].get("holder").is_none());

    // Board: Go `board --demo --json`.
    let board = board_report();
    assert_eq!(board.header.summary, "4 channels, 2 recent threads, 2 open tasks");
    let v: serde_json::Value = serde_json::to_value(&board).unwrap();
    assert_eq!(v["channels"][0]["path"], "dev/web");
    assert_eq!(v["threads"][0]["replies"], 2);
    assert_eq!(v["threads"][0]["last"]["id"], "17");
    assert_eq!(v["tasks"][0]["claimant"], "codex via ada");

    // Queues: Go `queues --demo --json`.
    let q = queues_report();
    assert_eq!(q.header.summary, "3 runs, 2 queued, 1 need attention");
    assert_eq!(q.header.state, Connection::Degraded);
    assert_eq!(q.header.source, "snapshot");
    let v: serde_json::Value = serde_json::to_value(&q).unwrap();
    assert_eq!(v["runs"][2]["stalled"], true);
    assert_eq!(v["history"][0]["outcome"], "stopped: gate red");

    // Tasks summary: Go `tasks --demo --json` counts.
    let t = tasks_report();
    assert_eq!(t.counts.total, 14);
    assert_eq!(t.recent[0].id, "ac-12");

    // Insights: Go demo.InsightsReport.
    let ins = insights_report();
    assert_eq!(ins.total_actionable, 3);
    assert_eq!(ins.cycles, vec![vec!["ac-20".to_string(), "ac-21".to_string(), "ac-20".to_string()]]);
}

#[test]
fn agents_at_fixed_now_matches_go_demo() {
    let rep = agents_at(fixed_now());
    assert_eq!(rep.header.summary, "6 agents: 1 running, 1 waiting, 1 idle");
    assert_eq!(rep.agents.len(), 6);
    // SortAgents order: waiting, error, running, idle, unknown, stopped.
    assert_eq!(rep.agents[0].id, "codex:41310");
    assert_eq!(rep.agents[1].id, "claude-code:demo-s4");
    assert_eq!(rep.agents[2].id, "claude-code:41022");
    assert_eq!(rep.agents[2].turn_tokens.len(), 18);
    assert_eq!(rep.rate_limits.len(), 2);
    assert!(!rep.rate_limits[0].stale);
    assert!(rep.rate_limits[1].stale);
    assert_eq!(rep.rate_limits[1].long_window_minutes, 43_200);
    assert_eq!(rep.token_rate, Some(310.0));
    assert_eq!(rep.host.as_ref().unwrap().cpu_percent, Some(37.5));
    let v: serde_json::Value = serde_json::to_value(&rep).unwrap();
    assert_eq!(v["agents"][0]["harness"], "codex");
    assert_eq!(v["agents"][0]["git"]["added"], 0);
    assert!(v["agents"][0].get("pid").is_some());
}

#[test]
fn factory_at_fixed_now_matches_go_demo() {
    let snap = factory_at(fixed_now());
    assert_eq!(snap.needs_you_count, 7);
    assert_eq!(snap.host_count, 2);
    assert_eq!(snap.total_runs, 8); // 3 queue runs + 3 in_progress + 2 blocked tasks
    assert_eq!(snap.total_agents, 5); // stopped agent excluded
    assert_eq!(snap.attention[0].id, "T-2");
    assert_eq!(snap.attention[0].kind, "needs-input");
    assert_eq!(snap.attention[1].id, "mill");
    assert_eq!(snap.attention[2].id, "T-3");
    assert_eq!(snap.attention[2].kind, "stalled");
    assert_eq!(snap.attention[3].id, "attic");
    assert_eq!(snap.attention[3].kind, "failed");
    assert_eq!(snap.lanes[0].host, "operators-mac");
    assert_eq!(snap.lanes[0].items[0].id, "T-3"); // stalled first
    assert_eq!(snap.lanes[1].host, "local");
    assert_eq!(snap.events[0].id, "T-2");
    assert_eq!(snap.events[0].to_stage, "Needs input");
    let v: serde_json::Value = serde_json::to_value(&snap).unwrap();
    assert_eq!(v["lanes"][0]["items"][0]["key"], "run:operators-mac:T-3");
    assert_eq!(v["lanes"][1]["items"][0]["key"], "agent:local:claude-code:demo-s4");
}

#[test]
fn report_json_adds_schema_and_demo_sorted() {
    let out = report_json(&leases_report(), true).unwrap();
    assert!(out.starts_with("{\n  \"demo\": true,"));
    assert!(out.contains("\"schema_version\": 1"));
    let v: serde_json::Value = serde_json::from_str(&out).unwrap();
    assert_eq!(v["domain"], "leases");
    let out = report_json(&leases_report(), false).unwrap();
    assert!(!out.contains("\"demo\""));
}

#[test]
fn slim_drops_text_keeps_counts() {
    let snap = task_snapshot(fixed_now());
    let slim = snap.slim();
    assert!(slim.slimmed);
    let hb = slim.issues.iter().find(|i| i.id == "ac-12").unwrap();
    assert!(hb.description.is_empty());
    assert!(hb.comments.is_empty());
    assert!(hb.has_description);
    assert_eq!(hb.comment_count, 2);
}

#[test]
fn tree_shows_epic_first_with_children() {
    let snap = task_snapshot(fixed_now());
    let view = View::build(snap, fixed_now());
    let rep = view.tree("open", Sort::default_sort(), "", &std::collections::HashSet::new());
    assert_eq!(rep.matched, 12);
    assert_eq!(rep.rows[0].row.id, "ac-01");
    assert_eq!(rep.rows[0].depth, 0);
    assert!(rep.rows[0].has_children);
    // children of ac-01 appear under it, depth 1
    let child = rep.rows.iter().find(|r| r.row.id == "ac-12").unwrap();
    assert_eq!(child.depth, 1);
    assert!(!child.guide.is_empty());
    // folding ac-01 hides its children
    let mut folded = std::collections::HashSet::new();
    folded.insert("ac-01".to_string());
    let rep2 = view.tree("open", Sort::default_sort(), "", &folded);
    assert_eq!(rep2.rows[0].row.id, "ac-01");
    assert!(rep2.rows[0].folded);
    assert!(rep2.rows[0].hidden > 0);
    assert!(!rep2.rows.iter().any(|r| r.row.id == "ac-12"));
}
