//! Factory snapshot builder. Pure function over Queues + Agents + Tasks
//! snapshots. Mirrors `internal/core/factory.go` `BuildFactorySnapshot`.

use std::collections::{BTreeMap, HashMap, HashSet};

use chrono::{DateTime, Duration, Utc};

use crate::snapshot::TaskSnapshot;
use crate::types::*;

#[derive(Debug, Clone, Default)]
pub struct FactoryInput {
    pub queues: QueuesReport,
    pub tasks: TaskSnapshot,
    pub agents: AgentsReport,
    pub now: DateTime<Utc>,
    pub run_age: HashMap<String, String>,
    pub run_actor: HashMap<String, String>,
    pub attention_since: HashMap<String, String>,
    pub queue_blockers: HashMap<String, Vec<String>>,
    pub host_spend: HashMap<String, String>,
}

pub fn sanitize(s: &str) -> String {
    s.chars()
        .map(|c| match c {
            '\t' | '\n' | '\r' => ' ',
            c if c.is_control() => '\u{0}',
            c => c,
        })
        .filter(|c| *c != '\u{0}')
        .collect()
}

fn clean(s: &str) -> String {
    sanitize(s).trim().to_string()
}

fn factory_host(raw: &str) -> String {
    clean(raw)
}

fn clean_origin(o: &Origin) -> Origin {
    Origin {
        instance: factory_host(&o.instance),
        ssh_host: factory_host(&o.ssh_host),
        read_only: factory_host(&o.read_only),
    }
}

fn item_host(machine: &str, o: &Origin) -> String {
    let h = factory_host(machine);
    if !h.is_empty() {
        return h;
    }
    factory_host(&o.ssh_host)
}

fn attention_host(a: &Attention, run_host: &str) -> String {
    for h in [&a.machine, run_host, &a.origin.ssh_host] {
        let h = factory_host(h);
        if !h.is_empty() {
            return h;
        }
    }
    String::new()
}

fn pct_over(p: Option<f64>, threshold: f64) -> bool {
    p.is_some_and(|v| v.is_finite() && v >= threshold)
}

fn window_label(minutes: i64, def: &str) -> String {
    if minutes <= 0 {
        return def.to_string();
    }
    if minutes % (24 * 60) == 0 {
        format!("{}d", minutes / (24 * 60))
    } else if minutes % 60 == 0 {
        format!("{}h", minutes / 60)
    } else {
        format!("{minutes}m")
    }
}

fn format_quota_summary(rl: &RateLimit) -> String {
    let mut parts = Vec::new();
    if let Some(v) = rl.five_hour_pct
        && v.is_finite()
    {
            parts.push(format!(
                "{} {:.0}%",
                window_label(rl.short_window_minutes, "5h"),
                v
            ));
    }
    if let Some(v) = rl.seven_day_pct
        && v.is_finite()
    {
            parts.push(format!(
                "{} {:.0}%",
                window_label(rl.long_window_minutes, "7d"),
                v
            ));
    }
    parts.join(" ")
}

fn format_agent_age(raw: &str, now: DateTime<Utc>) -> String {
    if raw.is_empty() {
        return String::new();
    }
    let Ok(t) = DateTime::parse_from_rfc3339(raw) else {
        return String::new();
    };
    let mut d = now - t.with_timezone(&Utc);
    if d < Duration::zero() {
        d = Duration::zero();
    }
    if d < Duration::minutes(1) {
        format!("{}s", d.num_seconds())
    } else if d < Duration::hours(1) {
        format!("{}m", d.num_minutes())
    } else if d < Duration::days(1) {
        format!("{}h", d.num_hours())
    } else {
        format!("{}d", d.num_days())
    }
}

fn attention_priority(kind: &str) -> i64 {
    match kind {
        "needs-input" => 0,
        "stalled" => 1,
        "failed" => 2,
        "blocked" => 3,
        "quota" => 4,
        _ => 5,
    }
}

fn lane_kind_order(kind: &str) -> i64 {
    match kind {
        "run" => 0,
        "agent" => 1,
        _ => 2,
    }
}

fn pr_phase(phase: &str) -> bool {
    for w in phase
        .to_lowercase()
        .split(|c: char| !c.is_alphanumeric())
        .filter(|w| !w.is_empty())
    {
        if let Some(rest) = w.strip_prefix("pr")
            && (rest == "s" || rest.chars().all(|c| c.is_ascii_digit()))
        {
            return true;
        }
        if w.contains("merge") || (w.contains("review") && !w.contains("preview")) {
            return true;
        }
    }
    false
}

fn run_transition(r: &QueueRun) -> (&'static str, &'static str) {
    if r.stalled {
        return ("In progress", "Stalled");
    }
    match r.state.as_str() {
        "failed" => ("In progress", "Failed"),
        "settled" | "canceled" => {
            let (to, _) = history_outcome_stage(&r.state);
            ("In progress", to)
        }
        _ if pr_phase(&r.phase) => ("In progress", "PR"),
        "pending" => ("Backlog", "Queued"),
        _ => ("Backlog", "In progress"),
    }
}

fn history_outcome_stage(outcome: &str) -> (&'static str, Tone) {
    match outcome.trim().to_lowercase().as_str() {
        "completed" | "merged" | "settled" | "done" | "ok" => ("Merged/Done", Tone::Ok),
        "failed" | "error" => ("Failed", Tone::Fail),
        "canceled" | "cancelled" => ("Canceled", Tone::Muted),
        _ => ("Done", Tone::Muted),
    }
}

fn agent_tone(state: &str) -> Tone {
    match state {
        "running" => Tone::Ok,
        "waiting" => Tone::Warn,
        "error" => Tone::Fail,
        _ => Tone::Muted,
    }
}

fn run_state_tone(state: &str) -> Tone {
    match state {
        "running" => Tone::Ok,
        "failed" => Tone::Fail,
        "deferred" => Tone::Warn,
        _ => Tone::Muted,
    }
}

pub fn build_factory_snapshot(in_: FactoryInput) -> FactorySnapshot {
    let mut snap = FactorySnapshot::default();
    if in_.now != DateTime::UNIX_EPOCH && in_.now.timestamp_nanos_opt().is_some() {
        // Go stamps only when Now is non-zero; callers pass a real time.
        snap.collected_at = in_.now.to_rfc3339_opts(chrono::SecondsFormat::Secs, true);
    }

    // Quota summaries + quota attention.
    let mut host_quota: HashMap<String, String> = HashMap::new();
    let mut seen_attn: HashSet<(String, String, String, String)> = HashSet::new();
    let add_agent_attn = |snap: &mut FactorySnapshot,
                              seen: &mut HashSet<(String, String, String, String)>,
                              it: FactoryAttentionItem,
                              agent: &str| {
        let key = (
            it.kind.clone(),
            it.id.to_lowercase(),
            it.origin.instance.clone(),
            agent.to_string(),
        );
        if seen.insert(key) {
            snap.attention.push(it);
        }
    };
    for rl in &in_.agents.rate_limits {
        let host = factory_host(&rl.source_host);
        if !host.is_empty() {
            let s = format_quota_summary(rl);
            if !s.is_empty() {
                match host_quota.get(&host) {
                    Some(prev) if prev.len() >= s.len() => {}
                    _ => {
                        host_quota.insert(host.clone(), s);
                    }
                }
            }
        }
        if rl.stale {
            continue;
        }
        if pct_over(rl.five_hour_pct, 95.0) || pct_over(rl.seven_day_pct, 95.0) {
            let mut id = clean(&rl.harness);
            let acct = clean(&rl.account);
            if !acct.is_empty() {
                id = format!("{id}/{acct}");
            }
            add_agent_attn(
                &mut snap,
                &mut seen_attn,
                FactoryAttentionItem {
                    kind: "quota".into(),
                    id,
                    host,
                    reason: "quota 95%+".into(),
                    detail: format_quota_summary(rl),
                    since: clean(&rl.updated_at),
                    tone: Tone::Warn,
                    ..Default::default()
                },
                "",
            );
        }
    }

    let mut run_host_by_issue: HashMap<String, String> = HashMap::new();
    for r in &in_.queues.runs {
        let h = item_host(&r.machine, &r.origin);
        if !h.is_empty() {
            run_host_by_issue.insert(clean(&r.issue), h);
        }
    }

    for nh in &in_.queues.attention {
        let mut reason = clean(&nh.reason);
        if reason.is_empty() {
            reason = "needs input".into();
        }
        add_agent_attn(
            &mut snap,
            &mut seen_attn,
            FactoryAttentionItem {
                kind: "needs-input".into(),
                id: clean(&nh.issue),
                host: attention_host(nh, run_host_by_issue.get(&clean(&nh.issue)).map(String::as_str).unwrap_or("")),
                origin: clean_origin(&nh.origin),
                reason,
                detail: clean(&nh.detail),
                since: in_.attention_since.get(&nh.issue).map(|s| clean(s)).unwrap_or_default(),
                tone: Tone::Fail,
            },
            "",
        );
    }

    for r in &in_.queues.runs {
        if r.stalled {
            add_agent_attn(
                &mut snap,
                &mut seen_attn,
                FactoryAttentionItem {
                    kind: "stalled".into(),
                    origin: clean_origin(&r.origin),
                    id: clean(&r.issue),
                    host: item_host(&r.machine, &r.origin),
                    reason: "stalled".into(),
                    detail: clean(&r.phase),
                    since: in_.run_age.get(&r.issue).map(|s| clean(s)).unwrap_or_default(),
                    tone: Tone::Fail,
                },
                "",
            );
        } else if r.state == "failed" {
            add_agent_attn(
                &mut snap,
                &mut seen_attn,
                FactoryAttentionItem {
                    kind: "failed".into(),
                    origin: clean_origin(&r.origin),
                    id: clean(&r.issue),
                    host: item_host(&r.machine, &r.origin),
                    reason: "failed".into(),
                    detail: clean(&r.phase),
                    since: in_.run_age.get(&r.issue).map(|s| clean(s)).unwrap_or_default(),
                    tone: Tone::Fail,
                },
                "",
            );
        }
    }

    for q in &in_.queues.queue {
        if !q.blocked {
            continue;
        }
        let mut detail = clean(&q.title);
        if let Some(bs) = in_.queue_blockers.get(&q.id)
            && !bs.is_empty()
        {
                let cleaned: Vec<String> = bs.iter().map(|b| clean(b)).filter(|s| !s.is_empty()).collect();
                if !cleaned.is_empty() {
                    detail = format!("blocked by {}", cleaned.join(", "));
                }
        }
        add_agent_attn(
            &mut snap,
            &mut seen_attn,
            FactoryAttentionItem {
                kind: "blocked".into(),
                id: clean(&q.id),
                host: item_host(&q.machine, &q.origin),
                origin: clean_origin(&q.origin),
                reason: "blocked".into(),
                detail,
                tone: Tone::Warn,
                ..Default::default()
            },
            "",
        );
    }

    for a in &in_.agents.agents {
        if a.state == "waiting" || a.state == "error" {
            let mut id = clean(&a.repo);
            if id.is_empty() {
                id = clean(&a.id);
            }
            let (kind, reason, tone) = if a.state == "error" {
                ("failed", "agent error", Tone::Fail)
            } else {
                ("needs-input", "waiting for input", Tone::Warn)
            };
            add_agent_attn(
                &mut snap,
                &mut seen_attn,
                FactoryAttentionItem {
                    kind: kind.into(),
                    id,
                    host: "local".into(),
                    reason: reason.into(),
                    detail: clean(&a.task),
                    tone,
                    ..Default::default()
                },
                &a.id,
            );
        }
    }

    for t in &in_.tasks.issues {
        if t.status.trim().to_lowercase() != "blocked" {
            continue;
        }
        let mut host = factory_host(&t.workspace);
        if host.is_empty() {
            host = "local".into();
        }
        add_agent_attn(
            &mut snap,
            &mut seen_attn,
            FactoryAttentionItem {
                kind: "blocked".into(),
                id: clean(&t.id),
                host,
                reason: "blocked".into(),
                detail: clean(&t.title),
                tone: Tone::Warn,
                ..Default::default()
            },
            "",
        );
    }

    let mut offline_set: HashSet<String> = HashSet::new();
    let mut offline_raw: Vec<&str> = in_.tasks.unread.iter().map(String::as_str).collect();
    offline_raw.extend(in_.queues.offline_hosts.iter().map(String::as_str));
    for raw in offline_raw {
        let host = factory_host(raw);
        if host.is_empty() || !offline_set.insert(host.clone()) {
            continue;
        }
        snap.offline_hosts.push(host.clone());
        add_agent_attn(
            &mut snap,
            &mut seen_attn,
            FactoryAttentionItem {
                kind: "unreachable".into(),
                id: host.clone(),
                host,
                reason: "host unreachable".into(),
                detail: "probe poll failed".into(),
                tone: Tone::Fail,
                ..Default::default()
            },
            "",
        );
    }
    snap.offline_hosts.sort();

    snap.attention.sort_by(|a, b| {
        attention_priority(&a.kind)
            .cmp(&attention_priority(&b.kind))
            .then_with(|| a.id.cmp(&b.id))
    });

    // Host lanes.
    let mut host_spend: HashMap<String, String> = HashMap::new();
    for (raw_host, raw_val) in &in_.host_spend {
        let h = factory_host(raw_host);
        let val = clean(raw_val);
        if !h.is_empty() && !val.is_empty() {
            host_spend.insert(h, val);
        }
    }
    let mut lane_map: BTreeMap<String, FactoryHostLane> = BTreeMap::new();
    fn get_lane<'a>(
        lane_map: &'a mut BTreeMap<String, FactoryHostLane>,
        host_quota: &HashMap<String, String>,
        host_spend: &HashMap<String, String>,
        host: &str,
    ) -> &'a mut FactoryHostLane {
        let mut key = factory_host(host);
        if key.is_empty() {
            key = "local".into();
        }
        let quota = host_quota.get(&key).cloned().unwrap_or_default();
        let spend = host_spend.get(&key).cloned().unwrap_or_default();
        lane_map.entry(key.clone()).or_insert_with(|| FactoryHostLane {
            host: key.clone(),
            quota_summary: quota,
            spend_summary: spend,
            items: Vec::new(),
            ..Default::default()
        });
        lane_map.get_mut(&key).unwrap()
    }

    let mut used_keys: HashMap<String, i64> = HashMap::new();
    for r in &in_.queues.runs {
        let id = clean(&r.issue);
        let host = item_host(&r.machine, &r.origin);
        let lane = get_lane(&mut lane_map, &host_quota, &host_spend, &host);
        let mut step = clean(&r.phase);
        if step.is_empty() {
            step = clean(&r.workflow);
        }
        let state_label = if r.state.is_empty() {
            "unknown".to_string()
        } else {
            r.state.clone()
        };
        let mut tone = run_state_tone(&r.state);
        if r.stalled {
            tone = Tone::Fail;
            lane.stalled_count += 1;
        } else if r.state == "failed" || r.state == "deferred" {
            lane.blocked_count += 1;
        } else if r.state != "settled" && r.state != "canceled" {
            lane.active_count += 1;
        }
        let mut item = FactoryLaneItem {
            key: format!("run:{}:{id}", lane.host),
            kind: "run".into(),
            id,
            host: lane.host.clone(),
            step,
            state: state_label,
            workflow: clean(&r.workflow),
            actor: in_.run_actor.get(&r.issue).map(|s| clean(s)).unwrap_or_default(),
            duration: in_.run_age.get(&r.issue).map(|s| clean(s)).unwrap_or_default(),
            stalled: r.stalled,
            tone,
            origin: clean_origin(&r.origin),
            ..Default::default()
        };
        if used_keys.get(&item.key).is_some_and(|&n| n > 0) && !item.origin.instance.is_empty() {
            item.key = format!("{}:{}", item.key, item.origin.instance);
        }
        let n = used_keys.entry(item.key.clone()).or_insert(0);
        *n += 1;
        if *n > 1 {
            item.key = format!("{}#{n}", item.key);
        }
        lane.items.push(item);
        snap.total_runs += 1;
    }

    for a in &in_.agents.agents {
        if a.state == "stopped" {
            continue;
        }
        let lane = get_lane(&mut lane_map, &host_quota, &host_spend, "local");
        let mut id = clean(&a.repo);
        if id.is_empty() {
            id = clean(&a.id);
        }
        let mut step = clean(&a.branch);
        if step.is_empty() {
            step = clean(&a.model);
        }
        let tone = agent_tone(&a.state);
        if a.state == "waiting" || a.state == "error" {
            lane.blocked_count += 1;
        } else {
            lane.active_count += 1;
        }
        lane.items.push(FactoryLaneItem {
            key: format!("agent:local:{}", clean(&a.id)),
            kind: "agent".into(),
            id,
            title: clean(&a.task),
            host: lane.host.clone(),
            step,
            state: a.state.clone(),
            actor: clean(&a.harness),
            duration: format_agent_age(&a.last_activity, in_.now),
            tone,
            detail: clean(&a.cwd),
            ..Default::default()
        });
        snap.total_agents += 1;
    }

    for t in &in_.tasks.issues {
        let st = t.status.trim().to_lowercase();
        if st != "in_progress" && st != "blocked" {
            continue;
        }
        let lane = get_lane(&mut lane_map, &host_quota, &host_spend, &t.workspace);
        let id = clean(&t.id);
        let title = clean(&t.title);
        let tone = if st == "blocked" {
            lane.blocked_count += 1;
            Tone::Warn
        } else {
            lane.active_count += 1;
            Tone::Info
        };
        lane.items.push(FactoryLaneItem {
            key: format!("task:{}:{id}", lane.host),
            kind: "task".into(),
            id,
            title: title.clone(),
            host: lane.host.clone(),
            state: st,
            actor: clean(&t.assignee),
            tone,
            detail: title,
            ..Default::default()
        });
        snap.total_runs += 1;
    }

    for host in &offline_set {
        if let Some(lane) = lane_map.get_mut(host) {
            lane.offline = true;
        }
    }

    let mut lanes: Vec<FactoryHostLane> = lane_map.into_values().collect();
    for lane in &mut lanes {
        lane.items.sort_by(|a, b| {
            b.stalled
                .cmp(&a.stalled)
                .then_with(|| lane_kind_order(&a.kind).cmp(&lane_kind_order(&b.kind)))
                .then_with(|| a.id.cmp(&b.id))
        });
    }
    lanes.sort_by(|a, b| {
        b.stalled_count
            .cmp(&a.stalled_count)
            .then_with(|| b.blocked_count.cmp(&a.blocked_count))
            .then_with(|| b.active_count.cmp(&a.active_count))
            .then_with(|| a.host.cmp(&b.host))
    });
    snap.lanes = lanes;

    // Events.
    for nh in &in_.queues.attention {
        snap.events.push(FactoryEvent {
            id: clean(&nh.issue),
            from_stage: "In progress".into(),
            to_stage: "Needs input".into(),
            host: attention_host(nh, run_host_by_issue.get(&clean(&nh.issue)).map(String::as_str).unwrap_or("")),
            origin: clean_origin(&nh.origin),
            detail: clean(&nh.reason),
            at: in_.attention_since.get(&nh.issue).map(|s| clean(s)).unwrap_or_default(),
            tone: Tone::Fail,
            ..Default::default()
        });
    }
    for r in &in_.queues.runs {
        let (from, to) = run_transition(r);
        let mut tone = run_state_tone(&r.state);
        if r.stalled {
            tone = Tone::Fail;
        }
        snap.events.push(FactoryEvent {
            id: clean(&r.issue),
            from_stage: from.into(),
            to_stage: to.into(),
            host: item_host(&r.machine, &r.origin),
            origin: clean_origin(&r.origin),
            detail: clean(&r.phase),
            at: in_.run_age.get(&r.issue).map(|s| clean(s)).unwrap_or_default(),
            tone,
            ..Default::default()
        });
    }
    for h in &in_.queues.history {
        let (to, tone) = history_outcome_stage(&h.outcome);
        snap.events.push(FactoryEvent {
            id: clean(&h.issue),
            title: clean(&h.title),
            from_stage: "PR".into(),
            to_stage: to.into(),
            detail: clean(&h.outcome),
            at: clean(&h.updated_at),
            tone,
            ..Default::default()
        });
    }
    for q in &in_.queues.queue {
        let (to, tone) = if q.blocked {
            ("Blocked", Tone::Warn)
        } else {
            ("Queued", Tone::Info)
        };
        snap.events.push(FactoryEvent {
            id: clean(&q.id),
            title: clean(&q.title),
            from_stage: "Backlog".into(),
            to_stage: to.into(),
            host: item_host(&q.machine, &q.origin),
            origin: clean_origin(&q.origin),
            tone,
            ..Default::default()
        });
    }
    for t in &in_.tasks.issues {
        let mut host = factory_host(&t.workspace);
        if host.is_empty() {
            host = "local".into();
        }
        let (from, to, tone) = match t.status.trim().to_lowercase().as_str() {
            "blocked" => ("Backlog", "Blocked", Tone::Warn),
            "in_progress" => ("Backlog", "In progress", Tone::Info),
            "closed" | "done" => ("PR", "Merged/Done", Tone::Ok),
            _ => ("Backlog", "Queued", Tone::Info),
        };
        snap.events.push(FactoryEvent {
            id: clean(&t.id),
            title: clean(&t.title),
            from_stage: from.into(),
            to_stage: to.into(),
            host,
            tone,
            ..Default::default()
        });
    }

    snap.needs_you_count = snap.attention.len() as i64;
    snap.host_count = snap.lanes.len() as i64;
    snap
}
