#!/bin/sh
# Fake-gh test for scripts/gh-tracker. No network, no real issues.
set -eu
unset CDPATH
ROOT=$(cd -- "$(dirname -- "$0")/.." && pwd)
TMP=${TMPDIR:-"$HOME/.cache/abacus-addons/tmp"}/gh-tracker-test
rm -rf "$TMP"; mkdir -p "$TMP/bin"
cat > "$TMP/bin/gh" <<'FAKE'
#!/bin/sh
# State: $FAKE_GH_STATE holds JSON array of issues; appends on create.
STATE=${FAKE_GH_STATE:?}
if [ "$1" = "issue" ] && [ "$2" = "list" ]; then
  cat "$STATE"; exit 0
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
printf '[{"number":1,"title":"First","state":"OPEN","labels":[],"updatedAt":"2026-01-01T00:00:00Z","body":""}]' > "$FAKE_GH_STATE"
echo '{"version":1,"method":"dispatchable","actor":"t","params":{"query":{}}}' | "$ROOT/scripts/gh-tracker" | grep -q '"ID": "1"'
echo '{"version":1,"method":"capabilities","actor":"t","params":{}}' | "$ROOT/scripts/gh-tracker" | grep -q '"atomic_claim": false'
echo '{"version":1,"method":"claim","actor":"t","params":{"id":"1"}}' | "$ROOT/scripts/gh-tracker" | grep -q 'in_progress'
grep -q 'abacus-claim:t' "$FAKE_GH_LOG"
echo "gh-tracker: fake-gh tests passed"
