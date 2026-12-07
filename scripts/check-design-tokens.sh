#!/bin/sh
# check-design-tokens: the Mac app's views take every spacing, radius, stroke, opacity, size, font and color from the
# token layer (apps/mac/Sources/AbacusUI/Design). This fails on a raw number or color in AbacusUI outside the token
# files. Plain sh, no Xcode, so it runs wherever `make check` does.
#
# Escape hatch for a line that truly needs one (say why): `// design-token-ok: <reason>`.
# Ratchet: apps/mac/scripts/design-tokens-baseline.txt lists files not yet migrated. They are skipped, and a listed
# file that is clean or gone fails the check, so the list only ever shrinks.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
src="$root/apps/mac/Sources/AbacusUI"
baseline="$root/apps/mac/scripts/design-tokens-baseline.txt"

# The files that define the tokens, and the preview files (canvas sizes are not design).
exempt='^(Design/Tokens\.swift|Design/Typography\.swift|Design/Tone\.swift|Design/Motion\.swift|Design/DesignPreviews\.swift|Previews\.swift)$'

colors='red|green|blue|orange|purple|yellow|pink|gray|grey|cyan|teal|indigo|mint|brown|white|black'
num='-?[0-9]'
patterns="
\.padding\($num
\.padding\((\.[a-zA-Z]+, *)?$num
\.padding\(\)
\.padding\((\.[a-zA-Z]+|\[[^]]*\])\)
spacing: *$num
[sS]pacing: *$num
\.frame\([^)]*(width|height|Width|Height): *$num
cornerRadius: *$num
\.width\((min: *)?$num
lineWidth: *$num
\.font\(\.system\(
Font\.system\(
\.opacity\($num
\.opacity\(\.[0-9]
0x[0-9a-fA-F]{6}
Color\((red|hue|white|\.sRGB|\"#)
NSColor\(
[:=(,] *(Color)?\.($colors)\b
\.(foregroundColor|cornerRadius)\(
\.animation\(
withAnimation
"

scan() { # file (relative to src) -> offending lines
  f=$1
  echo "$patterns" | while IFS= read -r p; do
    [ -n "$p" ] || continue
    grep -nE -- "$p" "$src/$f" | grep -v 'design-token-ok' || true
  done | sort -t: -k1,1n -u
}

fail=0
files=$(cd "$src" && find . -name '*.swift' | sed 's|^\./||' | sort)
for f in $files; do
  echo "$f" | grep -qE "$exempt" && continue
  if grep -qxF "$f" "$baseline" 2>/dev/null; then
    if [ -z "$(scan "$f")" ]; then
      echo "design tokens: $f is clean; remove it from apps/mac/scripts/design-tokens-baseline.txt"
      fail=1
    fi
    continue
  fi
  out=$(scan "$f")
  if [ -n "$out" ]; then
    echo "$out" | sed "s|^|$f:|"
    fail=1
  fi
done

if [ -f "$baseline" ]; then
  while IFS= read -r b; do
    [ -n "$b" ] || continue
    [ -f "$src/$b" ] || { echo "design tokens: baseline lists $b, which does not exist"; fail=1; }
  done < "$baseline"
fi

if [ "$fail" -ne 0 ]; then
  echo "design tokens: use Space, Radius, Stroke, Fade, IconSize, RowMetrics, Layout, Font roles, Tone and .motion (apps/mac/Sources/AbacusUI/Design)." >&2
  exit 1
fi
echo "design tokens: ok"
