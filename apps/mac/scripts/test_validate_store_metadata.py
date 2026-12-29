#!/usr/bin/env python3
"""Unit tests for validate_store_metadata.py (stdlib unittest only)."""

from __future__ import annotations

import io
import json
import plistlib
import shutil
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path

import validate_store_metadata as validator


REPO_MAC_ROOT = Path(__file__).resolve().parent.parent


def _copy_valid_fixture(dest: Path) -> Path:
    shutil.copytree(REPO_MAC_ROOT / "fastlane", dest / "fastlane")
    shutil.copytree(REPO_MAC_ROOT / "docs", dest / "docs")
    return dest


class StoreMetadataValidatorTests(unittest.TestCase):
    def test_repo_tree_passes_validation(self) -> None:
        report = validator.validate_all(REPO_MAC_ROOT)
        self.assertTrue(report.ok, f"Unexpected validation errors: {report.errors}")
        counts = report.checks["metadata_char_counts"]
        self.assertEqual(set(counts.keys()), set(validator.METADATA_LIMITS.keys()))
        self.assertLessEqual(counts["name.txt"], 30)
        self.assertLessEqual(counts["subtitle.txt"], 30)
        self.assertLessEqual(counts["keywords.txt"], 100)
        self.assertLessEqual(counts["promotional_text.txt"], 170)
        self.assertLessEqual(counts["description.txt"], 4000)

    def test_cli_json_output_and_exit_code(self) -> None:
        buf = io.StringIO()
        with redirect_stdout(buf):
            rc = validator.main(["--root", str(REPO_MAC_ROOT), "--json"])
        self.assertEqual(rc, 0)
        payload = json.loads(buf.getvalue())
        self.assertTrue(payload["ok"])
        self.assertEqual(payload["errors"], [])
        self.assertEqual(
            payload["checks"]["privacy_manifest"]["accessed_api_categories"],
            {"NSPrivacyAccessedAPICategoryUserDefaults": ["CA92.1"]},
        )

    def test_missing_required_metadata_file_fails(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = _copy_valid_fixture(Path(td) / "mac")
            (root / "fastlane" / "metadata" / "en-US" / "subtitle.txt").unlink()
            report = validator.validate_all(root)
            self.assertFalse(report.ok)
            self.assertTrue(any("subtitle.txt" in e for e in report.errors))

    def test_character_limit_overflows_fail(self) -> None:
        cases = [
            ("name.txt", "A" * 31),
            ("subtitle.txt", "B" * 31),
            ("promotional_text.txt", "C" * 171),
            ("keywords.txt", ",".join(f"kw{i}" for i in range(30))),
            ("description.txt", "D" * 4001),
            ("release_notes.txt", "E" * 4001),
        ]
        for rel, value in cases:
            with self.subTest(field=rel), tempfile.TemporaryDirectory() as td:
                root = _copy_valid_fixture(Path(td) / "mac")
                (root / "fastlane" / "metadata" / "en-US" / rel).write_text(value + "\n", encoding="utf-8")
                report = validator.validate_all(root)
                self.assertFalse(report.ok, f"Expected overflow failure for {rel}")
                self.assertTrue(any(rel in e and "exceeds" in e for e in report.errors), report.errors)

    def test_canonical_urls_enforced(self) -> None:
        for rel, bad_url in (
            ("privacy_url.txt", "https://biermancollective.com/wrong"),
            ("support_url.txt", "https://github.com/andrew-bierman/abacus"),
            ("marketing_url.txt", "http://andrew-bierman.github.io/abacus/"),
        ):
            with self.subTest(field=rel), tempfile.TemporaryDirectory() as td:
                root = _copy_valid_fixture(Path(td) / "mac")
                (root / "fastlane" / "metadata" / "en-US" / rel).write_text(bad_url + "\n", encoding="utf-8")
                report = validator.validate_all(root)
                self.assertFalse(report.ok)
                self.assertTrue(any(rel in e for e in report.errors), report.errors)

    def test_keywords_hygiene_rejects_duplicates_spaces_and_empty_tokens(self) -> None:
        for bad in ("agents,tasks,agents", "agents, tasks", "agents,,tasks"):
            with self.subTest(keywords=bad), tempfile.TemporaryDirectory() as td:
                root = _copy_valid_fixture(Path(td) / "mac")
                (root / "fastlane" / "metadata" / "en-US" / "keywords.txt").write_text(bad + "\n", encoding="utf-8")
                report = validator.validate_all(root)
                self.assertFalse(report.ok)
                self.assertTrue(any("keywords.txt" in e for e in report.errors), report.errors)

    def test_invalid_category_and_placeholder_text_fail(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = _copy_valid_fixture(Path(td) / "mac")
            meta = root / "fastlane" / "metadata" / "en-US"
            (meta / "primary_category.txt").write_text("NOT_A_CATEGORY\n", encoding="utf-8")
            (meta / "release_notes.txt").write_text("TODO: fill in notes later\n", encoding="utf-8")
            report = validator.validate_all(root)
            self.assertFalse(report.ok)
            self.assertTrue(any("primary_category.txt" in e for e in report.errors))
            self.assertTrue(any("placeholder" in e for e in report.errors))

    def test_bidi_and_control_characters_rejected(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = _copy_valid_fixture(Path(td) / "mac")
            meta = root / "fastlane" / "metadata" / "en-US"
            (meta / "subtitle.txt").write_text("Every Agent\u202eTask\n", encoding="utf-8")
            report = validator.validate_all(root)
            self.assertFalse(report.ok)
            self.assertTrue(any("control/format" in e for e in report.errors))

    def test_privacy_manifest_rejects_malformed_xml(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = _copy_valid_fixture(Path(td) / "mac")
            (root / "docs" / "PrivacyInfo.xcprivacy.template").write_text("<plist><broken>", encoding="utf-8")
            report = validator.validate_all(root)
            self.assertFalse(report.ok)
            self.assertTrue(any("invalid plist XML" in e for e in report.errors))

    def test_privacy_manifest_rejects_mismatched_reason_and_unknown_keys(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = _copy_valid_fixture(Path(td) / "mac")
            bad_plist = {
                "NSPrivacyTracking": False,
                "NSPrivacyTrackingDomains": [],
                "NSPrivacyCollectedDataTypes": [],
                "NSPrivacyAccessedAPITypes": [
                    {
                        "NSPrivacyAccessedAPIType": "NSPrivacyAccessedAPICategoryUserDefaults",
                        "NSPrivacyAccessedAPITypeReasons": ["35F9.1"],  # SystemBootTime code under UserDefaults!
                    }
                ],
                "UnknownKey": True,
            }
            (root / "docs" / "PrivacyInfo.xcprivacy.template").write_bytes(plistlib.dumps(bad_plist))
            report = validator.validate_all(root)
            self.assertFalse(report.ok)
            self.assertTrue(any("invalid reason code" in e for e in report.errors), report.errors)
            self.assertTrue(any("unknown top-level keys" in e for e in report.errors), report.errors)

    def test_privacy_manifest_rejects_tracking_domain_mismatch(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = _copy_valid_fixture(Path(td) / "mac")
            bad_plist = {
                "NSPrivacyTracking": False,
                "NSPrivacyTrackingDomains": ["tracker.example.net"],
                "NSPrivacyCollectedDataTypes": [],
                "NSPrivacyAccessedAPITypes": [
                    {
                        "NSPrivacyAccessedAPIType": "NSPrivacyAccessedAPICategoryUserDefaults",
                        "NSPrivacyAccessedAPITypeReasons": ["CA92.1"],
                    }
                ],
            }
            (root / "docs" / "PrivacyInfo.xcprivacy.template").write_bytes(plistlib.dumps(bad_plist))
            report = validator.validate_all(root)
            self.assertFalse(report.ok)
            self.assertTrue(any("NSPrivacyTrackingDomains" in e for e in report.errors), report.errors)

    def test_deliverfile_requires_safe_non_submitting_defaults(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = _copy_valid_fixture(Path(td) / "mac")
            (root / "fastlane" / "Deliverfile").write_text(
                'platform("osx")\napp_identifier("com.andrewbierman.abacus")\nsubmit_for_review(true)\n',
                encoding="utf-8",
            )
            err_buf = io.StringIO()
            with redirect_stderr(err_buf):
                rc = validator.main(["--root", str(root)])
            self.assertEqual(rc, 1)
            self.assertIn("submit_for_review(false)", err_buf.getvalue())


if __name__ == "__main__":
    unittest.main()
