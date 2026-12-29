#!/usr/bin/env python3
"""Validate the built GitHub Pages site using only the Python standard library.

Checks well-formed HTML structure, local assets and anchors, repository links that
point at files in this checkout, and the absence of third-party scripts/styles.
"""
from __future__ import annotations

import argparse
import re
import sys
import xml.etree.ElementTree as ET
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import unquote, urlsplit

VOID_TAGS = {
    "area", "base", "br", "col", "embed", "hr", "img", "input",
    "link", "meta", "param", "source", "track", "wbr",
}
GITHUB_BLOB = "/andrew-bierman/abacus/blob/main/"
GITHUB_TREE = "/andrew-bierman/abacus/tree/main/"
GITHUB_RAW_PATH = "/andrew-bierman/abacus/main/"
CANONICAL_URL = "https://andrew-bierman.github.io/abacus/"
REQUIRED_OG_PROPS = (
    "og:type",
    "og:site_name",
    "og:title",
    "og:description",
    "og:url",
    "og:image",
    "og:image:alt",
)
REQUIRED_TWITTER_NAMES = (
    "twitter:card",
    "twitter:title",
    "twitter:description",
    "twitter:image",
    "twitter:image:alt",
)


class SiteParser(HTMLParser):
    def __init__(self) -> None:
        super().__init__(convert_charrefs=True)
        self.stack: list[tuple[str, int]] = []
        self.errors: list[str] = []
        self.ids: dict[str, int] = {}
        self.elements: list[tuple[str, dict[str, str | None], int]] = []
        self.doctype = False
        self.counts: dict[str, int] = {}
        self.text_tag: str | None = None
        self.text: dict[str, str] = {}
        self._text_chunks: list[str] = []

    def handle_decl(self, decl: str) -> None:
        if decl.strip().lower().startswith("doctype html"):
            self.doctype = True

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        tag = tag.lower()
        line = self.getpos()[0]
        self.counts[tag] = self.counts.get(tag, 0) + 1
        attr_map: dict[str, str | None] = {}
        for name, value in attrs:
            name = name.lower()
            if name in attr_map:
                self.errors.append(f"line {line}: duplicate attribute {name!r} on <{tag}>")
            attr_map[name] = value
        self.elements.append((tag, attr_map, line))
        if tag in ("title", "h1"):
            self.text_tag = tag
            self._text_chunks = []
        if "id" in attr_map:
            ident = attr_map["id"] or ""
            if not ident:
                self.errors.append(f"line {line}: empty id on <{tag}>")
            elif ident in self.ids:
                self.errors.append(
                    f"line {line}: duplicate id {ident!r} (first on line {self.ids[ident]})"
                )
            else:
                self.ids[ident] = line
        if tag not in VOID_TAGS:
            self.stack.append((tag, line))

    def handle_startendtag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        self.handle_starttag(tag, attrs)
        if tag.lower() not in VOID_TAGS and self.stack and self.stack[-1][0] == tag.lower():
            self.stack.pop()

    def handle_endtag(self, tag: str) -> None:
        tag = tag.lower()
        line = self.getpos()[0]
        if tag in VOID_TAGS:
            self.errors.append(f"line {line}: closing tag </{tag}> for void element")
            return
        if tag in ("title", "h1") and self.text_tag == tag:
            self.text[tag] = " ".join("".join(self._text_chunks).split())
            self.text_tag = None
            self._text_chunks = []
        if not self.stack:
            self.errors.append(f"line {line}: unexpected closing tag </{tag}>")
            return
        open_tag, open_line = self.stack[-1]
        if open_tag != tag:
            self.errors.append(
                f"line {line}: closing tag </{tag}> does not match <{open_tag}> from line {open_line}"
            )
            return
        self.stack.pop()

    def handle_data(self, data: str) -> None:
        if self.text_tag is not None:
            self._text_chunks.append(data)

    def finish(self) -> None:
        for tag, line in self.stack:
            self.errors.append(f"line {line}: unclosed <{tag}>")
        self.stack.clear()


def validate(site: Path, repo_root: Path) -> list[str]:
    errors: list[str] = []
    index = site / "index.html"
    css_path = site / "styles.css"
    if not index.is_file():
        return [f"missing {index}"]
    if not css_path.is_file():
        return [f"missing {css_path}"]

    parser = SiteParser()
    parser.feed(index.read_text(encoding="utf-8"))
    parser.close()
    parser.finish()
    errors.extend(f"index.html: {msg}" for msg in parser.errors)

    if not parser.doctype:
        errors.append("index.html: missing <!DOCTYPE html>")
    for tag, expected in (("html", 1), ("head", 1), ("body", 1), ("main", 1), ("h1", 1)):
        count = parser.counts.get(tag, 0)
        if count != expected:
            errors.append(f"index.html: expected {expected} <{tag}> element(s), found {count}")
    if not parser.text.get("title"):
        errors.append("index.html: missing non-empty <title>")
    if not parser.text.get("h1"):
        errors.append("index.html: missing non-empty <h1>")

    html_attrs = next((attrs for tag, attrs, _ in parser.elements if tag == "html"), {})
    if not (html_attrs.get("lang") or "").strip():
        errors.append("index.html: <html> is missing a non-empty lang attribute")

    viewport_ok = False
    description_ok = False
    canonical_href: str | None = None
    og_meta: dict[str, str] = {}
    twitter_meta: dict[str, str] = {}
    for tag, attrs, _line in parser.elements:
        if tag == "link" and (attrs.get("rel") or "").strip().lower() == "canonical":
            canonical_href = (attrs.get("href") or "").strip()
        if tag == "meta":
            meta_name = (attrs.get("name") or "").strip().lower()
            meta_prop = (attrs.get("property") or "").strip().lower()
            meta_content = (attrs.get("content") or "").strip()
            if meta_name == "viewport" and "width=device-width" in meta_content:
                viewport_ok = True
            if meta_name == "description":
                description_ok = bool(meta_content)
            if meta_prop.startswith("og:"):
                og_meta[meta_prop] = meta_content
            if meta_name.startswith("twitter:"):
                twitter_meta[meta_name] = meta_content
    if not viewport_ok:
        errors.append("index.html: missing responsive viewport meta tag")
    if not description_ok:
        errors.append("index.html: missing non-empty meta description")
    if canonical_href != CANONICAL_URL:
        errors.append(f"index.html: canonical link must be {CANONICAL_URL!r}, found {canonical_href!r}")
    for prop in REQUIRED_OG_PROPS:
        if not og_meta.get(prop):
            errors.append(f"index.html: missing non-empty meta property {prop!r}")
    for name in REQUIRED_TWITTER_NAMES:
        if not twitter_meta.get(name):
            errors.append(f"index.html: missing non-empty meta name {name!r}")
    if og_meta.get("og:url") and og_meta.get("og:url") != CANONICAL_URL:
        errors.append(f"index.html: og:url must be {CANONICAL_URL!r}, found {og_meta.get('og:url')!r}")

    site_resolved = site.resolve()
    repo_resolved = repo_root.resolve()

    for key, image_url in (("og:image", og_meta.get("og:image", "")), ("twitter:image", twitter_meta.get("twitter:image", ""))):
        if not image_url:
            continue
        if not image_url.startswith(CANONICAL_URL):
            errors.append(f"index.html: {key} must point under {CANONICAL_URL!r}: {image_url}")
            continue
        rel_img = unquote(image_url[len(CANONICAL_URL):])
        img_target = (site_resolved / rel_img).resolve()
        if img_target != site_resolved and site_resolved not in img_target.parents:
            errors.append(f"index.html: {key} escapes the built site: {image_url}")
        elif not img_target.is_file():
            errors.append(f"index.html: {key} points at a missing built asset: {image_url}")

    for tag, attrs, line in parser.elements:
        if tag == "script":
            errors.append(f"index.html:{line}: <script> is not allowed on the static site")
        if tag == "style":
            errors.append(f"index.html:{line}: inline <style> is not allowed; use styles.css")
        for name, value in attrs.items():
            if name.startswith("on"):
                errors.append(f"index.html:{line}: inline event handler {name!r} is not allowed")
            if name not in ("href", "src") or value is None:
                continue
            errors.extend(
                f"index.html:{line}: {ref_error}"
                for ref_error in validate_ref(tag, name, value, site_resolved, repo_resolved, parser.ids)
            )
        if tag == "img" and (attrs.get("alt") is None or not (attrs.get("alt") or "").strip()):
            errors.append(f"index.html:{line}: <img> is missing non-empty alt text")

    css = css_path.read_text(encoding="utf-8")
    if re.search(r"@import\b", css, re.IGNORECASE):
        errors.append("styles.css: @import is not allowed")
    if re.search(r"url\(\s*['\"]?https?://", css, re.IGNORECASE):
        errors.append("styles.css: external url() is not allowed")
    if "prefers-color-scheme: dark" not in css:
        errors.append("styles.css: missing dark-mode prefers-color-scheme block")

    errors.extend(validate_crawl_metadata(site_resolved))

    return errors


def validate_crawl_metadata(site_root: Path) -> list[str]:
    errors: list[str] = []
    robots_path = site_root / "robots.txt"
    sitemap_url = f"{CANONICAL_URL}sitemap.xml"
    if not robots_path.is_file():
        errors.append("robots.txt: missing file")
    else:
        robots = robots_path.read_text(encoding="utf-8")
        if f"Sitemap: {sitemap_url}" not in robots:
            errors.append(f"robots.txt: missing 'Sitemap: {sitemap_url}' directive")

    sitemap_path = site_root / "sitemap.xml"
    if not sitemap_path.is_file():
        errors.append("sitemap.xml: missing file")
    else:
        try:
            root = ET.fromstring(sitemap_path.read_text(encoding="utf-8"))
        except ET.ParseError as exc:
            errors.append(f"sitemap.xml: invalid XML ({exc})")
        else:
            locs = [
                (elem.text or "").strip()
                for elem in root.iter()
                if elem.tag == "loc" or elem.tag.endswith("}loc")
            ]
            if CANONICAL_URL not in locs:
                errors.append(f"sitemap.xml: missing <loc>{CANONICAL_URL}</loc>")

    return errors


def check_repo_path(relative: str, repo_root: Path, *, expect_dir: bool = False) -> str | None:
    rel = unquote(relative.split("#", 1)[0].split("?", 1)[0]).lstrip("/").rstrip("/")
    if not rel:
        return "empty repository path"
    target = (repo_root / rel).resolve()
    if target != repo_root and repo_root not in target.parents:
        return f"repository link escapes the repo: {relative}"
    if expect_dir:
        if not target.is_dir():
            return f"repository link points at a missing directory: {relative}"
        return None
    if not target.is_file():
        return f"repository link points at a missing file: {relative}"
    return None


def validate_ref(
    tag: str,
    attr: str,
    value: str,
    site_root: Path,
    repo_root: Path,
    ids: dict[str, int],
) -> list[str]:
    value = value.strip()
    if not value:
        return [f"empty {attr} on <{tag}>"]
    if value.startswith("//"):
        return [f"protocol-relative URL is not allowed: {value}"]

    url = urlsplit(value)
    if url.scheme in ("http", "https"):
        if url.scheme != "https":
            return [f"insecure external URL (use https): {value}"]
        if attr == "src":
            return [f"external asset is not allowed (src={value})"]
        if url.netloc == "github.com" and url.path.startswith(GITHUB_BLOB):
            err = check_repo_path(url.path[len(GITHUB_BLOB):], repo_root)
            if err:
                return [f"{err} ({value})"]
        elif url.netloc == "github.com" and url.path.startswith(GITHUB_TREE):
            err = check_repo_path(url.path[len(GITHUB_TREE):], repo_root, expect_dir=True)
            if err:
                return [f"{err} ({value})"]
        elif url.netloc == "raw.githubusercontent.com" and url.path.startswith(GITHUB_RAW_PATH):
            err = check_repo_path(url.path[len(GITHUB_RAW_PATH):], repo_root)
            if err:
                return [f"{err} ({value})"]
        return []
    if url.scheme in ("mailto", "tel"):
        return [] if attr == "href" else [f"{url.scheme} is only valid in href: {value}"]
    if url.scheme:
        return [f"unsupported URL scheme {url.scheme!r}: {value}"]

    if value.startswith("/"):
        return [f"absolute local path breaks under a project Pages base path: {value}"]

    fragment = unquote(url.fragment)
    if not url.path:
        if fragment not in ids:
            return [f"anchor #{fragment} has no matching id in index.html"]
        return []

    rel = unquote(url.path)
    target = (site_root / rel).resolve()
    if target != site_root and site_root not in target.parents:
        return [f"local reference escapes the built site: {value}"]
    if not target.is_file():
        return [f"missing local asset or page: {value}"]
    if fragment and target == (site_root / "index.html").resolve():
        if fragment not in ids:
            return [f"anchor #{fragment} has no matching id in index.html"]
    return []


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--site", type=Path, default=Path("_site"), help="built site directory")
    parser.add_argument(
        "--repo-root",
        type=Path,
        default=Path(__file__).resolve().parent.parent,
        help="repository checkout used to check GitHub blob links",
    )
    args = parser.parse_args()

    errors = validate(args.site.resolve(), args.repo_root.resolve())
    if errors:
        for error in errors:
            print(f"check-pages: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
