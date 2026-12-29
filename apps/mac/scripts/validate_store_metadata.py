#!/usr/bin/env python3
"""Validate Abacus for Mac App Store metadata, Fastlane config, and PrivacyInfo.xcprivacy template.

Stdlib-only validator designed for instant local checks (no Xcode or network required).
"""

from __future__ import annotations

import argparse
import json
import plistlib
import re
import sys
import unicodedata
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any
from urllib.parse import urlparse

CANONICAL_PRIVACY_URL = "https://biermancollective.com/privacy-policy"
CANONICAL_SUPPORT_URL = "https://github.com/andrew-bierman/abacus/issues"
CANONICAL_MARKETING_URL = "https://andrew-bierman.github.io/abacus/"
EXPECTED_BUNDLE_ID = "com.andrewbierman.abacus"
EXPECTED_TEAM_ID = "666HGMV2LU"

# Apple App Store Connect character limits for macOS metadata fields.
METADATA_LIMITS: dict[str, tuple[int, int]] = {
    "name.txt": (1, 30),
    "subtitle.txt": (1, 30),
    "promotional_text.txt": (1, 170),
    "description.txt": (100, 4000),
    "keywords.txt": (1, 100),
    "release_notes.txt": (1, 4000),
    "privacy_url.txt": (1, 255),
    "support_url.txt": (1, 255),
    "marketing_url.txt": (1, 255),
    "copyright.txt": (1, 200),
    "primary_category.txt": (1, 64),
    "review_information/notes.txt": (1, 4000),
}

SINGLE_LINE_FIELDS: set[str] = {
    "name.txt",
    "subtitle.txt",
    "keywords.txt",
    "privacy_url.txt",
    "support_url.txt",
    "marketing_url.txt",
    "copyright.txt",
    "primary_category.txt",
}

VALID_MAC_CATEGORIES: set[str] = {
    "BUSINESS",
    "DEVELOPER_TOOLS",
    "EDUCATION",
    "ENTERTAINMENT",
    "FINANCE",
    "GAMES",
    "GRAPHICS_AND_DESIGN",
    "HEALTH_AND_FITNESS",
    "LIFESTYLE",
    "MEDICAL",
    "MUSIC",
    "NEWS",
    "PHOTO_AND_VIDEO",
    "PRODUCTIVITY",
    "REFERENCE",
    "SOCIAL_NETWORKING",
    "SPORTS",
    "TRAVEL",
    "UTILITIES",
    "WEATHER",
}

# Official Apple Privacy Manifest schema and approved Required-Reason API codes.
PRIVACY_TOP_LEVEL_KEYS: set[str] = {
    "NSPrivacyTracking",
    "NSPrivacyTrackingDomains",
    "NSPrivacyCollectedDataTypes",
    "NSPrivacyAccessedAPITypes",
}

APPROVED_API_REASONS: dict[str, set[str]] = {
    "NSPrivacyAccessedAPICategoryFileTimestamp": {"DDA9.1", "C617.1", "3B52.1", "0A2A.1"},
    "NSPrivacyAccessedAPICategorySystemBootTime": {"35F9.1", "8FFB.1", "3D61.1"},
    "NSPrivacyAccessedAPICategoryDiskSpace": {"85F4.1", "E174.1", "7D9E.1", "B728.1"},
    "NSPrivacyAccessedAPICategoryActiveKeyboards": {"3EC4.1", "54BD.1"},
    "NSPrivacyAccessedAPICategoryUserDefaults": {"CA92.1", "1C8F.1", "C56D.1", "AC6B.1"},
}

REQUIRED_DOCS: tuple[str, ...] = (
    "docs/privacy-manifest-audit.md",
    "docs/PrivacyInfo.xcprivacy.template",
    "docs/accessibility-liquid-glass.md",
    "docs/widget-control-center-spec.md",
)

PLACEHOLDER_RE = re.compile(r"\b(TODO|TBD|FIXME|XXX)\b|example\.com", re.IGNORECASE)
YEAR_RE = re.compile(r"\b20\d{2}\b")


@dataclass
class ValidationReport:
    errors: list[str] = field(default_factory=list)
    checks: dict[str, Any] = field(default_factory=dict)

    @property
    def ok(self) -> bool:
        return not self.errors

    def error(self, message: str) -> None:
        self.errors.append(message)


def _has_forbidden_chars(text: str) -> list[str]:
    bad: list[str] = []
    for ch in text:
        if ch in ("\n", "\t"):
            continue
        cat = unicodedata.category(ch)
        if cat in ("Cc", "Cf"):
            bad.append(f"U+{ord(ch):04X}")
    return bad


def _is_valid_https_url(value: str) -> bool:
    parsed = urlparse(value)
    return parsed.scheme == "https" and bool(parsed.netloc) and " " not in value


def validate_fastlane_config(mac_root: Path, report: ValidationReport) -> None:
    appfile = mac_root / "fastlane" / "Appfile"
    deliverfile = mac_root / "fastlane" / "Deliverfile"

    if not appfile.is_file():
        report.error(f"Missing required file: {appfile}")
    else:
        content = appfile.read_text(encoding="utf-8")
        if EXPECTED_BUNDLE_ID not in content:
            report.error(f"Appfile must reference bundle identifier {EXPECTED_BUNDLE_ID!r}")
        if EXPECTED_TEAM_ID not in content:
            report.error(f"Appfile must reference team_id {EXPECTED_TEAM_ID!r}")

    if not deliverfile.is_file():
        report.error(f"Missing required file: {deliverfile}")
    else:
        content = deliverfile.read_text(encoding="utf-8")
        for needle, desc in (
            ('platform("osx")', 'platform("osx")'),
            (EXPECTED_BUNDLE_ID, f"bundle identifier {EXPECTED_BUNDLE_ID!r}"),
            ("skip_binary_upload(true)", "safe default skip_binary_upload(true)"),
            ("submit_for_review(false)", "safe default submit_for_review(false)"),
        ):
            if needle not in content:
                report.error(f"Deliverfile missing {desc}")


def validate_metadata(mac_root: Path, report: ValidationReport, locale: str = "en-US") -> None:
    meta_dir = mac_root / "fastlane" / "metadata" / locale
    if not meta_dir.is_dir():
        report.error(f"Missing metadata locale directory: {meta_dir}")
        return

    char_counts: dict[str, int] = {}

    for rel_path, (min_len, max_len) in METADATA_LIMITS.items():
        path = meta_dir / rel_path
        if not path.is_file():
            report.error(f"Missing required metadata file: {rel_path}")
            continue

        try:
            raw = path.read_text(encoding="utf-8")
        except UnicodeDecodeError as exc:
            report.error(f"{rel_path}: invalid UTF-8 ({exc})")
            continue

        text = raw.strip()
        char_counts[rel_path] = len(text)

        if len(text) < min_len:
            report.error(f"{rel_path}: too short ({len(text)} chars, minimum {min_len})")
        if len(text) > max_len:
            report.error(f"{rel_path}: exceeds App Store limit ({len(text)} > {max_len} chars)")

        if rel_path in SINGLE_LINE_FIELDS and "\n" in text:
            report.error(f"{rel_path}: must be a single line")

        forbidden = _has_forbidden_chars(text)
        if forbidden:
            report.error(f"{rel_path}: contains control/format characters ({', '.join(forbidden[:5])})")

        if PLACEHOLDER_RE.search(text):
            report.error(f"{rel_path}: contains placeholder text (TODO/TBD/FIXME/example.com)")

        # Field-specific checks.
        if rel_path == "keywords.txt":
            _validate_keywords(text, report)
        elif rel_path == "privacy_url.txt":
            if text != CANONICAL_PRIVACY_URL:
                report.error(
                    f"privacy_url.txt: expected canonical URL {CANONICAL_PRIVACY_URL!r}, got {text!r}"
                )
        elif rel_path == "support_url.txt":
            if text != CANONICAL_SUPPORT_URL:
                report.error(
                    f"support_url.txt: expected canonical URL {CANONICAL_SUPPORT_URL!r}, got {text!r}"
                )
        elif rel_path == "marketing_url.txt":
            if not _is_valid_https_url(text):
                report.error(f"marketing_url.txt: must be a valid https URL, got {text!r}")
            elif text != CANONICAL_MARKETING_URL:
                report.error(
                    f"marketing_url.txt: expected canonical URL {CANONICAL_MARKETING_URL!r}, got {text!r}"
                )
        elif rel_path == "copyright.txt":
            if not YEAR_RE.search(text):
                report.error("copyright.txt: must contain a 4-digit year")
        elif rel_path == "primary_category.txt":
            if text not in VALID_MAC_CATEGORIES:
                report.error(f"primary_category.txt: invalid macOS category {text!r}")
        elif rel_path == "review_information/notes.txt":
            if "demo" not in text.lower():
                report.error("review_information/notes.txt: should explain Demo Mode evaluation path")

    report.checks["metadata_char_counts"] = char_counts


def _validate_keywords(text: str, report: ValidationReport) -> None:
    if not text:
        return
    raw_tokens = text.split(",")
    seen: set[str] = set()
    for idx, token in enumerate(raw_tokens):
        if token != token.strip():
            report.error(
                f"keywords.txt: keyword #{idx + 1} ({token!r}) has wasted whitespace around comma"
            )
        cleaned = token.strip().lower()
        if not cleaned:
            report.error(f"keywords.txt: empty keyword token at position {idx + 1}")
            continue
        if cleaned in seen:
            report.error(f"keywords.txt: duplicate keyword {cleaned!r}")
        seen.add(cleaned)


def validate_privacy_manifest(manifest_path: Path, report: ValidationReport) -> None:
    if not manifest_path.is_file():
        report.error(f"Missing privacy manifest template: {manifest_path}")
        return

    try:
        data = plistlib.loads(manifest_path.read_bytes())
    except Exception as exc:  # noqa: BLE001
        report.error(f"{manifest_path.name}: invalid plist XML ({exc})")
        return

    if not isinstance(data, dict):
        report.error(f"{manifest_path.name}: top-level plist object must be a <dict>")
        return

    missing = PRIVACY_TOP_LEVEL_KEYS - set(data.keys())
    extra = set(data.keys()) - PRIVACY_TOP_LEVEL_KEYS
    if missing:
        report.error(f"{manifest_path.name}: missing required keys: {sorted(missing)}")
    if extra:
        report.error(f"{manifest_path.name}: unknown top-level keys: {sorted(extra)}")

    tracking = data.get("NSPrivacyTracking")
    if not isinstance(tracking, bool):
        report.error(f"{manifest_path.name}: NSPrivacyTracking must be a boolean")

    domains = data.get("NSPrivacyTrackingDomains")
    if not isinstance(domains, list) or not all(isinstance(d, str) and d.strip() for d in domains):
        report.error(f"{manifest_path.name}: NSPrivacyTrackingDomains must be an array of non-empty strings")
    elif isinstance(tracking, bool):
        if tracking and not domains:
            report.error(f"{manifest_path.name}: NSPrivacyTracking=true requires at least one tracking domain")
        if not tracking and domains:
            report.error(f"{manifest_path.name}: NSPrivacyTracking=false must have empty NSPrivacyTrackingDomains")

    collected = data.get("NSPrivacyCollectedDataTypes")
    if not isinstance(collected, list):
        report.error(f"{manifest_path.name}: NSPrivacyCollectedDataTypes must be an array")
    else:
        for idx, item in enumerate(collected):
            if not isinstance(item, dict):
                report.error(f"{manifest_path.name}: NSPrivacyCollectedDataTypes[{idx}] must be a dict")
                continue
            if not isinstance(item.get("NSPrivacyCollectedDataType"), str) or not item["NSPrivacyCollectedDataType"]:
                report.error(f"{manifest_path.name}: NSPrivacyCollectedDataTypes[{idx}] missing NSPrivacyCollectedDataType")
            if not isinstance(item.get("NSPrivacyCollectedDataTypeLinked"), bool):
                report.error(f"{manifest_path.name}: NSPrivacyCollectedDataTypes[{idx}] missing boolean NSPrivacyCollectedDataTypeLinked")
            if not isinstance(item.get("NSPrivacyCollectedDataTypeTracking"), bool):
                report.error(f"{manifest_path.name}: NSPrivacyCollectedDataTypes[{idx}] missing boolean NSPrivacyCollectedDataTypeTracking")
            purposes = item.get("NSPrivacyCollectedDataTypePurposes")
            if not isinstance(purposes, list) or not purposes or not all(isinstance(p, str) and p for p in purposes):
                report.error(f"{manifest_path.name}: NSPrivacyCollectedDataTypes[{idx}] must have non-empty NSPrivacyCollectedDataTypePurposes")

    api_types = data.get("NSPrivacyAccessedAPITypes")
    declared_categories: dict[str, list[str]] = {}
    if not isinstance(api_types, list):
        report.error(f"{manifest_path.name}: NSPrivacyAccessedAPITypes must be an array")
    else:
        expected_entry_keys = {"NSPrivacyAccessedAPIType", "NSPrivacyAccessedAPITypeReasons"}
        for idx, entry in enumerate(api_types):
            if not isinstance(entry, dict):
                report.error(f"{manifest_path.name}: NSPrivacyAccessedAPITypes[{idx}] must be a dict")
                continue
            unknown_entry_keys = set(entry.keys()) - expected_entry_keys
            if unknown_entry_keys:
                report.error(
                    f"{manifest_path.name}: NSPrivacyAccessedAPITypes[{idx}] has unknown keys {sorted(unknown_entry_keys)}"
                )
            category = entry.get("NSPrivacyAccessedAPIType")
            reasons = entry.get("NSPrivacyAccessedAPITypeReasons")
            if not isinstance(category, str) or category not in APPROVED_API_REASONS:
                report.error(
                    f"{manifest_path.name}: NSPrivacyAccessedAPITypes[{idx}] has unsupported category {category!r}"
                )
                continue
            if category in declared_categories:
                report.error(f"{manifest_path.name}: duplicate API category {category!r}")
                continue
            if not isinstance(reasons, list) or not reasons or not all(isinstance(r, str) for r in reasons):
                report.error(f"{manifest_path.name}: {category} must declare a non-empty array of reason strings")
                continue
            if len(set(reasons)) != len(reasons):
                report.error(f"{manifest_path.name}: {category} has duplicate reason codes")
            invalid_reasons = [r for r in reasons if r not in APPROVED_API_REASONS[category]]
            if invalid_reasons:
                report.error(
                    f"{manifest_path.name}: {category} has invalid reason code(s): {invalid_reasons}"
                )
            declared_categories[category] = list(reasons)

        ud_reasons = declared_categories.get("NSPrivacyAccessedAPICategoryUserDefaults", [])
        if "CA92.1" not in ud_reasons:
            report.error(
                f"{manifest_path.name}: must declare NSPrivacyAccessedAPICategoryUserDefaults with reason CA92.1"
            )

    report.checks["privacy_manifest"] = {
        "tracking": tracking,
        "collected_data_types": len(collected) if isinstance(collected, list) else -1,
        "accessed_api_categories": declared_categories,
    }


def validate_docs(mac_root: Path, report: ValidationReport) -> None:
    doc_sizes: dict[str, int] = {}
    for rel in REQUIRED_DOCS:
        path = mac_root / rel
        if not path.is_file():
            report.error(f"Missing required doc: {rel}")
            continue
        size = path.stat().st_size
        doc_sizes[rel] = size
        if size == 0:
            report.error(f"Required doc is empty: {rel}")
    report.checks["docs_bytes"] = doc_sizes


def validate_all(mac_root: Path, check_docs: bool = True) -> ValidationReport:
    report = ValidationReport()
    validate_fastlane_config(mac_root, report)
    validate_metadata(mac_root, report)
    validate_privacy_manifest(mac_root / "docs" / "PrivacyInfo.xcprivacy.template", report)
    if check_docs:
        validate_docs(mac_root, report)
    return report


def main(argv: list[str] | None = None) -> int:
    default_root = Path(__file__).resolve().parent.parent
    parser = argparse.ArgumentParser(
        description="Validate Abacus for Mac App Store metadata and PrivacyInfo.xcprivacy template."
    )
    parser.add_argument(
        "--root",
        type=Path,
        default=default_root,
        help="Path to apps/mac directory (default: parent of scripts/)",
    )
    parser.add_argument(
        "--skip-docs",
        action="store_true",
        help="Skip verifying presence of accompanying markdown spec docs.",
    )
    parser.add_argument(
        "--json",
        action="store_true",
        help="Emit machine-readable JSON validation report.",
    )
    args = parser.parse_args(argv)

    report = validate_all(args.root, check_docs=not args.skip_docs)
    if args.json:
        print(
            json.dumps(
                {"ok": report.ok, "errors": report.errors, "checks": report.checks},
                indent=2,
                sort_keys=True,
            )
        )
    elif report.ok:
        counts = report.checks.get("metadata_char_counts", {})
        print(f"OK: validated {len(counts)} metadata files, Fastlane config, and PrivacyInfo.xcprivacy.template")
        for key in ("name.txt", "subtitle.txt", "promotional_text.txt", "keywords.txt", "description.txt"):
            if key in counts:
                _, limit = METADATA_LIMITS[key]
                print(f"  {key}: {counts[key]}/{limit} chars")
    else:
        print(f"FAILED: {len(report.errors)} validation error(s):", file=sys.stderr)
        for err in report.errors:
            print(f"  - {err}", file=sys.stderr)

    return 0 if report.ok else 1


if __name__ == "__main__":
    raise SystemExit(main())
