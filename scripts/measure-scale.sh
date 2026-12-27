#!/usr/bin/env bash
# Measure one abacus command against a generated tree (scripts/gen-scale-trackers.sh): wall time, peak memory
# of abacus itself (/usr/bin/time), and the peak number of tracker-reader processes and open files, sampled
# every 100 ms while it runs. Uses an isolated HOME so nothing real is read.
#
#   scripts/measure-scale.sh ABACUS ROOT -- workspaces
#   scripts/measure-scale.sh ABACUS ROOT -- tasks summary --all
set -euo pipefail
bin="${1:?usage: measure-scale.sh ABACUS ROOT -- ARGS...}"; root="${2:?}"; shift 2
[ "${1:-}" = "--" ] && shift
[ -x /usr/bin/time ] || { echo "needs /usr/bin/time (GNU time on Linux)" >&2; exit 2; }
# absolute, because the command runs in another folder
bin="$(cd "$(dirname "$bin")" && pwd)/$(basename "$bin")"; root="$(cd "$root" && pwd)"
# MEASURE_HOME=DIR keeps the state between runs (for a warm run after a cold one); otherwise each run is cold.
if [ -n "${MEASURE_HOME:-}" ]; then mkdir -p "$MEASURE_HOME"; home="$(cd "$MEASURE_HOME" && pwd)"; tmp="$(mktemp -d "$home/run.XXXXXX")"
else home="$(mktemp -d "${TMPDIR:-$HOME/.cache}/measure.XXXXXX")"; tmp="$home"; fi
trap 'rm -rf "$tmp"' EXIT
export HOME="$home" XDG_STATE_HOME="$home/s" XDG_CONFIG_HOME="$home/c" XDG_DATA_HOME="$home/d" ABACUS_ROOTS="$root" ABACUS_UPDATE_CHECK=0
case "$(uname)" in Darwin) tm=(/usr/bin/time -l) ;; *) tm=(/usr/bin/time -v) ;; esac
out="$tmp/time.txt"
cd / # a neutral folder: abacus looks for a tracker upwards, and $tmp can be below a real one
"${tm[@]}" -o "$out" "$bin" "$@" >"$tmp/stdout.txt" 2>"$tmp/stderr.txt" &
pid=$!
load=$(uptime | sed 's/.*load averages*: //')
peakp=0; peakf=0
while kill -0 "$pid" 2>/dev/null; do
  ab=$(pgrep -P "$pid" 2>/dev/null | head -1 || true)
  p=0; [ -n "$ab" ] && p=$(pgrep -P "$ab" 2>/dev/null | wc -l | tr -d ' ' || true) # processes abacus started
  f=0; [ -n "$ab" ] && f=$(lsof -p "$ab" 2>/dev/null | wc -l | tr -d ' ' || true)
  [ "$p" -gt "$peakp" ] && peakp=$p
  [ "$f" -gt "$peakf" ] && peakf=$f
  sleep 0.1
done
wait "$pid" || echo "(exit $?)"
wall=$(awk '/real/ {print $1; exit} /Elapsed/ {print $NF; exit}' "$out")
rss=$(awk '/maximum resident/ {printf "%.0f", $1/1048576; exit} /Maximum resident/ {printf "%.0f", $NF/1024; exit}' "$out")
# user+sys CPU of abacus and the tracker processes it waited for: stable when the machine is busy, wall is not
cpu=$(awk '/ real / {print $3+$5; exit} /User time/ {u=$NF} /System time/ {y=$NF} END {if (u+y) print u+y}' "$out" 2>/dev/null || true)
echo "cmd: abacus $*   (load average at start: $load)"
echo "wall: ${wall}s  cpu: ${cpu}s  peak_rss: ${rss} MB  peak_children: $peakp  peak_open_files: $peakf"
echo "stdout bytes: $(wc -c <"$tmp/stdout.txt" | tr -d ' ')  stderr: $(head -c 200 "$tmp/stderr.txt")"
