#!/usr/bin/env bash
# Generate a synthetic tree of real bd trackers for scale measurements of the all-workspaces view.
#
#   scripts/gen-scale-trackers.sh DEST N [SEED]
#
# Three template trackers (5, 25 and 80 tasks, a mix of statuses and blocking links) are built once with the
# real `bd` (init + import), then cloned N times into a seeded layout: groups nested one to three folders deep.
# Decoys that discovery must skip are added beside them (a tracker under node_modules, vendor, a hidden folder,
# and plain folders with no tracker). The clone uses copy-on-write where the filesystem has it (APFS, btrfs),
# so 1000 trackers cost little disk. Same SEED, same layout. Use an isolated HOME: bd init writes files there.
# Not part of the product or of CI; the regression test builds its own small fixtures.
set -euo pipefail

dest="${1:?usage: gen-scale-trackers.sh DEST N [SEED]}"
n="${2:?usage: gen-scale-trackers.sh DEST N [SEED]}"
seed="${3:-1}"
bd="${BD:-bd}"
command -v "$bd" >/dev/null || { echo "bd not found (set BD=/path/to/bd)" >&2; exit 2; }

mkdir -p "$dest"
touch "$dest/.probe"
if cp -c "$dest/.probe" "$dest/.probe2" 2>/dev/null; then clone=(cp -cR); else clone=(cp -R --reflink=auto); fi
rm -f "$dest/.probe" "$dest/.probe2"
dest="$(cd "$dest" && pwd)"
tpl="$dest/.templates"
mkdir -p "$tpl"

# template NAME TASKS: a tracker with TASKS tasks; every 7th is closed, every 5th in progress, and each task
# after the first two is blocked by an earlier one now and then.
template() {
  local name="$1" tasks="$2" d="$tpl/$1" i st dep jsonl
  [ -d "$d/.beads" ] && return
  mkdir -p "$d"
  (cd "$d" && "$bd" init -p "$name" --non-interactive --quiet >/dev/null 2>&1)
  jsonl="$d/seed.jsonl"
  : >"$jsonl"
  for ((i = 1; i <= tasks; i++)); do
    st=open
    ((i % 7 == 0)) && st=closed
    ((i % 5 == 0)) && st=in_progress
    dep='[]'
    if ((i > 2 && i % 3 == 0)); then
      dep="[{\"issue_id\":\"$name-$i\",\"depends_on_id\":\"$name-$((i - 2))\",\"type\":\"blocks\"}]"
    fi
    printf '{"id":"%s-%d","title":"Task %d of %s","status":"%s","priority":%d,"issue_type":"task","dependencies":%s}\n' \
      "$name" "$i" "$i" "$name" "$st" $((i % 5)) "$dep" >>"$jsonl"
  done
  (cd "$d" && "$bd" import "$jsonl" >/dev/null 2>&1)
  rm -f "$jsonl"
  rm -rf "$d/.agents" "$d/.cursor" "$d/.claude" "$d/.codex" 2>/dev/null || true
}

template tplsmall 5
template tplmed 25
template tplbig 80
names=(tplsmall tplmed tplbig)

RANDOM=$seed
mkdir -p "$dest/tree"
made=0
while ((made < n)); do
  depth=$((RANDOM % 3 + 1))
  path="$dest/tree/g$((RANDOM % 40))"
  for ((k = 1; k < depth; k++)); do path="$path/s$((RANDOM % 8))"; done
  p="$path/proj-$made"
  mkdir -p "$p"
  "${clone[@]}" "$tpl/${names[$((RANDOM % 3))]}/.beads" "$p/.beads"
  made=$((made + 1))
done

# Decoys: none of these may be listed.
for decoy in node_modules/pkg vendor/lib .hidden/app target/gen; do
  mkdir -p "$dest/tree/decoy/$decoy"
  "${clone[@]}" "$tpl/tplsmall/.beads" "$dest/tree/decoy/$decoy/.beads"
done
for ((i = 0; i < n / 10; i++)); do mkdir -p "$dest/tree/plain/dir-$i/src"; done

echo "generated $n trackers (+4 decoys) under $dest/tree (seed $seed)"
