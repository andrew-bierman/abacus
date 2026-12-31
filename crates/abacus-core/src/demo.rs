//! Demo fixtures: invented data, no I/O. Times are relative to the `now`
//! passed in, so a fixed `now` reproduces the Go binary's `--demo --json`
//! output exactly. The anchored variants use a process-lifetime anchor
//! (first call), like Go's `started` var, so repeated reads do not drift.

use std::sync::OnceLock;

use chrono::{DateTime, Duration, Utc};

use crate::snapshot::*;
use crate::types::*;

fn ago(now: DateTime<Utc>, hours: f64) -> DateTime<Utc> {
    now - Duration::milliseconds((hours * 3_600_000.0) as i64)
}

fn rfc(t: DateTime<Utc>) -> String {
    t.to_rfc3339_opts(chrono::SecondsFormat::Secs, true)
}

/// The demo tracker: fourteen invented tasks. Mirrors `internal/demo/snapshot.go`.
pub fn task_snapshot(now: DateTime<Utc>) -> TaskSnapshot {
    let mk = |id: &str, title: &str, status: &str, prio: i64, typ: &str, who: &str,
                   created_h: f64, labels: Vec<&str>, deps: Vec<TaskDep>| TaskIssue {
        id: id.to_string(),
        title: title.to_string(),
        status: status.to_string(),
        priority: prio,
        type_: typ.to_string(),
        assignee: who.to_string(),
        labels: labels.into_iter().map(str::to_string).collect(),
        created_at: ago(now, created_h),
        updated_at: ago(now, created_h / 3.0),
        deps,
        ..Default::default()
    };
    let blocks = |id: &str| TaskDep {
        depends_on: id.to_string(),
        type_: "blocks".to_string(),
        ..Default::default()
    };
    let child = || TaskDep {
        depends_on: "ac-01".to_string(),
        type_: "parent-child".to_string(),
        ..Default::default()
    };

    let mut epic = mk(
        "ac-01",
        "Fleet workspace",
        "open",
        1,
        "epic",
        "mei",
        24.0 * 30.0,
        vec!["workspace"],
        vec![],
    );
    epic.description = "# Goal\n\nOne place to see and steer the fleet.\n\n- leases show who holds what\n- queues show what is running\n- tasks show what is next\n\nKeep every screen readable at **60x24**.".to_string();

    let mut hb = mk(
        "ac-12",
        "wire the lease heartbeat",
        "in_progress",
        0,
        "bug",
        "ada",
        24.0 * 9.0,
        vec!["core", "leases"],
        vec![child()],
    );
    hb.description = "The heartbeat misses a beat when a session resumes, so a live lease looks stale for up to a minute.\n\n## Plan\n\n- renew on resume, not on the next tick\n- show the miss in Doctor\n\n```\nrenew --lease dm-zoj --now\n```\n\nUses `renew` with the `--now` flag.".to_string();
    hb.comments = vec![
        TaskComment {
            author: "mei".into(),
            text: "Seen twice on the laptop after sleep.".into(),
            created_at: ago(now, 30.0),
        },
        TaskComment {
            author: "ada".into(),
            text: "Reproduced. The tick interval is the cause; fix is small.".into(),
            created_at: ago(now, 6.0),
        },
    ];
    hb.acceptance = "A resumed session keeps its lease without a stale window.".to_string();

    let digest = mk(
        "ac-09",
        "queue attention digest",
        "open",
        2,
        "feature",
        "",
        24.0 * 12.0,
        vec!["queues"],
        vec![child(), blocks("ac-12")],
    );

    let mut deferred = mk(
        "ac-36",
        "verify tool flags against help",
        "deferred",
        3,
        "chore",
        "mei",
        24.0 * 40.0,
        vec!["later"],
        vec![],
    );
    deferred.defer_until = Some(now + Duration::days(14));

    let mut closed = mk(
        "ac-03",
        "retire the old poller",
        "closed",
        3,
        "task",
        "ada",
        24.0 * 20.0,
        vec!["core"],
        vec![child()],
    );
    closed.closed_at = Some(ago(now, 24.0 * 5.0));
    closed.close_reason = "replaced by the snapshot reader".to_string();

    let mut c04 = mk(
        "ac-04",
        "document the write gate",
        "closed",
        2,
        "chore",
        "mei",
        24.0 * 18.0,
        vec![],
        vec![],
    );
    c04.closed_at = Some(ago(now, 24.0 * 8.0));

    let issues = vec![
        epic,
        closed,
        c04,
        digest,
        hb,
        mk(
            "ac-15",
            "lease holder column",
            "open",
            1,
            "feature",
            "mei",
            24.0 * 6.0,
            vec!["leases", "ui"],
            vec![child()],
        ),
        mk(
            "ac-16",
            "stale lease warning",
            "open",
            2,
            "task",
            "",
            24.0 * 5.0,
            vec!["leases"],
            vec![child(), blocks("ac-15")],
        ),
        mk(
            "ac-20",
            "split graph source from export",
            "in_progress",
            1,
            "task",
            "ada",
            24.0 * 4.0,
            vec!["core"],
            vec![blocks("ac-21")],
        ),
        mk(
            "ac-21",
            "export reader",
            "open",
            2,
            "task",
            "",
            24.0 * 4.0,
            vec!["core"],
            vec![blocks("ac-20")],
        ),
        mk(
            "ac-25",
            "doctor: stale export warning",
            "blocked",
            2,
            "bug",
            "ada",
            24.0 * 3.0,
            vec!["doctor"],
            vec![],
        ),
        mk(
            "ac-27",
            "board thread digest",
            "blocked",
            3,
            "feature",
            "",
            24.0 * 2.0,
            vec!["later"],
            vec![],
        ),
        mk(
            "ac-30",
            "saved filters",
            "open",
            3,
            "feature",
            "",
            24.0 * 2.0,
            vec!["later", "ui"],
            vec![],
        ),
        mk(
            "ac-33",
            "help overlay per view",
            "in_progress",
            3,
            "task",
            "mei",
            30.0,
            vec!["ui"],
            vec![],
        ),
        deferred,
    ];
    TaskSnapshot {
        issues,
        read_at: now,
        tracker: "fleet".to_string(),
        ..Default::default()
    }
}

static ANCHOR: OnceLock<DateTime<Utc>> = OnceLock::new();

fn anchor() -> DateTime<Utc> {
    *ANCHOR.get_or_init(Utc::now)
}

/// Demo snapshot anchored at first use (Go's `started`); only `read_at` moves.
pub fn demo_snapshot() -> TaskSnapshot {
    let mut snap = task_snapshot(anchor());
    snap.read_at = Utc::now();
    snap
}

/// Demo Tasks summary. Mirrors `demo.TasksReport`.
pub fn tasks_report() -> TasksReport {
    TasksReport {
        header: Header {
            domain: "tasks".into(),
            title: "Tasks".into(),
            state: Connection::Connected,
            source: SOURCE_LIVE.into(),
            ..Default::default()
        },
        counts: TaskCounts {
            total: 14,
            open: 6,
            in_progress: 3,
            blocked: 2,
            deferred: 1,
            closed: 2,
            ready: 3,
        },
        recent: vec![
            Task {
                id: "ac-12".into(),
                title: "wire the lease heartbeat".into(),
                status: "in_progress".into(),
                priority: 0,
                type_: "bug".into(),
                assignee: "ada".into(),
                ..Default::default()
            },
            Task {
                id: "ac-09".into(),
                title: "queue attention digest".into(),
                status: "open".into(),
                priority: 2,
                type_: "feature".into(),
                ..Default::default()
            },
            Task {
                id: "ac-03".into(),
                title: "retire the old poller".into(),
                status: "closed".into(),
                priority: 3,
                type_: "task".into(),
                assignee: "ada".into(),
                ..Default::default()
            },
        ],
        ..Default::default()
    }
}

/// Demo graph insights. Mirrors `demo.InsightsReport`.
pub fn insights_report() -> InsightsReport {
    InsightsReport {
        header: Header {
            domain: "tasks".into(),
            title: "Insights".into(),
            state: Connection::Connected,
            source: SOURCE_GRAPH.into(),
            ..Default::default()
        },
        top_picks: vec![
            Pick {
                id: "ac-12".into(),
                title: "wire the lease heartbeat".into(),
                reasons: vec![
                    "P0 bug in progress".into(),
                    "unblocks the queue attention digest".into(),
                ],
                unblocks: 2,
                ..Default::default()
            },
            Pick {
                id: "ac-15".into(),
                title: "lease holder column".into(),
                reasons: vec!["P1 and ready".into(), "unblocks the stale lease warning".into()],
                unblocks: 1,
                ..Default::default()
            },
            Pick {
                id: "ac-30".into(),
                title: "saved filters".into(),
                reasons: vec!["ready, nothing waits on it".into()],
                ..Default::default()
            },
        ],
        blockers: vec![
            Pick {
                id: "ac-12".into(),
                title: "wire the lease heartbeat".into(),
                unblocks: 2,
                ..Default::default()
            },
            Pick {
                id: "ac-15".into(),
                title: "lease holder column".into(),
                unblocks: 1,
                ..Default::default()
            },
        ],
        bottlenecks: vec![
            Ranked {
                id: "ac-12".into(),
                value: 4.5,
            },
            Ranked {
                id: "ac-15".into(),
                value: 2.0,
            },
            Ranked {
                id: "ac-09".into(),
                value: 0.5,
            },
        ],
        critical_path: vec![
            Ranked {
                id: "ac-12".into(),
                value: 3.0,
            },
            Ranked {
                id: "ac-09".into(),
                value: 2.0,
            },
            Ranked {
                id: "ac-15".into(),
                value: 2.0,
            },
            Ranked {
                id: "ac-16".into(),
                value: 1.0,
            },
        ],
        influencers: vec![
            Ranked {
                id: "ac-12".into(),
                value: 0.61,
            },
            Ranked {
                id: "ac-09".into(),
                value: 0.42,
            },
            Ranked {
                id: "ac-15".into(),
                value: 0.35,
            },
        ],
        cycles: vec![vec!["ac-20".into(), "ac-21".into(), "ac-20".into()]],
        tracks: vec![
            Track {
                id: "track-A".into(),
                items: vec!["ac-12".into(), "ac-09".into()],
            },
            Track {
                id: "track-B".into(),
                items: vec!["ac-15".into(), "ac-16".into()],
            },
        ],
        total_actionable: 3,
        total_blocked: 4,
        ..Default::default()
    }
}

/// Demo leases. Mirrors `demo.LeasesReport`.
pub fn leases_report() -> LeasesReport {
    let mut r = LeasesReport {
        header: Header {
            domain: "leases".into(),
            title: "Leases".into(),
            state: Connection::Connected,
            source: SOURCE_LIVE.into(),
            ..Default::default()
        },
        leases: vec![
            Lease {
                resource: "dm-zoj".into(),
                state: "held".into(),
                holder: "bot-scheduler-01".into(),
                expires_at: "12m".into(),
            },
            Lease {
                resource: "dm-00h".into(),
                state: "held".into(),
                holder: "agent-notebook-1".into(),
                expires_at: "3m".into(),
            },
            Lease {
                resource: "dm-1k2".into(),
                state: "stale".into(),
                holder: "claude-mac".into(),
                ..Default::default()
            },
            Lease {
                resource: "ac-9x1".into(),
                state: "free".into(),
                ..Default::default()
            },
        ],
    };
    r.header.summary = r.summarize();
    r
}

/// Demo board. Mirrors `demo.BoardReport`.
pub fn board_report() -> BoardReport {
    let mut r = BoardReport {
        header: Header {
            domain: "board".into(),
            title: "Board".into(),
            state: Connection::Connected,
            source: SOURCE_LIVE.into(),
            ..Default::default()
        },
        channels: vec![
            BoardChannel {
                path: "dev/web".into(),
                threads: 3,
                ..Default::default()
            },
            BoardChannel {
                path: "work".into(),
                threads: 3,
                ..Default::default()
            },
            BoardChannel {
                path: "dev".into(),
                threads: 1,
                ..Default::default()
            },
            BoardChannel {
                path: "ops".into(),
                ..Default::default()
            },
        ],
        threads: vec![
            BoardThread {
                root: BoardMessage {
                    id: "15".into(),
                    channel: "dev/web".into(),
                    author: "ada".into(),
                    at: "2026-11-22T20:12:05Z".into(),
                    text: "checkout times out for carts over 40 items, started after the 14:02 deploy".into(),
                    ..Default::default()
                },
                replies: 2,
                last: Some(BoardMessage {
                    id: "17".into(),
                    channel: "dev/web".into(),
                    author: "ada/claude".into(),
                    at: "2026-11-22T20:14:40Z".into(),
                    text: "rolled back to d4e5f6; watching the error rate".into(),
                    ..Default::default()
                }),
            },
            BoardThread {
                root: BoardMessage {
                    id: "2".into(),
                    channel: "dev".into(),
                    author: "ada".into(),
                    at: "2026-11-22T19:01:00Z".into(),
                    text: "deploys are green again".into(),
                    ..Default::default()
                },
                replies: 0,
                ..Default::default()
            },
        ],
        tasks: vec![
            BoardTask {
                id: "16".into(),
                channel: "work".into(),
                text: "fix CVE-123 in acme/web".into(),
                state: "claimed".into(),
                claimant: "codex via ada".into(),
                until: "2026-11-22T21:09:29Z".into(),
                ..Default::default()
            },
            BoardTask {
                id: "6".into(),
                channel: "work".into(),
                text: "review the fix".into(),
                state: "ready".into(),
                ..Default::default()
            },
        ],
        ..Default::default()
    };
    r.header.summary = r.summarize();
    r
}

/// Demo queues, from the vendored Lambe contract fixtures. Mirrors
/// `lambe.queuesReport(v, demo=true)`.
pub fn queues_report() -> QueuesReport {
    let mut r = QueuesReport {
        header: Header {
            domain: "queues".into(),
            title: "Queues".into(),
            state: Connection::Degraded,
            source: SOURCE_SNAPSHOT.into(),
            reason: "demo data: fixtures, no live daemon".into(),
            ..Default::default()
        },
        runs: vec![
            QueueRun {
                issue: "T-1".into(),
                state: "running".into(),
                phase: "gating".into(),
                machine: "operators-mac".into(),
                workflow: "general".into(),
                session: "ses-t1".into(),
                attempt: 2,
                actor: "lambe@operators-mac".into(),
                last_event_age: "30s".into(),
                ..Default::default()
            },
            QueueRun {
                issue: "T-2".into(),
                state: "deferred".into(),
                phase: "deferred".into(),
                machine: "operators-mac".into(),
                attempt: 1,
                actor: "lambe@operators-mac".into(),
                last_event_age: "n/a".into(),
                ..Default::default()
            },
            QueueRun {
                issue: "T-3".into(),
                state: "running".into(),
                phase: "running".into(),
                machine: "operators-mac".into(),
                stalled: true,
                workflow: "review".into(),
                attempt: 1,
                actor: "lambe@operators-mac".into(),
                last_event_age: "12m".into(),
                ..Default::default()
            },
        ],
        queue: vec![
            QueueItem {
                id: "Q-1".into(),
                title: "ready task".into(),
                ..Default::default()
            },
            QueueItem {
                id: "Q-2".into(),
                title: "blocked task".into(),
                blocked: true,
                blockers: vec!["api-9".into()],
                ..Default::default()
            },
        ],
        attention: vec![Attention {
            issue: "T-2".into(),
            reason: "gate_failed".into(),
            detail: "gh:pr rejected: merge conflict".into(),
            since: "2026-11-19T11:00:00Z".into(),
            ..Default::default()
        }],
        history: vec![
            HistoryItem {
                issue: "H-2".into(),
                title: "gate red task".into(),
                outcome: "stopped: gate red".into(),
                updated_at: "2026-11-19T12:00:00Z".into(),
            },
            HistoryItem {
                issue: "H-1".into(),
                title: "restart interrupted task".into(),
                outcome: "interrupted".into(),
                updated_at: "2026-11-19T11:00:00Z".into(),
            },
            HistoryItem {
                issue: "H-3".into(),
                outcome: "completed".into(),
                updated_at: "2026-11-19T10:00:00Z".into(),
                ..Default::default()
            },
        ],
        ..Default::default()
    };
    r.header.summary = r.summarize();
    r
}

fn rate_limit_stale(updated_at: &str, now: DateTime<Utc>) -> bool {
    match DateTime::parse_from_rfc3339(updated_at) {
        Ok(t) => {
            let t = t.with_timezone(&Utc);
            now.signed_duration_since(t) > Duration::minutes(10)
                || t.signed_duration_since(now) > Duration::minutes(2)
        }
        Err(_) => true,
    }
}

/// Demo agents at `now`. Mirrors `demo.AgentsAt`.
pub fn agents_at(now: DateTime<Utc>) -> AgentsReport {
    let ago_s = |secs: i64| rfc(now - Duration::seconds(secs));
    let mut agents = vec![
        Agent {
            id: "claude-code:41022".into(),
            harness: "claude-code".into(),
            pid: 41022,
            session_id: "demo-s1".into(),
            repo: "orchard".into(),
            branch: "feat/pear-counter".into(),
            cwd: "/work/orchard".into(),
            model: "claude-demo-1".into(),
            state: "running".into(),
            task: "Add a pear counter to the orchard report".into(),
            last_activity: ago_s(4).to_string(),
            tokens: Some(152_300),
            context_pct: Some(72.0),
            context_tokens: Some(144_000),
            context_window: Some(200_000),
            turn_tokens: vec![
                4200, 6100, 5300, 9800, 7400, 12100, 8800, 15200, 11000, 6900, 13400, 18700,
                9500, 21000, 14200, 8100, 16800, 12500,
            ],
            git: Some(AgentGit {
                added: 2,
                modified: 5,
            }),
            term: Some(TermRef {
                kind: "tmux pane".into(),
                ref_: "work:1.0".into(),
                command: "tmux switch-client -t %3".into(),
            }),
            source: "monitor".into(),
            sources: vec!["monitor".into()],
            ports: vec![AgentPort {
                port: 5173,
                pid: 41188,
                command: "node dev-server.js".into(),
            }],
            children: vec![
                AgentChild {
                    pid: 41187,
                    command: "go build ./...".into(),
                    mem_kb: Some(120_000),
                    ..Default::default()
                },
                AgentChild {
                    pid: 41188,
                    command: "node dev-server.js".into(),
                    mem_kb: Some(80_000),
                    port: 5173,
                },
            ],
            subagents: vec![
                Subagent {
                    name: "Survey the orchard".into(),
                    state: "done".into(),
                    tokens: Some(12_400),
                },
                Subagent {
                    name: "Check the harvest tests".into(),
                    state: "working".into(),
                    tokens: Some(8_200),
                },
            ],
            ..Default::default()
        },
        Agent {
            id: "codex:41310".into(),
            harness: "codex".into(),
            pid: 41310,
            session_id: "demo-s2".into(),
            repo: "mill".into(),
            branch: "main".into(),
            cwd: "/work/mill".into(),
            model: "codex-demo-1".into(),
            state: "waiting".into(),
            task: "Package the wheat module".into(),
            last_activity: ago_s(95).to_string(),
            tokens: Some(4_321),
            context_pct: Some(18.0),
            context_tokens: Some(36_000),
            context_window: Some(200_000),
            turn_tokens: vec![900, 1500, 1921],
            git: Some(AgentGit::default()),
            term: Some(TermRef {
                kind: "tmux pane".into(),
                ref_: "work:2.1".into(),
                command: "tmux switch-client -t %5".into(),
            }),
            source: "monitor".into(),
            sources: vec!["monitor".into()],
            ..Default::default()
        },
        Agent {
            id: "claude-code:41555".into(),
            harness: "claude-code".into(),
            pid: 41555,
            session_id: "demo-s3".into(),
            repo: "cellar".into(),
            branch: "fix/barrel-rename".into(),
            worktree: "cellar-barrels".into(),
            cwd: "/work/wt/cellar-barrels".into(),
            model: "claude-demo-1".into(),
            state: "idle".into(),
            task: "Rename the barrel type everywhere".into(),
            last_activity: ago_s(7 * 60).to_string(),
            source: "transcript".into(),
            sources: vec!["transcript".into()],
            ..Default::default()
        },
        Agent {
            id: "opencode:41701".into(),
            harness: "opencode".into(),
            pid: 41701,
            repo: "barn".into(),
            branch: "main".into(),
            cwd: "/work/barn".into(),
            state: "unknown".into(),
            source: "process".into(),
            sources: vec!["process".into()],
            ..Default::default()
        },
        Agent {
            id: "claude-code:demo-s4".into(),
            harness: "claude-code".into(),
            session_id: "demo-s4".into(),
            repo: "attic".into(),
            branch: "chore/deps".into(),
            cwd: "/work/attic".into(),
            model: "claude-demo-1".into(),
            state: "error".into(),
            task: "Bump the lockfile".into(),
            last_activity: ago_s(3 * 60).to_string(),
            source: "transcript".into(),
            sources: vec!["transcript".into()],
            ..Default::default()
        },
        Agent {
            id: "codex:demo-s5".into(),
            harness: "codex".into(),
            session_id: "demo-s5".into(),
            repo: "orchard".into(),
            branch: "docs".into(),
            cwd: "/work/orchard".into(),
            model: "codex-demo-1".into(),
            state: "stopped".into(),
            task: "Write the pruning guide".into(),
            last_activity: ago_s(12 * 60).to_string(),
            source: "transcript".into(),
            sources: vec!["transcript".into()],
            ..Default::default()
        },
    ];
    // SortAgents: state rank, then most recent activity, then id.
    let rank = |s: &str| match s {
        "waiting" => 0,
        "error" => 1,
        "running" => 2,
        "idle" => 3,
        "unknown" => 4,
        "stopped" => 5,
        _ => 6,
    };
    agents.sort_by(|a, b| {
        rank(&a.state)
            .cmp(&rank(&b.state))
            .then_with(|| b.last_activity.cmp(&a.last_activity))
            .then_with(|| a.id.cmp(&b.id))
    });
    let mut rate_limits = vec![
        RateLimit {
            harness: "claude-code".into(),
            five_hour_pct: Some(35.0),
            five_hour_resets_at: rfc(now + Duration::minutes(90)),
            seven_day_pct: Some(12.0),
            seven_day_resets_at: rfc(now + Duration::days(3)),
            updated_at: rfc(now - Duration::minutes(1)),
            ..Default::default()
        },
        RateLimit {
            harness: "codex".into(),
            five_hour_pct: Some(88.0),
            five_hour_resets_at: rfc(now + Duration::minutes(25)),
            seven_day_pct: Some(41.0),
            long_window_minutes: 43_200,
            updated_at: rfc(now - Duration::minutes(40)),
            ..Default::default()
        },
    ];
    for rl in &mut rate_limits {
        rl.stale = rate_limit_stale(&rl.updated_at, now);
    }
    let mut r = AgentsReport {
        header: Header {
            domain: "agents".into(),
            title: "Agents".into(),
            state: Connection::Connected,
            source: SOURCE_LIVE.into(),
            ..Default::default()
        },
        agents,
        rate_limits,
        orphan_ports: vec![AgentPort {
            port: 4000,
            pid: 40990,
            command: "node old-server.js".into(),
        }],
        token_rate: Some(310.0),
        host: Some(HostVitals {
            cpu_percent: Some(37.5),
            mem_used: Some(11 << 30),
            mem_total: Some(16 << 30),
            load: vec![2.4, 1.9, 1.6],
        }),
        ..Default::default()
    };
    r.header.summary = r.summarize();
    r
}

/// Demo agents anchored at first use.
pub fn demo_agents() -> AgentsReport {
    agents_at(anchor())
}

/// Demo history for one task at `now`. Mirrors `demo.TaskHistoryAt`.
pub fn task_history_at(
    now: DateTime<Utc>,
    id: &str,
    limit: i64,
) -> Result<TaskHistoryReport, String> {
    let snap = task_snapshot(now);
    for it in &snap.issues {
        if it.id != id {
            continue;
        }
        let mut ev = vec![TaskHistoryEvent {
            at: it.created_at,
            actor: it.assignee.clone(),
            kind: "created".into(),
            detail: it.title.clone(),
        }];
        for c in &it.comments {
            ev.push(TaskHistoryEvent {
                at: c.created_at,
                actor: c.author.clone(),
                kind: "commented".into(),
                detail: c.text.clone(),
            });
        }
        if it.status != "open" && it.status != "closed" {
            ev.push(TaskHistoryEvent {
                at: it.updated_at,
                actor: it.assignee.clone(),
                kind: "status_changed".into(),
                detail: format!("open -> {}", it.status),
            });
        }
        if let Some(closed) = it.closed_at {
            ev.push(TaskHistoryEvent {
                at: closed,
                actor: it.assignee.clone(),
                kind: "closed".into(),
                detail: it.close_reason.clone(),
            });
        }
        ev.sort_by_key(|e| std::cmp::Reverse(e.at));
        let mut rep = TaskHistoryReport {
            id: id.to_string(),
            events: ev,
            read_at: snap.read_at,
            ..Default::default()
        };
        if limit > 0 && rep.events.len() as i64 > limit {
            rep.events.truncate(limit as usize);
            rep.truncated = true;
        }
        return Ok(rep);
    }
    Err(format!("no such issue {id}"))
}

/// Demo Factory snapshot at `now`: queues + agents + tasks through
/// [`crate::factory::build_factory_snapshot`].
pub fn factory_at(now: DateTime<Utc>) -> FactorySnapshot {
    crate::factory::build_factory_snapshot(crate::factory::FactoryInput {
        queues: queues_report(),
        tasks: task_snapshot(now),
        agents: agents_at(now),
        now,
        ..Default::default()
    })
}
