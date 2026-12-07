#!/usr/bin/env python3
"""Record a serve transcript of every read method against `abacus serve --stdio --demo`.

usage: scripts/record-demo-transcript.py [path-to-abacus-binary] > Tests/AbacusKitTests/Fixtures/serve/demo-reads.golden

Runs with an empty temporary HOME/XDG and `--demo` (invented data, no tracker, hub or board is touched).
Same format as abacus's internal/serve/testdata: `-> request` / `<- response`, one per line.
"""
import json, os, shutil, subprocess, sys, tempfile

binary = sys.argv[1] if len(sys.argv) > 1 else os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "..", "bin", "abacus")
home = tempfile.mkdtemp()
env = {"PATH": "/usr/bin:/bin", "HOME": home, "XDG_CONFIG_HOME": home + "/c", "XDG_DATA_HOME": home + "/d", "XDG_STATE_HOME": home + "/s"}
p = subprocess.Popen([binary, "serve", "--stdio", "--demo"], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                     stderr=subprocess.DEVNULL, env=env, cwd="/")
reqs = [
    ("initialize", {"protocol_version": 1, "client": {"name": "record", "version": "1"}}),
    ("subscribe", {"topics": ["tasks", "workspace", "agents"]}),
    ("version", None), ("doctor", None), ("status", None), ("workspace", None), ("setup.state", None),
    ("config.show", None), ("board", None), ("leases", None), ("queues", None), ("agents", None),
    ("tasks.summary", None), ("tasks.list", {"preset": "open"}), ("tasks.tree", {"preset": "open"}),
    ("tasks.board", {"group": "status"}), ("tasks.since", None), ("tasks.show", {"id": "ac-12"}), ("tasks.graph", {"whole": True, "depth": 2}),
    ("tasks.graph", {"id": "ac-12", "depth": 2}), ("tasks.history", {"id": "ac-12"}),
    ("search", {"query": "lease"}), ("search", {"query": "lease", "domains": ["tasks"]}),
    ("plan.task.close", {"id": "ac-12"}), ("plan.task.priority", {"id": "ac-12", "priority": 1}),
    ("plan.config.set", {"key": "actor", "value": "mei"}), ("plan.setup", {"step": "actor"}), ("shutdown", None),
]
out = []
for i, (m, params) in enumerate(reqs, 1):
    r = {"id": i, "jsonrpc": "2.0", "method": m}
    if params is not None:
        r["params"] = params
    line = json.dumps(r, sort_keys=True, separators=(",", ":"))
    p.stdin.write((line + "\n").encode()); p.stdin.flush()
    ans = p.stdout.readline().decode().rstrip("\n")
    out.append("-> " + line)
    out.append("<- " + json.dumps(json.loads(ans), separators=(",", ":")))
p.stdin.close(); p.wait()
shutil.rmtree(home, ignore_errors=True)
print("\n".join(out))
