#!/usr/bin/env bash
# Manual check (not part of CI): click every sidebar row of a running Abacus build with cua-driver and assert the
# window title (the selected section) changes. Needs Accessibility for cua-driver; runs against a throwaway instance:
#
#   open -n -g /path/to/Abacus.app --args --demo --window-size=1240x800 --section=tasks
#   scripts/mac-sidebar-click-check.sh PID
#
# Rows are clicked by the pixel position of their label in the window screenshot (AX rows have no press action).
set -euo pipefail
pid="${1:?usage: $0 PID}"
command -v cua-driver >/dev/null || { echo "cua-driver is not installed" >&2; exit 2; }
wid=$(cua-driver call list_windows "{\"pid\":$pid}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["windows"][0]["window_id"])')
script=$(cat <<JS
const pid = $pid, wid = $wid;
const app = await cua.getApp({pid, windowId: wid});
const rows = {Kanban:[69,124],Graph:[65,155],History:[68,186],Insights:[69,217],Search:[67,248],Board:[63,314],Agents:[67,346],Leases:[67,379],Queues:[69,411],Settings:[71,478],Tasks:[62,93]};
const title = async () => { const lw = await cua.listWindows({pid}); return (lw.windows ?? lw).find(w => w.window_id === wid)?.title; };
const bad = [];
for (const [name, xy] of Object.entries(rows)) {
  await app.getState({max_elements: 3});
  await app.click(xy);
  await cua.sleep(900);
  const got = await title();
  if (got !== name) bad.push(name + " -> " + got);
}
return bad;
JS
)
out=$(cua-driver call run_script "$(python3 -c 'import json,sys; print(json.dumps({"script": sys.argv[1], "session": "sidebar-check", "timeout_ms": 90000}))' "$script")")
python3 -c 'import json,sys; d=json.loads(sys.argv[1]); bad=d.get("value"); print("sidebar rows that did not select:", bad); sys.exit(1 if bad or not d.get("ok") else 0)' "$out"
