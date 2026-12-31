#!/bin/sh
# Fake-gh test for scripts/gh-tracker. No network, no real issues.
set -eu
unset CDPATH
ROOT=$(cd -- "$(dirname -- "$0")/.." && pwd)
TMP=${TMPDIR:-"$HOME/.cache/abacus-addons/tmp"}/gh-tracker-test
rm -rf "$TMP"; mkdir -p "$TMP/bin"
cat > "$TMP/bin/gh" <<'FAKE'
#!/bin/sh
# State: $FAKE_GH_STATE holds JSON array of issues.
STATE=${FAKE_GH_STATE:?}
if [ "$1" = "issue" ] && [ "$2" = "list" ]; then
  # Respect --limit so truncation is observable.
  python3 -c "import json,sys; d=json.load(open(sys.argv[1])); lim=100
for i,a in enumerate(sys.argv[2:]):
    if a=='--limit': lim=int(sys.argv[2+i+1])
print(json.dumps(d[:lim]))" "$STATE" "$@"; exit 0
fi
if [ "$1" = "issue" ] && [ "$2" = "view" ]; then
  python3 -c "import json,sys; d=json.load(open(sys.argv[1])); n=int(sys.argv[2])
for i in d:
    if int(i['number'])==n: print(json.dumps({'labels': i.get('labels',[])})); break
else: print(json.dumps({'labels': []}))" "$STATE" "$3"; exit 0
fi
if [ "$1" = "issue" ] && [ "$2" = "create" ]; then
  n=$(python3 -c "import json,sys; print(len(json.load(open(sys.argv[1])))+1)" "$STATE")
  printf '{"number":%s,"title":"%s","state":"OPEN","labels":[],"updatedAt":"2026-01-01T00:00:00Z","body":""}' "$n" "$5" > "$TMPDIR/created.json"
  cat "$TMPDIR/created.json"; exit 0
fi
echo "fake gh: $*" >> "$FAKE_GH_LOG"
exit 0
FAKE
chmod +x "$TMP/bin/gh"
export PATH="$TMP/bin:$PATH" FAKE_GH_STATE="$TMP/state.json" FAKE_GH_LOG="$TMP/log" TMPDIR="$TMP"
printf '[{"number":1,"title":"First","state":"OPEN","labels":[],"updatedAt":"2026-01-01T00:00:00Z","body":""},{"number":2,"title":"Claimed","state":"OPEN","labels":[{"name":"abacus-claim:alice"}],"updatedAt":"2026-01-01T00:00:00Z","body":""}]' > "$FAKE_GH_STATE"
echo '{"version":1,"method":"dispatchable","actor":"t","params":{"query":{}}}' | "$ROOT/scripts/gh-tracker" | grep -q '"ID": "1"'
# Claimed issues report in_progress with their assignee.
echo '{"version":1,"method":"dispatchable","actor":"t","params":{"query":{"IDs":["2"]}}}' | "$ROOT/scripts/gh-tracker" | grep -q '"Status": "in_progress"'
echo '{"version":1,"method":"dispatchable","actor":"t","params":{"query":{"IDs":["2"]}}}' | "$ROOT/scripts/gh-tracker" | grep -q '"Assignee": "alice"'
echo '{"version":1,"method":"capabilities","actor":"t","params":{}}' | "$ROOT/scripts/gh-tracker" | grep -q '"atomic_claim": false'
echo '{"version":1,"method":"claim","actor":"t","params":{"id":"1"}}' | "$ROOT/scripts/gh-tracker" | grep -q 'in_progress'
grep -q 'abacus-claim:t' "$FAKE_GH_LOG"
# Heartbeat checks the claim label: alice holds issue 2, bob does not.
echo '{"version":1,"method":"heartbeat","actor":"alice","params":{"id":"2"}}' | "$ROOT/scripts/gh-tracker" | grep -q '"result"'
echo '{"version":1,"method":"heartbeat","actor":"bob","params":{"id":"2"}}' | "$ROOT/scripts/gh-tracker" | grep -q 'not_owner'
# Wrong protocol version is rejected.
echo '{"version":2,"method":"capabilities","actor":"t","params":{}}' | "$ROOT/scripts/gh-tracker" | grep -q 'unsupported'
# Truncation at 100 warns on stderr and still returns 100 rows.
python3 -c "import json; print(json.dumps([{'number':i,'title':'T%d'%i,'state':'OPEN','labels':[],'updatedAt':'2026-01-01T00:00:00Z','body':''} for i in range(1,102)]))" > "$FAKE_GH_STATE"
echo '{"version":1,"method":"dispatchable","actor":"t","params":{"query":{}}}' | "$ROOT/scripts/gh-tracker" 2> "$TMP/warn" | grep -q '"ID": "100"'
grep -q 'truncated at 100' "$TMP/warn"
echo "gh-tracker: fake-gh tests passed"
