"""A successful process with missing or skipped tests must not count as proof."""

import json
import subprocess
import sys
import unittest
from unittest.mock import patch

from suite_paths import SUITE

with patch.object(sys, "path", [str(SUITE / "tests/integration"), *sys.path]):
    from go_evidence import verified_tests


class CurrentGoEvidenceTests(unittest.TestCase):
    def verify(self, events, code=0):
        stdout = b"\n".join(json.dumps(event).encode() for event in events)
        return verified_tests(subprocess.CompletedProcess([], code, stdout, b"private"), {"pkg": ["TestA"]})

    package = {"Package": "pkg", "Action": "pass"}
    test = {**package, "Test": "TestA"}

    def test_only_expected_names_in_receipt(self):
        output = {"Action": "output", "Output": "private"}
        self.assertEqual(self.verify([output, self.test, self.package]), [
            {"package": "pkg", "test": "TestA", "status": "pass"},
        ])

    def test_requires_exact_test_and_package(self):
        for events in ([], [self.test], [self.package],
                       [{**self.test, "Package": "other"}, self.package],
                       [{**self.test, "Test": "TestA/child"}, self.package]):
            with self.subTest(events=events), self.assertRaises(RuntimeError):
                self.verify(events)

    def test_rejects_skipped_subtests_failures_and_late_errors(self):
        for action in ("skip", "fail", "build-fail"):
            with self.subTest(action=action), self.assertRaises(RuntimeError):
                self.verify([{**self.test, "Test": "TestA/child", "Action": action}, self.test, self.package])
        with self.assertRaises(RuntimeError):
            self.verify([self.test, self.package], code=1)

    def test_empty_targets_or_subtests_cannot_replace_top_level_receipts(self):
        result = subprocess.CompletedProcess([], 0, b"")
        for targets in ({}, {"pkg": []}, {"pkg": ["TestA/sub"]}, {"pkg": ["Test.*"]}):
            with self.subTest(targets=targets), self.assertRaises(ValueError):
                verified_tests(result, targets)

    def test_full_package_keeps_future_tests_and_injects_only_approved_engine_names(self):
        from go_evidence import run_go_checks

        events = [self.test, {**self.test, "Test": "TestFuture"}, self.package]
        result = subprocess.CompletedProcess([], 0, b"\n".join(json.dumps(e).encode() for e in events))
        with patch("go_evidence.isolated_go", return_value=("go", {"HOME": "isolated"})), \
                patch("go_evidence.subprocess.run", return_value=result) as run:
            checks = run_go_checks({"pkg": ["TestA"]}, all_tests=True, engines={
                "HOME": "private", "TOKEN": "hidden", "FPL_VIDEO_ENGINE_PYTHON": "selected",
            })
        self.assertNotIn("-run", run.call_args.args[0])
        self.assertEqual(run.call_args.kwargs["env"], {"HOME": "isolated", "FPL_VIDEO_ENGINE_PYTHON": "selected"})
        self.assertEqual([c["test"] for c in checks], ["TestA"])

    def test_selected_tests_are_anchored_and_missing_second_package_fails(self):
        from go_evidence import run_go_checks

        events = [self.test, self.package, {**self.test, "Package": "other", "Test": "TestB"}]
        result = subprocess.CompletedProcess([], 0, b"\n".join(json.dumps(e).encode() for e in events))
        with patch("go_evidence.isolated_go", return_value=("go", {})), \
                patch("go_evidence.subprocess.run", return_value=result) as run:
            with self.assertRaisesRegex(RuntimeError, "other"):
                run_go_checks({"pkg": ["TestA"], "other": ["TestB"]})
        command = run.call_args.args[0]
        self.assertEqual(command[command.index("-run") + 1], "^(TestA|TestB)$")
