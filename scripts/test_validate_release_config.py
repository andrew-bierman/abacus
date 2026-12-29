"""Unit tests for scripts/validate-release-config.py."""
from __future__ import annotations

import importlib.util
import json
import plistlib
import shutil
import struct
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SCRIPT_PATH = ROOT / "scripts/validate-release-config.py"


def load_validator():
    spec = importlib.util.spec_from_file_location("validate_release_config", SCRIPT_PATH)
    assert spec is not None and spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def make_png_header(width: int, height: int, color_type: int) -> bytes:
    """Minimal valid PNG signature + IHDR chunk sufficient for png_info()."""
    ihdr_data = struct.pack(">IIBBBBB", width, height, 8, color_type, 0, 0, 0)
    return b"\x89PNG\r\n\x1a\n" + struct.pack(">I", len(ihdr_data)) + b"IHDR" + ihdr_data + b"\x00\x00\x00\x00"


class ValidateReleaseConfigTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.validator = load_validator()

    def _copy_fixture_tree(self) -> Path:
        tmp = Path(tempfile.mkdtemp(prefix="abacus-release-qa-"))
        self.addCleanup(shutil.rmtree, tmp, ignore_errors=True)
        for rel in (
            ".github/asc-submit.json",
            ".github/workflows/testflight.yml",
            ".github/workflows/asc-submit.yml",
            "apps/mac/project.yml",
            "apps/mac/Config/AbacusAppStore.entitlements",
            "apps/mac/Config/AbacusIOS.entitlements",
            "apps/mac/Config/Info-AppStore.plist",
            "apps/mac/Config/Info-iOS.plist",
            "apps/mac/Config/ExportOptions-AppStore.plist",
        ):
            src = ROOT / rel
            dst = tmp / rel
            dst.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(src, dst)
        shutil.copytree(
            ROOT / "apps/mac/Resources/Assets.xcassets/AppIcon.appiconset",
            tmp / "apps/mac/Resources/Assets.xcassets/AppIcon.appiconset",
        )
        return tmp

    def test_repo_passes_validation(self) -> None:
        problems = self.validator.validate_all(ROOT)
        self.assertEqual(problems, [])

    def test_rejects_bundle_id_mismatch(self) -> None:
        tmp = self._copy_fixture_tree()
        asc_path = tmp / ".github/asc-submit.json"
        asc = json.loads(asc_path.read_text(encoding="utf-8"))
        asc["bundle_id"] = "com.example.wrong"
        asc_path.write_text(json.dumps(asc), encoding="utf-8")

        problems = self.validator.validate_asc_submit(tmp)
        self.assertTrue(any("bundle_id" in p for p in problems), problems)

    def test_rejects_subtitle_over_asc_limit(self) -> None:
        tmp = self._copy_fixture_tree()
        asc_path = tmp / ".github/asc-submit.json"
        asc = json.loads(asc_path.read_text(encoding="utf-8"))
        asc["metadata"]["subtitle"] = "x" * 31
        asc_path.write_text(json.dumps(asc), encoding="utf-8")

        problems = self.validator.validate_asc_submit(tmp)
        self.assertTrue(any("subtitle" in p and "30" in p for p in problems), problems)

    def test_rejects_non_https_privacy_url(self) -> None:
        tmp = self._copy_fixture_tree()
        asc_path = tmp / ".github/asc-submit.json"
        asc = json.loads(asc_path.read_text(encoding="utf-8"))
        asc["metadata"]["privacy_url"] = "http://example.com/privacy"
        asc_path.write_text(json.dumps(asc), encoding="utf-8")

        problems = self.validator.validate_asc_submit(tmp)
        self.assertTrue(any("privacy_url" in p for p in problems), problems)

    def test_rejects_sparkle_in_mas_target(self) -> None:
        tmp = self._copy_fixture_tree()
        proj = tmp / "apps/mac/project.yml"
        text = proj.read_text(encoding="utf-8").replace(
            "      - package: AbacusMac\n        product: AbacusKit\n    info:\n      path: Config/Info-AppStore.plist",
            "      - package: AbacusMac\n        product: AbacusKit\n      - package: Sparkle\n        product: Sparkle\n    info:\n      path: Config/Info-AppStore.plist",
        )
        proj.write_text(text, encoding="utf-8")

        problems = self.validator.validate_mas_project(tmp)
        self.assertTrue(any("Sparkle" in p for p in problems), problems)

    def test_rejects_missing_sandbox_entitlement_and_temporary_exception(self) -> None:
        tmp = self._copy_fixture_tree()
        ent_path = tmp / "apps/mac/Config/AbacusAppStore.entitlements"
        plist = plistlib.loads(ent_path.read_bytes())
        plist["com.apple.security.app-sandbox"] = False
        plist["com.apple.security.temporary-exception.files.home-relative-path.read-only"] = ["/"]
        ent_path.write_bytes(plistlib.dumps(plist))

        problems = self.validator.validate_entitlements(tmp)
        self.assertTrue(any("app-sandbox" in p for p in problems), problems)
        self.assertTrue(any("temporary-exception" in p for p in problems), problems)

    def test_rejects_sparkle_key_in_info_appstore(self) -> None:
        tmp = self._copy_fixture_tree()
        info_path = tmp / "apps/mac/Config/Info-AppStore.plist"
        plist = plistlib.loads(info_path.read_bytes())
        plist["SUFeedURL"] = "https://example.com/appcast.xml"
        info_path.write_bytes(plistlib.dumps(plist))

        problems = self.validator.validate_info_plist(tmp)
        self.assertTrue(any("SUFeedURL" in p for p in problems), problems)

    def test_rejects_bad_export_options_method(self) -> None:
        tmp = self._copy_fixture_tree()
        exp_path = tmp / "apps/mac/Config/ExportOptions-AppStore.plist"
        plist = plistlib.loads(exp_path.read_bytes())
        plist["method"] = "developer-id"
        exp_path.write_bytes(plistlib.dumps(plist))

        problems = self.validator.validate_export_options(tmp)
        self.assertTrue(any("app-store-connect" in p for p in problems), problems)

    def test_rejects_alpha_channel_and_orphan_icon(self) -> None:
        tmp = self._copy_fixture_tree()
        iconset = tmp / "apps/mac/Resources/Assets.xcassets/AppIcon.appiconset"
        (iconset / "AppIcon-ios-1024.png").write_bytes(make_png_header(1024, 1024, color_type=6))
        (iconset / "orphan.png").write_bytes(make_png_header(1024, 1024, color_type=2))

        problems = self.validator.validate_app_icons(tmp)
        self.assertTrue(any("opaque" in p for p in problems), problems)
        self.assertTrue(any("unreferenced" in p for p in problems), problems)

    def test_rejects_sort_v_in_testflight_workflow(self) -> None:
        tmp = self._copy_fixture_tree()
        tf = tmp / ".github/workflows/testflight.yml"
        tf.write_text(tf.read_text(encoding="utf-8") + "\n# sort -V\n", encoding="utf-8")

        problems = self.validator.validate_workflows(tmp)
        self.assertTrue(any("sort -V" in p for p in problems), problems)

    def test_rejects_sparkle_in_ios_target(self) -> None:
        tmp = self._copy_fixture_tree()
        proj = tmp / "apps/mac/project.yml"
        text = proj.read_text(encoding="utf-8").replace(
            "      - package: AbacusMac\n        product: AbacusKit\n    info:\n      path: Config/Info-iOS.plist",
            "      - package: AbacusMac\n        product: AbacusKit\n      - package: Sparkle\n        product: Sparkle\n    info:\n      path: Config/Info-iOS.plist",
        )
        proj.write_text(text, encoding="utf-8")

        problems = self.validator.validate_ios_project(tmp)
        self.assertTrue(any("Sparkle" in p for p in problems), problems)

    def test_rejects_sparkle_key_in_info_ios(self) -> None:
        tmp = self._copy_fixture_tree()
        info_path = tmp / "apps/mac/Config/Info-iOS.plist"
        plist = plistlib.loads(info_path.read_bytes())
        plist["SUFeedURL"] = "https://example.com/appcast.xml"
        info_path.write_bytes(plistlib.dumps(plist))

        problems = self.validator.validate_info_plist(tmp)
        self.assertTrue(any("Info-iOS.plist" in p and "SUFeedURL" in p for p in problems), problems)


if __name__ == "__main__":
    unittest.main()
