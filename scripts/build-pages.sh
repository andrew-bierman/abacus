#!/usr/bin/env bash
# Build and verify the GitHub Pages static landing page from docs/site/ and docs/images/.
#
#   scripts/build-pages.sh [--out DIR]
#   scripts/build-pages.sh --check
#
# Requires python3 for the HTML/link/asset validator (scripts/check-pages.py).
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
cp "$site_src/robots.txt" "$out/robots.txt"
cp "$site_src/sitemap.xml" "$out/sitemap.xml"
printf 'static\n' > "$out/.nojekyll"

# Copy every image referenced as src="images/..." or href="images/..." in index.html.
image_count=0
while IFS= read -r img; do
  [ -n "$img" ] || continue
  case "$img" in
    *..*|/*) echo "build-pages: invalid image path: $img" >&2; exit 1 ;;
  esac
  [ -f "$images_src/$img" ] || { echo "build-pages: missing image $images_src/$img" >&2; exit 1; }
  mkdir -p "$out/images/$(dirname "$img")"
  cp "$images_src/$img" "$out/images/$img"
  image_count=$((image_count + 1))
done < <(grep -oE '(src|href)="images/[^"]+"' "$out/index.html" | sed -E 's/^(src|href)="images\/([^"]+)"/\2/' | sort -u)
[ "$image_count" -gt 0 ] || { echo "build-pages: no images referenced in index.html" >&2; exit 1; }

# Verify required files and contents.
for f in "$out/index.html" "$out/styles.css" "$out/robots.txt" "$out/sitemap.xml" "$out/.nojekyll"; do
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
  "amber install andrew-bierman/abacus" \
  "abacus tui --demo"
do
  grep -Fq "$needle" "$out/index.html" || { echo "build-pages: missing required text: $needle" >&2; exit 1; }
done

command -v python3 >/dev/null 2>&1 || { echo "build-pages: python3 is required for HTML/link validation" >&2; exit 1; }
python3 -B -m unittest discover -s "$root/scripts" -p 'test_*.py'
python3 -B "$root/scripts/check-pages.py" --site "$out" --repo-root "$root"

echo "build-pages: ok ($image_count images, $out)"
