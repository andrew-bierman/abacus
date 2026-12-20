#!/usr/bin/env bash
# Build and verify the GitHub Pages static landing page from docs/site/ and docs/images/.
#
#   scripts/build-pages.sh [--out DIR]
#   scripts/build-pages.sh --check
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
site_src="$root/docs/site"
images_src="$root/docs/images"

out="$root/_site"
check_only=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --out)
      [ "$#" -ge 2 ] || { echo "build-pages: --out requires a directory" >&2; exit 2; }
      out="$2"
      shift 2
      ;;
    --check)
      check_only=1
      shift
      ;;
    -h|--help)
      echo "usage: scripts/build-pages.sh [--out DIR | --check]"
      exit 0
      ;;
    *)
      echo "build-pages: unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

tmp_dir=""
cleanup() {
  if [ -n "$tmp_dir" ] && [ -d "$tmp_dir" ]; then
    rm -rf "$tmp_dir"
  fi
}
trap cleanup EXIT

if [ "$check_only" -eq 1 ]; then
  base_tmp="${TMPDIR:-$HOME/.cache/abacus-pages}"
  mkdir -p "$base_tmp"
  tmp_dir="$(mktemp -d "$base_tmp/pages.XXXXXXXX")"
  out="$tmp_dir/site"
fi

rm -rf "$out"
mkdir -p "$out/images"

cp "$site_src/index.html" "$out/index.html"
cp "$site_src/styles.css" "$out/styles.css"
printf 'static\n' > "$out/.nojekyll"

# Copy every image referenced as src="images/..." or href="images/..." in index.html.
mapfile -t refs < <(grep -oE '(src|href)="images/[^"]+"' "$out/index.html" | sed -E 's/^(src|href)="images\/([^"]+)"/\2/' | sort -u)
[ "${#refs[@]}" -gt 0 ] || { echo "build-pages: no images referenced in index.html" >&2; exit 1; }

for img in "${refs[@]}"; do
  [ -f "$images_src/$img" ] || { echo "build-pages: missing image $images_src/$img" >&2; exit 1; }
  cp "$images_src/$img" "$out/images/$img"
done

# Verify required files and contents.
for f in "$out/index.html" "$out/styles.css" "$out/.nojekyll"; do
  [ -s "$f" ] || { echo "build-pages: empty or missing output $f" >&2; exit 1; }
done

if grep -qiE '<script|fonts\.googleapis\.com|cdn\.jsdelivr\.net|unpkg\.com|cdnjs\.cloudflare\.com' "$out/index.html" "$out/styles.css"; then
  echo "build-pages: third-party script or external asset reference found" >&2
  exit 1
fi

for needle in \
  "See every agent, every task, every repo. One window." \
  "brew install andrew-bierman/tap/abacus" \
  "scripts/install.sh" \
  "brew install --cask andrew-bierman/tap/abacus-app" \
  "abacus tui --demo"
do
  grep -Fq "$needle" "$out/index.html" || { echo "build-pages: missing required text: $needle" >&2; exit 1; }
done

echo "build-pages: ok (${#refs[@]} images, $out)"
