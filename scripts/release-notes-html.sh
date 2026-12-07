#!/usr/bin/env bash
# The CHANGELOG.md section of one version as an HTML fragment: the release notes Sparkle shows in its update window.
#
#   scripts/release-notes-html.sh VERSION [CHANGELOG]      (HTML on stdout)
#
# Headings (### Added) become <h3>, "- " items become a list, `code`, **bold** and [text](url) are converted, and
# everything else is escaped. A version with no section (or an empty one) gets one plain line instead of nothing.
set -euo pipefail
[ "$#" -ge 1 ] || { echo "usage: $0 VERSION [CHANGELOG]" >&2; exit 2; }
version="$1"
changelog="${2:-$(dirname "$0")/../CHANGELOG.md}"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "release-notes-html: bad version '$version'" >&2; exit 2; }
html="$(awk -v v="$version" '
  function esc(s) { gsub(/&/, "\\&amp;", s); gsub(/</, "\\&lt;", s); gsub(/>/, "\\&gt;", s); return s }
  function inline(s,   out, m, i, t, u) {
    s = esc(s)
    while (match(s, /`[^`]+`/)) { out = out substr(s, 1, RSTART - 1) "<code>" substr(s, RSTART + 1, RLENGTH - 2) "</code>"; s = substr(s, RSTART + RLENGTH) }
    s = out s; out = ""
    while (match(s, /\*\*[^*]+\*\*/)) { out = out substr(s, 1, RSTART - 1) "<strong>" substr(s, RSTART + 2, RLENGTH - 4) "</strong>"; s = substr(s, RSTART + RLENGTH) }
    s = out s; out = ""
    while (match(s, /\[[^]]+\]\(https:\/\/[^) ]+\)/)) {
      m = substr(s, RSTART, RLENGTH); i = index(m, "]("); t = substr(m, 2, i - 2); u = substr(m, i + 2, length(m) - i - 2)
      out = out substr(s, 1, RSTART - 1) "<a href=\"" u "\">" t "</a>"; s = substr(s, RSTART + RLENGTH)
    }
    return out s
  }
  function closeitem() { if (item != "") { print "<li>" inline(item) "</li>"; item = "" } }
  function closelist() { closeitem(); if (inlist) { print "</ul>"; inlist = 0 } }
  $0 ~ "^## \\[" v "\\]" { on = 1; next }
  /^## \[/ { if (on) { closelist(); on = 0 } next }
  !on { next }
  /^### / { closelist(); print "<h3>" esc(substr($0, 5)) "</h3>"; next }
  /^- / { closeitem(); if (!inlist) { print "<ul>"; inlist = 1 } item = substr($0, 3); next }
  /^[ \t]+[^ \t]/ { if (item != "") { sub(/^[ \t]+/, ""); item = item " " $0 } next }
  /^[ \t]*$/ { closeitem(); next }
  { closelist(); print "<p>" inline($0) "</p>" }
  END { closelist() }
' "$changelog")"
if [ -z "${html//[[:space:]]/}" ]; then html="<p>Abacus $version</p>"; fi
printf '%s\n' "$html"
