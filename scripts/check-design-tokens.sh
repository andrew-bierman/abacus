#!/bin/sh
# check-design-tokens: the Mac app's views take every spacing, radius, stroke, opacity, size, font and color from the
# token layer (apps/mac/Sources/AbacusUI/Design). This fails on a raw number or color in AbacusUI outside the token
# files. Plain sh, no Xcode, so it runs wherever `make check` does.
#
# Escape hatch for a line that truly needs one (say why): `// design-token-ok: <reason>`.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
src="$root/apps/mac/Sources/AbacusUI"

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
  out=$(scan "$f")
  if [ -n "$out" ]; then
    echo "$out" | sed "s|^|$f:|"
    fail=1
  fi
done

if [ "$fail" -ne 0 ]; then
  echo "design tokens: use Space, Radius, Stroke, Fade, IconSize, RowMetrics, Layout, Font roles, Tone and .motion (apps/mac/Sources/AbacusUI/Design)." >&2
  exit 1
fi
echo "design tokens: ok"
