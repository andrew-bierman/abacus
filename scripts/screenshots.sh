#!/usr/bin/env bash
# Regenerate the README screenshots in docs/images/ with termshot.
#
#   scripts/screenshots.sh            (or: make screenshots)
#
# Everything runs on the built-in demo data (--demo), in a throwaway HOME and XDG_*, so no real
# path, user, host or tracker can appear. The terminal is a detached tmux session on its own tmux
# socket, a fixed size and a fixed truecolor theme; each frame is captured with ANSI and rendered
# by termshot. Needs termshot (https://github.com/homeport/termshot) and tmux.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
out="$root/docs/images"
cols=110 rows=30
for t in termshot tmux go; do
  command -v "$t" >/dev/null || { echo "screenshots: $t is required" >&2; exit 2; }
done

work="$(mktemp -d)"
sock="abacus-shots-$$"
sess="abacus-shots"
cleanup() { tmux -L "$sock" kill-session -t "$sess" 2>/dev/null || true; rm -rf "$work"; }
trap cleanup EXIT
mkdir -p "$work"/{home,config,state,data,cache,bin}

# Build the binary the shots show (a dev build is enough: demo data needs no tools).
(cd "$root" && go build -o "$work/bin/abacus" ./cmd/abacus)
bin="$work/bin/abacus"

# A clean, fixed environment: no NO_COLOR, one terminal type, no user config.
envs=(env -i PATH="$PATH" HOME="$work/home" XDG_CONFIG_HOME="$work/config" XDG_STATE_HOME="$work/state"
  XDG_DATA_HOME="$work/data" XDG_CACHE_HOME="$work/cache" TERM=xterm-256color COLORTERM=truecolor
  LANG=en_US.UTF-8 TZ=UTC)

mkdir -p "$out"
# render NAME: ANSI text on stdin becomes docs/images/NAME.png.
render() {
  cat >"$work/frame.ans"
  termshot -C "$cols" --no-shadow --margin 0 --padding 16 --raw-read "$work/frame.ans" -f "$out/$1.png"
  shrink "$out/$1.png"
}
# shrink FILE: termshot renders at 3x; keep README-sized files. pngquant when installed, else Python
# with Pillow (resize to 1800 px wide, 256-color palette); with neither, termshot's output is kept.
shrink() {
  if command -v pngquant >/dev/null; then pngquant --force --ext .png --quality 70-95 "$1"
  else python3 -c '
import sys
try:
    from PIL import Image
except ImportError:
    sys.exit(0)
im = Image.open(sys.argv[1]).convert("RGB")
if im.width > 1800:
    im = im.resize((1800, round(im.height * 1800 / im.width)), Image.LANCZOS)
im.quantize(256, method=Image.MEDIANCUT, dither=Image.NONE).save(sys.argv[1], optimize=True)
' "$1"; fi
}

# tui NAME ARGS... KEYS...: open the TUI, send each key (tmux names), settle, capture.
tui() {
  local name="$1" tab="$2"; shift 2
  tmux -L "$sock" kill-session -t "$sess" 2>/dev/null || true
  tmux -L "$sock" new-session -d -s "$sess" -x "$cols" -y "$rows" \
    "$(printf '%q ' "${envs[@]}" "$bin" tui --demo -tab "$tab")"
  sleep 1.5
  local k
  for k in "$@"; do tmux -L "$sock" send-keys -t "$sess" "$k"; sleep 0.6; done
  tmux -L "$sock" capture-pane -p -e -t "$sess" | render "$name"
  tmux -L "$sock" kill-session -t "$sess"
}

# rows=N sets the terminal height for the shots after it (the footer stays at the bottom).
rows=30; tui abacus-tasks tasks
rows=26; tui abacus-kanban tasks v
rows=22; tui abacus-graph tasks j g
rows=30; tui abacus-insights tasks v v v
rows=20; tui abacus-board board
rows=16; tui abacus-leases leases
rows=19; tui abacus-queues queues
rows=30; tui abacus-agents agents
rows=14; tui abacus-doctor tasks D

# The live monitor, a frame of the full-screen view.
rows=30
tmux -L "$sock" new-session -d -s "$sess" -x "$cols" -y "$rows" \
  "$(printf '%q ' "${envs[@]}" "$bin" monitor --demo)"
sleep 2
tmux -L "$sock" capture-pane -p -e -t "$sess" | render abacus-monitor
tmux -L "$sock" kill-session -t "$sess"

# The CLI: ordinary command output, captured from a tmux pane too (termshot needs a real terminal).
cli() {
  local name="$1"; shift
  tmux -L "$sock" new-session -d -s "$sess" -x "$cols" -y "$rows" \
    "printf '\\033[1m$ abacus %s\\033[0m\\n' '$*'; $(printf '%q ' "${envs[@]}" "$bin" "$@"); sleep 30"
  sleep 1.5
  tmux -L "$sock" capture-pane -p -e -t "$sess" | sed -e :a -e '/^[[:space:]]*$/{$d;N;ba' -e '}' | render "$name"
  tmux -L "$sock" kill-session -t "$sess"
}
rows=20; cli abacus-cli-tasks  tasks list --demo
rows=24; cli abacus-cli-agents agents --demo
ls -l "$out"
