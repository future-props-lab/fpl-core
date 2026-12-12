"""Only complete, successful TAP summaries can prove provider protocol coverage."""

import subprocess
import sys
import unittest
from unittest.mock import patch

from suite_paths import SUITE

with patch.object(sys, "path", [str(SUITE / "tests/integration"), *sys.path]):
    from node_evidence import verified_tap


class ProtocolEvidenceTests(unittest.TestCase):
    summary = b"# tests 6\n# pass 6\n# fail 0\n# cancelled 0\n# skipped 0\n# todo 0\n"

    def count(self, output, minimum=1, code=0):
        return verified_tap(subprocess.CompletedProcess([], code, output, b"private"), minimum)

    def test_receipt_exposes_count_only(self):
        self.assertEqual(self.count(b"# private diagnostics\n" + self.summary, 6), 6)
        self.assertEqual(self.count(self.summary.decode()), 6)

    def test_empty_selection_or_duplicate_summary_is_not_evidence(self):
        for invalid in [b"", self.summary.replace(b" 6", b" 0"), self.summary * 2,
                        self.summary.split(b"# skipped")[0], self.summary.replace(b"pass 6", b"pass 5")]:
            with self.subTest(invalid=invalid), self.assertRaises(RuntimeError):
                self.count(invalid)
        for minimum in (0, 7):
            with self.assertRaises(RuntimeError):
                self.count(self.summary, minimum)

    def test_rejects_all_non_passing_results_and_late_process_error(self):
        for name in (b"fail", b"skipped", b"cancelled", b"todo"):
            with self.subTest(name=name), self.assertRaises(RuntimeError):
                self.count(self.summary.replace(name + b" 0", name + b" 1"))
        with self.assertRaises(RuntimeError) as error:
            self.count(self.summary, code=1)
        self.assertNotIn("private", str(error.exception))
