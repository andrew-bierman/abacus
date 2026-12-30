#!/usr/bin/env python3
"""Validate Abacus Mac App Store release config, entitlements, icons, and workflows."""
from __future__ import annotations

import json
import plistlib
import re
import struct
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PNG_SIGNATURE = b"\x89PNG\r\n\x1a\n"

ALLOWED_ASC_TOP_KEYS = {
    "$comment",
    "bundle_id",
    "version",
    "locale",
    "metadata_doc",
    "metadata",
    "platforms",
    "screenshots_dir",
    "primary_category",
    "secondary_category",
    "content_rights",
    "free_pricing",
    "age_rating",
    "uses_non_exempt_encryption",
    "review",
}

METADATA_LIMITS: dict[str, int] = {
    "subtitle": 30,
    "promotional_text": 170,
    "keywords": 100,
    "description": 4000,
    "whats_new": 4000,
    "review_notes": 4000,
}

REQUIRED_METADATA_FIELDS = (
    "subtitle",
    "promotional_text",
    "keywords",
    "description",
    "copyright",
    "privacy_url",
    "support_url",
)

URL_METADATA_FIELDS = ("privacy_url", "support_url", "marketing_url")

REQUIRED_SANDBOX_ENTITLEMENTS = (
    "com.apple.security.app-sandbox",
    "com.apple.security.network.client",
    "com.apple.security.files.user-selected.read-only",
    "com.apple.security.files.bookmarks.app-scope",
)

FORBIDDEN_ENTITLEMENT_PREFIXES = (
    "com.apple.security.temporary-exception.",
    "com.apple.security.cs.disable-library-validation",
    "com.apple.security.cs.allow-unsigned-executable-memory",
    "com.apple.security.get-task-allow",
)


def png_info(path: Path) -> tuple[int, int, int]:
    """Return (width, height, color_type) from a PNG IHDR chunk without external dependencies."""
    data = path.read_bytes()
    if len(data) < 26 or data[:8] != PNG_SIGNATURE or data[12:16] != b"IHDR":
        raise ValueError(f"Not a valid PNG file: {path}")
    width, height, _bit_depth, color_type = struct.unpack(">IIBB", data[16:26])
    return width, height, color_type


def extract_yaml_target_block(project_text: str, target_name: str) -> str | None:
    """Extract a two-space-indented target block under targets: in XcodeGen project.yml."""
    lines = project_text.splitlines()
    in_targets = False
    start_idx: int | None = None
    header = f"  {target_name}:"
    for idx, line in enumerate(lines):
        if not in_targets:
            if line.strip() == "targets:":
                in_targets = True
            continue
        if line and not line.startswith(" ") and not line.startswith("#"):
            if start_idx is not None:
                return "\n".join(lines[start_idx:idx])
            break
        if start_idx is None:
            if line == header:
                start_idx = idx
        elif re.match(r"^  [A-Za-z0-9_.-]+:\s*$", line):
            return "\n".join(lines[start_idx:idx])
    if start_idx is not None:
        return "\n".join(lines[start_idx:])
    return None


def validate_asc_submit(root: Path) -> list[str]:
    problems: list[str] = []
    asc_path = root / ".github/asc-submit.json"
    if not asc_path.is_file():
        return ["Missing .github/asc-submit.json"]
    try:
        asc = json.loads(asc_path.read_text(encoding="utf-8"))
    except ValueError as err:
        return [f"Invalid JSON in .github/asc-submit.json: {err}"]

    if not isinstance(asc, dict):
        return ["asc-submit.json: root must be a JSON object"]

    unknown_keys = sorted(set(asc.keys()) - ALLOWED_ASC_TOP_KEYS)
    if unknown_keys:
        problems.append(f"asc-submit.json: unknown top-level key(s): {', '.join(unknown_keys)}")

    bundle_id = str(asc.get("bundle_id") or "").strip()
    if not bundle_id:
        problems.append("asc-submit.json: missing bundle_id")
    else:
        project_yml = root / "apps/mac/project.yml"
        if project_yml.is_file():
            mas_block = extract_yaml_target_block(project_yml.read_text(encoding="utf-8"), "AbacusMacAppStore")
            if mas_block is None or f"PRODUCT_BUNDLE_IDENTIFIER: {bundle_id}" not in mas_block:
                problems.append(
                    f"asc-submit.json: bundle_id {bundle_id!r} not found in AbacusMacAppStore target of apps/mac/project.yml"
                )

    version_cfg = asc.get("version")
    version_file = version_cfg.get("file") if isinstance(version_cfg, dict) else version_cfg
    if not isinstance(version_file, str) or not version_file.strip():
        problems.append("asc-submit.json: missing version source")
    else:
        vpath = root / version_file.strip()
        if not vpath.is_file():
            problems.append(f"asc-submit.json: version file not found: {version_file}")
        else:
            versions = sorted(
                set(
                    re.findall(
                        r"""^\s*["']?MARKETING_VERSION["']?\s*[:=]\s*["']?([^"'\s;#$]+)""",
                        vpath.read_text(encoding="utf-8"),
                        flags=re.MULTILINE,
                    )
                )
            )
            if not versions:
                problems.append(f"asc-submit.json: no MARKETING_VERSION found in {version_file}")
            elif len(versions) > 1:
                problems.append(
                    f"asc-submit.json: inconsistent MARKETING_VERSION values in {version_file}: {', '.join(versions)}"
                )

    if not str(asc.get("primary_category") or "").strip():
        problems.append("asc-submit.json: missing primary_category")

    if not str((asc.get("age_rating") or {}).get("preset") or "").strip():
        problems.append("asc-submit.json: missing age_rating.preset")

    platforms = asc.get("platforms")
    if not isinstance(platforms, dict) or "macos" not in platforms:
        problems.append("asc-submit.json: platforms must include 'macos'")

    metadata = asc.get("metadata")
    if not isinstance(metadata, dict):
        problems.append("asc-submit.json: missing metadata object")
    else:
        for field in REQUIRED_METADATA_FIELDS:
            val = metadata.get(field)
            if not isinstance(val, str) or not val.strip():
                problems.append(f"asc-submit.json: metadata.{field} must be a non-empty string")
        for field, limit in METADATA_LIMITS.items():
            val = metadata.get(field)
            if isinstance(val, str) and len(val) > limit:
                problems.append(f"asc-submit.json: metadata.{field} exceeds {limit} chars ({len(val)})")
        for field in URL_METADATA_FIELDS:
            val = metadata.get(field)
            if val is not None and (not isinstance(val, str) or not val.startswith("https://")):
                problems.append(f"asc-submit.json: metadata.{field} must be an https:// URL")

    return problems


def validate_mas_project(root: Path) -> list[str]:
    problems: list[str] = []
    project_yml = root / "apps/mac/project.yml"
    if not project_yml.is_file():
        return ["Missing apps/mac/project.yml"]
    text = project_yml.read_text(encoding="utf-8")

    mas_block = extract_yaml_target_block(text, "AbacusMacAppStore")
    if mas_block is None:
        return ["apps/mac/project.yml: missing AbacusMacAppStore target"]

    required_snippets = (
        ("ENABLE_APP_SANDBOX: YES", "ENABLE_APP_SANDBOX: YES"),
        ("APP_STORE", "APP_STORE compilation condition"),
        ("path: Config/Info-AppStore.plist", "Config/Info-AppStore.plist"),
        ("path: Config/AbacusAppStore.entitlements", "Config/AbacusAppStore.entitlements"),
    )
    for snippet, label in required_snippets:
        if snippet not in mas_block:
            problems.append(f"apps/mac/project.yml: AbacusMacAppStore missing {label}")

    mas_no_comments = "\n".join(line.split("#", 1)[0] for line in mas_block.splitlines())
    if re.search(r"\bSparkle\b", mas_no_comments):
        problems.append("apps/mac/project.yml: AbacusMacAppStore must not depend on Sparkle")
    if "postCompileScripts:" in mas_no_comments or "Helpers/abacus" in mas_no_comments:
        problems.append("apps/mac/project.yml: AbacusMacAppStore must not embed helper binaries")
    if not re.search(r"^  AbacusMacAppStore:\s*$", text.split("schemes:", 1)[-1], flags=re.MULTILINE):
        problems.append("apps/mac/project.yml: missing AbacusMacAppStore scheme")

    return problems


def validate_ios_project(root: Path) -> list[str]:
    problems: list[str] = []
    project_yml = root / "apps/mac/project.yml"
    if not project_yml.is_file():
        return ["Missing apps/mac/project.yml"]
    text = project_yml.read_text(encoding="utf-8")

    ios_block = extract_yaml_target_block(text, "AbacusIOS")
    if ios_block is None:
        return ["apps/mac/project.yml: missing AbacusIOS target"]

    required_snippets = (
        ("platform: iOS", "platform: iOS"),
        ("APP_STORE", "APP_STORE compilation condition"),
        ("path: Config/Info-iOS.plist", "Config/Info-iOS.plist"),
        ("path: Config/AbacusIOS.entitlements", "Config/AbacusIOS.entitlements"),
    )
    for snippet, label in required_snippets:
        if snippet not in ios_block:
            problems.append(f"apps/mac/project.yml: AbacusIOS missing {label}")

    ios_no_comments = "\n".join(line.split("#", 1)[0] for line in ios_block.splitlines())
    if re.search(r"\bSparkle\b", ios_no_comments):
        problems.append("apps/mac/project.yml: AbacusIOS must not depend on Sparkle")
    if "postCompileScripts:" in ios_no_comments or "Helpers/abacus" in ios_no_comments:
        problems.append("apps/mac/project.yml: AbacusIOS must not embed helper binaries")
    if not re.search(r"^  AbacusIOS:\s*$", text.split("schemes:", 1)[-1], flags=re.MULTILINE):
        problems.append("apps/mac/project.yml: missing AbacusIOS scheme")

    return problems


def validate_entitlements(root: Path) -> list[str]:
    problems: list[str] = []
    ent_path = root / "apps/mac/Config/AbacusAppStore.entitlements"
    if not ent_path.is_file():
        return ["Missing apps/mac/Config/AbacusAppStore.entitlements"]
    try:
        plist = plistlib.loads(ent_path.read_bytes())
    except Exception as err:  # noqa: BLE001
        return [f"Invalid plist in apps/mac/Config/AbacusAppStore.entitlements: {err}"]

    if not isinstance(plist, dict):
        return ["apps/mac/Config/AbacusAppStore.entitlements: root must be a dict"]

    for key in REQUIRED_SANDBOX_ENTITLEMENTS:
        if plist.get(key) is not True:
            problems.append(f"AbacusAppStore.entitlements: {key} must be true")

    for key in sorted(plist.keys()):
        if any(key.startswith(prefix) for prefix in FORBIDDEN_ENTITLEMENT_PREFIXES):
            problems.append(f"AbacusAppStore.entitlements: forbidden entitlement {key!r}")

    ios_ent_path = root / "apps/mac/Config/AbacusIOS.entitlements"
    if not ios_ent_path.is_file():
        problems.append("Missing apps/mac/Config/AbacusIOS.entitlements")
    else:
        try:
            ios_plist = plistlib.loads(ios_ent_path.read_bytes())
        except Exception as err:  # noqa: BLE001
            problems.append(f"Invalid plist in apps/mac/Config/AbacusIOS.entitlements: {err}")
        else:
            if not isinstance(ios_plist, dict):
                problems.append("apps/mac/Config/AbacusIOS.entitlements: root must be a dict")
            else:
                for key in sorted(ios_plist.keys()):
                    if any(key.startswith(prefix) for prefix in FORBIDDEN_ENTITLEMENT_PREFIXES):
                        problems.append(f"AbacusIOS.entitlements: forbidden entitlement {key!r}")

    return problems


def _validate_appstore_info_plist(path: Path, label: str) -> list[str]:
    problems: list[str] = []
    if not path.is_file():
        return [f"Missing apps/mac/Config/{label}"]
    try:
        plist = plistlib.loads(path.read_bytes())
    except Exception as err:  # noqa: BLE001
        return [f"Invalid plist in {label}: {err}"]

    if not isinstance(plist, dict):
        return [f"{label}: root must be a dict"]

    if plist.get("ITSAppUsesNonExemptEncryption") is not False:
        problems.append(f"{label}: ITSAppUsesNonExemptEncryption must be false")

    category = plist.get("LSApplicationCategoryType")
    if not isinstance(category, str) or not category.strip():
        problems.append(f"{label}: missing LSApplicationCategoryType")

    for key in sorted(plist.keys()):
        if key.startswith("SU"):
            problems.append(f"{label}: forbidden Sparkle key {key!r}")

    return problems


def validate_info_plist(root: Path) -> list[str]:
    problems = _validate_appstore_info_plist(root / "apps/mac/Config/Info-AppStore.plist", "Info-AppStore.plist")
    problems += _validate_appstore_info_plist(root / "apps/mac/Config/Info-iOS.plist", "Info-iOS.plist")
    return problems


def validate_export_options(root: Path) -> list[str]:
    problems: list[str] = []
    export_plist = root / "apps/mac/Config/ExportOptions-AppStore.plist"
    if not export_plist.is_file():
        return ["Missing apps/mac/Config/ExportOptions-AppStore.plist"]
    try:
        plist = plistlib.loads(export_plist.read_bytes())
    except Exception as err:  # noqa: BLE001
        return [f"Invalid plist in apps/mac/Config/ExportOptions-AppStore.plist: {err}"]

    if not isinstance(plist, dict):
        return ["ExportOptions-AppStore.plist: root must be a dict"]

    if plist.get("method") != "app-store-connect":
        problems.append(f"ExportOptions-AppStore.plist: expected method='app-store-connect', got {plist.get('method')!r}")
    if plist.get("destination") != "upload":
        problems.append(f"ExportOptions-AppStore.plist: expected destination='upload', got {plist.get('destination')!r}")
    if plist.get("signingStyle") != "automatic":
        problems.append(f"ExportOptions-AppStore.plist: expected signingStyle='automatic', got {plist.get('signingStyle')!r}")
    team_id = str(plist.get("teamID") or "").strip()
    if not team_id:
        problems.append("ExportOptions-AppStore.plist: missing teamID")

    return problems


def validate_app_icons(root: Path) -> list[str]:
    problems: list[str] = []
    iconset = root / "apps/mac/Resources/Assets.xcassets/AppIcon.appiconset"
    contents_path = iconset / "Contents.json"
    if not contents_path.is_file():
        return ["Missing apps/mac/Resources/Assets.xcassets/AppIcon.appiconset/Contents.json"]
    try:
        contents = json.loads(contents_path.read_text(encoding="utf-8"))
    except ValueError as err:
        return [f"Invalid JSON in AppIcon Contents.json: {err}"]

    referenced: set[str] = set()
    universal_appearances: set[str] = set()
    mac_1024_present = False

    for entry in contents.get("images", []):
        filename = entry.get("filename")
        if not filename:
            continue
        referenced.add(filename)
        path = iconset / filename
        if not path.is_file():
            problems.append(f"AppIcon missing file referenced by Contents.json: {filename}")
            continue

        size_str = str(entry.get("size") or "")
        match = re.fullmatch(r"(\d+(?:\.\d+)?)x(\d+(?:\.\d+)?)", size_str)
        if not match:
            problems.append(f"AppIcon invalid size {size_str!r} for {filename}")
            continue

        scale_str = str(entry.get("scale") or "1x")
        scale_match = re.fullmatch(r"(\d+)x", scale_str)
        if not scale_match:
            problems.append(f"AppIcon invalid scale {scale_str!r} for {filename}")
            continue
        scale = int(scale_match.group(1))
        expected = (int(float(match.group(1)) * scale), int(float(match.group(2)) * scale))

        try:
            width, height, color_type = png_info(path)
        except ValueError as err:
            problems.append(str(err))
            continue

        if (width, height) != expected:
            problems.append(f"AppIcon {filename}: dimensions {(width, height)} do not match expected {expected}")

        is_universal_1024 = entry.get("idiom") == "universal" and expected == (1024, 1024)
        if is_universal_1024:
            appearances = entry.get("appearances") or []
            if not appearances:
                universal_appearances.add("light")
            else:
                for app_entry in appearances:
                    val = app_entry.get("value")
                    if isinstance(val, str):
                        universal_appearances.add(val)
            if color_type in (4, 6):
                problems.append(
                    f"AppIcon {filename}: 1024x1024 universal icon must be opaque (no alpha channel), got PNG color_type={color_type}"
                )

        if entry.get("idiom") == "mac" and expected == (1024, 1024):
            mac_1024_present = True

    for variant in ("light", "dark", "tinted"):
        if variant not in universal_appearances:
            problems.append(f"AppIcon missing 1024x1024 {variant} universal icon slot")

    if not mac_1024_present:
        problems.append("AppIcon missing 1024x1024 mac icon slot (512x512@2x)")

    for png in sorted(iconset.glob("*.png")):
        if png.name not in referenced:
            problems.append(f"AppIcon unreferenced PNG file: {png.name}")

    return problems


def validate_workflows(root: Path) -> list[str]:
    problems: list[str] = []
    tf_path = root / ".github/workflows/testflight.yml"
    if not tf_path.is_file():
        problems.append("Missing .github/workflows/testflight.yml")
    else:
        tf_text = tf_path.read_text(encoding="utf-8")
        for required, label in (
            ("AbacusMacAppStore", "AbacusMacAppStore scheme"),
            ("apps/mac/Config/ExportOptions-AppStore.plist", "ExportOptions-AppStore.plist path"),
            ("xcode-27", "xcode-27 runner"),
            ("rm -f \"${ASC_KEY_PATH:-}\"", "ASC API key cleanup"),
        ):
            if required not in tf_text:
                problems.append(f"testflight.yml: missing {label}")
        if "sort -V" in tf_text:
            problems.append("testflight.yml: must use numeric Xcode selector instead of 'sort -V'")

    asc_wf = root / ".github/workflows/asc-submit.yml"
    if not asc_wf.is_file():
        problems.append("Missing .github/workflows/asc-submit.yml")
    else:
        asc_text = asc_wf.read_text(encoding="utf-8")
        if "andrew-bierman/.github/.github/workflows/asc-submit.yml@main" not in asc_text:
            problems.append("asc-submit.yml: must call shared andrew-bierman/.github asc-submit.yml@main")
        if "config_path: .github/asc-submit.json" not in asc_text:
            problems.append("asc-submit.yml: must pass config_path: .github/asc-submit.json")

    return problems


def validate_all(root: Path = ROOT) -> list[str]:
    return (
        validate_asc_submit(root)
        + validate_mas_project(root)
        + validate_ios_project(root)
        + validate_entitlements(root)
        + validate_info_plist(root)
        + validate_export_options(root)
        + validate_app_icons(root)
        + validate_workflows(root)
    )


def main(argv: list[str] | None = None) -> int:
    target = Path(argv[1]).resolve() if argv and len(argv) > 1 else ROOT
    problems = validate_all(target)
    if problems:
        for problem in problems:
            print(f"ERROR: {problem}", file=sys.stderr)
        return 1
    print("validate-release-config: OK (asc-submit, project.yml MAS+iOS, entitlements, Info-AppStore, Info-iOS, ExportOptions, AppIcon, workflows)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
