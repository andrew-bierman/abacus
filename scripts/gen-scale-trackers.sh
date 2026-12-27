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

# bd looks for a tracker upwards from where it runs, whatever HOME says. Below a real one, `bd init` refuses and
# `bd import` would write the fixture tasks into it, so nothing starts there.
refuse_below_tracker() {
  local d="$1"
  while :; do
    if [ -e "$d/.beads" ] || [ -L "$d/.beads" ]; then
      echo "refusing: $dest is inside the folder of a tracker (${d%/}/.beads), which bd would write to; choose a DEST outside it" >&2
      exit 1
    fi
    if [ -f "$d/.git" ]; then # a linked worktree: bd uses the main checkout's tracker, which is not a parent folder
      echo "refusing: $dest is in a linked git worktree ($d), where bd would use the main checkout's tracker" >&2
      exit 1
    fi
    [ "$d" = / ] && return
    d="$(dirname "$d")"
  done
}
case "$dest" in /*) ;; *) dest="$PWD/$dest" ;; esac
refuse_below_tracker "$dest" # before anything is made
mkdir -p "$dest"
dest="$(cd "$dest" && pwd -P)"
refuse_below_tracker "$dest" # the same folder without symlinks, as bd sees it
touch "$dest/.probe"
if cp -c "$dest/.probe" "$dest/.probe2" 2>/dev/null; then clone=(cp -cR); else clone=(cp -R --reflink=auto); fi
rm -f "$dest/.probe" "$dest/.probe2"
tpl="$dest/.templates"
mkdir -p "$tpl"

# template NAME TASKS: a tracker with TASKS tasks; every 7th is closed, every 5th in progress, and each task
# after the first two is blocked by an earlier one now and then.
template() {
  local name="$1" tasks="$2" d="$tpl/$1" i st dep jsonl out
  [ -e "$d/.complete" ] && return
  rm -rf "$d" # half made by a run that was stopped
  mkdir -p "$d"
  if ! out="$(cd "$d" && "$bd" init -p "$name" --non-interactive --quiet 2>&1)" || [ ! -f "$d/.beads/metadata.json" ]; then
    printf 'bd init made no tracker in %s: stopping\n%s\n' "$d" "$out" >&2
    exit 1
  fi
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
  if ! out="$(cd "$d" && "$bd" -C "$d" import "$jsonl" 2>&1)"; then
    printf 'bd import failed in %s: stopping\n%s\n' "$d" "$out" >&2
    exit 1
  fi
  rm -f "$jsonl"
  rm -rf "$d/.agents" "$d/.cursor" "$d/.claude" "$d/.codex" 2>/dev/null || true
  touch "$d/.complete"
}

template tplsmall 5
template tplmed 25
template tplbig 80
names=(tplsmall tplmed tplbig)

# place TEMPLATE DIR: DIR gets a fresh copy of the template's tracker (cp into a .beads that is there would nest it).
place() {
  mkdir -p "$2"
  rm -rf "$2/.beads"
  "${clone[@]}" "$tpl/$1/.beads" "$2/.beads"
}

RANDOM=$seed
mkdir -p "$dest/tree"
made=0
while ((made < n)); do
  depth=$((RANDOM % 3 + 1))
  path="$dest/tree/g$((RANDOM % 40))"
  for ((k = 1; k < depth; k++)); do path="$path/s$((RANDOM % 8))"; done
  p="$path/proj-$made"
  size=$((RANDOM % 3))
  place "${names[$size]}" "$p"
  made=$((made + 1))
done

# Decoys: none of these may be listed.
for decoy in node_modules/pkg vendor/lib .hidden/app target/gen; do
  place tplsmall "$dest/tree/decoy/$decoy"
done
for ((i = 0; i < n / 10; i++)); do mkdir -p "$dest/tree/plain/dir-$i/src"; done

echo "generated $n trackers (+4 decoys) under $dest/tree (seed $seed)"
