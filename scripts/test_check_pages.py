#!/usr/bin/env python3
"""Unit tests for scripts/check-pages.py using only the Python standard library."""
from __future__ import annotations

import importlib.util
import tempfile
import unittest
from pathlib import Path

SCRIPTS_DIR = Path(__file__).resolve().parent
SPEC = importlib.util.spec_from_file_location("check_pages", SCRIPTS_DIR / "check-pages.py")
assert SPEC is not None and SPEC.loader is not None
check_pages = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(check_pages)

VALID_HTML = """<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Abacus</title>
  <meta name="description" content="Abacus cockpit.">
  <link rel="canonical" href="https://andrew-bierman.github.io/abacus/">
  <meta property="og:type" content="website">
  <meta property="og:site_name" content="Abacus">
  <meta property="og:title" content="Abacus">
  <meta property="og:description" content="Abacus cockpit.">
  <meta property="og:url" content="https://andrew-bierman.github.io/abacus/">
  <meta property="og:image" content="https://andrew-bierman.github.io/abacus/images/shot.png">
  <meta property="og:image:alt" content="Abacus screenshot">
  <meta name="twitter:card" content="summary_large_image">
  <meta name="twitter:title" content="Abacus">
  <meta name="twitter:description" content="Abacus cockpit.">
  <meta name="twitter:image" content="https://andrew-bierman.github.io/abacus/images/shot.png">
  <meta name="twitter:image:alt" content="Abacus screenshot">
  <link rel="stylesheet" href="styles.css">
</head>
<body>
  <main id="top">
    <h1>Abacus</h1>
    <a href="#top">Top</a>
    <a href="https://github.com/andrew-bierman/abacus/blob/main/README.md">README</a>
    <img src="images/shot.png" alt="Screenshot">
  </main>
</body>
</html>
"""

VALID_CSS = """
@media (prefers-color-scheme: dark) {
  body { background: #0d1117; }
}
"""

VALID_ROBOTS = """User-agent: *
Allow: /

Sitemap: https://andrew-bierman.github.io/abacus/sitemap.xml
"""

VALID_SITEMAP = """<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url>
    <loc>https://andrew-bierman.github.io/abacus/</loc>
  </url>
</urlset>
"""


class CheckPagesTest(unittest.TestCase):
    def _make_fixture(self, root: Path) -> tuple[Path, Path]:
        site = root / "site"
        repo = root / "repo"
        (site / "images").mkdir(parents=True)
        repo.mkdir(parents=True)
        (site / "index.html").write_text(VALID_HTML, encoding="utf-8")
        (site / "styles.css").write_text(VALID_CSS, encoding="utf-8")
        (site / "robots.txt").write_text(VALID_ROBOTS, encoding="utf-8")
        (site / "sitemap.xml").write_text(VALID_SITEMAP, encoding="utf-8")
        (site / "images" / "shot.png").write_bytes(b"png")
        (repo / "README.md").write_text("# Abacus\n", encoding="utf-8")
        return site, repo

    def test_valid_site_passes(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            site, repo = self._make_fixture(Path(tmp))
            self.assertEqual(check_pages.validate(site, repo), [])

    def test_missing_social_and_canonical_tags_fail(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            site, repo = self._make_fixture(Path(tmp))
            stripped = "\n".join(
                line for line in VALID_HTML.splitlines()
                if 'rel="canonical"' not in line and 'property="og:' not in line and 'name="twitter:' not in line
            )
            (site / "index.html").write_text(stripped, encoding="utf-8")
            errors = check_pages.validate(site, repo)
            self.assertTrue(any("canonical link" in e for e in errors))
            self.assertTrue(any("og:image" in e for e in errors))
            self.assertTrue(any("twitter:card" in e for e in errors))

    def test_broken_social_image_asset_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            site, repo = self._make_fixture(Path(tmp))
            bad = VALID_HTML.replace("images/shot.png", "images/missing.png", 2)
            (site / "index.html").write_text(bad, encoding="utf-8")
            errors = check_pages.validate(site, repo)
            self.assertTrue(any("og:image points at a missing built asset" in e for e in errors))
            self.assertTrue(any("twitter:image points at a missing built asset" in e for e in errors))

    def test_missing_robots_and_invalid_sitemap_fail(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            site, repo = self._make_fixture(Path(tmp))
            (site / "robots.txt").unlink()
            (site / "sitemap.xml").write_text("<urlset><unclosed>", encoding="utf-8")
            errors = check_pages.validate(site, repo)
            self.assertTrue(any("robots.txt: missing file" in e for e in errors))
            self.assertTrue(any("sitemap.xml: invalid XML" in e for e in errors))

    def test_disallowed_script_and_broken_repo_link_fail(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            site, repo = self._make_fixture(Path(tmp))
            bad = VALID_HTML.replace(
                "</body>",
                "<script>alert(1)</script></body>",
            ).replace("blob/main/README.md", "blob/main/NO_SUCH_FILE.md")
            (site / "index.html").write_text(bad, encoding="utf-8")
            errors = check_pages.validate(site, repo)
            self.assertTrue(any("<script> is not allowed" in e for e in errors))
            self.assertTrue(any("missing file: NO_SUCH_FILE.md" in e for e in errors))

    def test_og_url_mismatch_and_missing_tree_dir_fail(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            site, repo = self._make_fixture(Path(tmp))
            bad = VALID_HTML.replace(
                'property="og:url" content="https://andrew-bierman.github.io/abacus/"',
                'property="og:url" content="https://example.com/"',
            ).replace(
                "</body>",
                '<a href="https://github.com/andrew-bierman/abacus/tree/main/missing_dir/">Dir</a></body>',
            )
            (site / "index.html").write_text(bad, encoding="utf-8")
            errors = check_pages.validate(site, repo)
            self.assertTrue(any("og:url must be" in e for e in errors))
            self.assertTrue(any("missing directory: missing_dir/" in e for e in errors))

    def test_css_external_and_dark_mode_rules(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            site, repo = self._make_fixture(Path(tmp))
            (site / "styles.css").write_text(
                '@import url("https://example.com/font.css");\nbody { background: url(https://example.com/bg.png); }\n',
                encoding="utf-8",
            )
            errors = check_pages.validate(site, repo)
            self.assertTrue(any("@import is not allowed" in e for e in errors))
            self.assertTrue(any("external url() is not allowed" in e for e in errors))
            self.assertTrue(any("missing dark-mode prefers-color-scheme block" in e for e in errors))


if __name__ == "__main__":
    unittest.main()
