//! Report JSON as `--json` prints it: indented, with `schema_version` added
//! (and `demo: true` for demo documents), top-level keys in alphabetical
//! order. Mirrors `internal/core/reportjson.go`.

use serde::Serialize;
use serde_json::{Map, Value};

/// Serialize `v` to pretty JSON with `schema_version` (and `demo` when
/// `demo` is true) inserted at the top level, keys sorted alphabetically.
pub fn report_json<T: Serialize>(v: &T, demo: bool) -> Result<String, serde_json::Error> {
    let value = serde_json::to_value(v)?;
    let Value::Object(mut map) = value else {
        return Err(serde_json::Error::custom("report must be a JSON object"));
    };
    map.insert(
        "schema_version".to_string(),
        Value::from(crate::types::SCHEMA_VERSION),
    );
    if demo {
        map.insert("demo".to_string(), Value::Bool(true));
    }
    let mut sorted: Map<String, Value> = Map::new();
    let mut keys: Vec<String> = map.keys().cloned().collect();
    keys.sort();
    for k in keys {
        if let Some(v) = map.remove(&k) {
            sorted.insert(k, v);
        }
    }
    Ok(serde_json::to_string_pretty(&Value::Object(sorted))? + "\n")
}

use serde::de::Error as _;
