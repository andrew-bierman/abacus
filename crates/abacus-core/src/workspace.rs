//! Workspace placements: where a fleet item lives as a terminal session.
//!
//! Mirrors the typed part of Go's `internal/core/workspace.go` and
//! `workspace_match.go`, plus the demo provider from `internal/demo/workspace.go`.

use serde::{Deserialize, Serialize};

#[derive(Debug, Clone, PartialEq, Eq, Hash, Serialize, Deserialize, Default)]
pub struct WorkspaceItem {
    pub kind: String,
    pub id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub host: String,
}

impl WorkspaceItem {
    pub fn new(kind: &str, id: &str) -> Self {
        WorkspaceItem {
            kind: kind.into(),
            id: id.into(),
            host: String::new(),
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct Placement {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub id: String,
    pub item: WorkspaceItem,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub host: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub session: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub tab: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub label: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub r#match: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct Ambiguity {
    pub item: WorkspaceItem,
    #[serde(default)]
    pub candidates: Vec<Placement>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, Default)]
pub struct WorkspaceReport {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub state: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub reason: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub how_to_connect: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub placements: Vec<Placement>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub ambiguous: Vec<Ambiguity>,
}

impl WorkspaceReport {
    pub fn for_item(&self, item: &WorkspaceItem) -> (Option<&Placement>, &[Placement]) {
        if let Some(p) = self.placements.iter().find(|p| &p.item == item) {
            return (Some(p), &[]);
        }
        for a in &self.ambiguous {
            if &a.item == item {
                return (None, &a.candidates);
            }
        }
        (None, &[])
    }
}

fn is_id_char(c: char) -> bool {
    c.is_alphanumeric() || c == '-' || c == '_'
}

/// How `label` names `id`, mirroring Go's `MatchSessionLabel`: exact against
/// the default conventions, then the id as a whole word.
pub fn match_session_label(label: &str, id: &str) -> Option<&'static str> {
    let want = id.trim().to_lowercase();
    if want.chars().count() < 2 {
        return None;
    }
    let l = label.trim().to_lowercase();
    for exact in [
        want.clone(),
        format!("lambe · {want}"),
        format!("lambe: {want}"),
        format!("lambe - {want}"),
    ] {
        if l == exact {
            return Some("exact");
        }
    }
    let bytes = l.as_bytes();
    let mut from = 0;
    while let Some(pos) = l[from..].find(&want) {
        let i = from + pos;
        let end = i + want.len();
        let before = l[..i].chars().next_back().is_none_or(|c| !is_id_char(c));
        let after = l[end..].chars().next().is_none_or(|c| {
            if is_id_char(c) {
                return false;
            }
            if c == '.' {
                return !l[end + c.len_utf8()..].chars().next().is_some_and(|n| n.is_alphanumeric());
            }
            true
        });
        if before && after {
            return Some("label");
        }
        let mut next = i + 1;
        while next < bytes.len() && !l.is_char_boundary(next) {
            next += 1;
        }
        from = next;
    }
    None
}

const DEMO_SESSIONS: &[(&str, &str)] = &[
    ("demo:s1", "Lambe · T-1"),
    ("demo:s3", "review T-3 notes"),
    ("demo:s4", "Lambe · dm-zoj"),
    ("demo:s5", "dm-00h"),
    ("demo:s6", "Lambe · dm-1k2"),
    ("demo:s7", "retry dm-1k2"),
    ("demo:s8", "Lambe · ac-09"),
];

pub fn placement_id(it: &WorkspaceItem, host: &str, session: &str) -> String {
    format!("{}:{}:{}:{}", it.kind, it.id, host, session)
}

/// Demo workspace provider: places the demo items it knows, by the same
/// label matcher the real adapter uses. Mirrors `demo.NewWorkspace().Workspace`.
pub fn demo_workspace(items: &[WorkspaceItem]) -> WorkspaceReport {
    let mut rep = WorkspaceReport {
        state: "connected".into(),
        ..Default::default()
    };
    for it in items {
        let mut cands = Vec::new();
        for (sid, label) in DEMO_SESSIONS {
            if let Some(m) = match_session_label(label, &it.id) {
                cands.push(Placement {
                    id: placement_id(it, &it.host, sid),
                    item: it.clone(),
                    host: it.host.clone(),
                    session: (*sid).into(),
                    label: (*label).into(),
                    r#match: m.into(),
                    ..Default::default()
                });
            }
        }
        match cands.len() {
            0 => {}
            1 => rep.placements.push(cands.remove(0)),
            _ => rep.ambiguous.push(Ambiguity {
                item: it.clone(),
                candidates: cands,
            }),
        }
    }
    rep
}
