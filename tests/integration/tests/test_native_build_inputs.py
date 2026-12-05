"""Pinned provider sources and explicit offline dependencies must not drift."""

import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))
from build_native_connectors import archive, node_dependencies
from go_sources import PROVIDERS, snapshot_go_sources, validate_source_revisions


class NativeBuildInputsTest(unittest.TestCase):
    def test_revisions_reject_partial_and_non_mapping_input(self):
        valid = dict.fromkeys(PROVIDERS, "a" * 40)
        validate_source_revisions(valid)
        for invalid in [
            [],
            "a",
            1,
            {},
            {**valid, "extra": "a" * 40},
            {**valid, "fpl-core": None},
            {**valid, "fpl-core": "HEAD"},
        ]:
            with (
                self.subTest(invalid=type(invalid).__name__),
                self.assertRaises(ValueError),
            ):
                validate_source_revisions(invalid)

    def test_fixed_tuple_archives_original_code_and_ui_pin_after_head_advances(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            revisions = {}
            for name in PROVIDERS:
                repo = root / "repos" / name
                repo.mkdir(parents=True)
                self.git(repo, "init", "-q")
                (repo / "source.go").write_text("package source // original A\n")
                if name == "fpl-core":
                    speech = repo / "engines/local-speech/qwen"
                    speech.mkdir(parents=True)
                    (speech / "worker.py").write_text("# pinned speech worker A\n")
                (repo / "fpl-core.lock.json").write_text(
                    '{"revision":"original-ui-A"}\n'
                )
                self.git(repo, "add", ".")
                self.git(repo, "commit", "-qm", "original A")
                revisions[name] = self.git(repo, "rev-parse", "HEAD").strip()
                (repo / "source.go").write_text("package source // newer B\n")
                if name == "fpl-core":
                    (speech / "worker.py").write_text("# newer speech worker B\n")
                (repo / "fpl-core.lock.json").write_text('{"revision":"newer-ui-B"}\n')
                self.git(repo, "add", ".")
                self.git(repo, "commit", "-qm", "newer B")
            target = root / "snapshot"
            self.assertEqual(snapshot_go_sources(root, target, revisions), revisions)
            for name in PROVIDERS:
                self.assertIn("original A", (target / name / "source.go").read_text())
            self.assertEqual(
                (target / "fpl-core/engines/local-speech/qwen/worker.py").read_text(),
                "# pinned speech worker A\n",
            )
            full = root / "connector-source"
            archive(root / "repos" / "video-editor", revisions["video-editor"], full)
            self.assertEqual(
                json.loads((full / "fpl-core.lock.json").read_text())["revision"],
                "original-ui-A",
            )

    def test_integrated_toolkit_uses_core_revision_without_legacy_checkout(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for name in PROVIDERS:
                if name == "fpl-kit":
                    continue
                repo = root / "repos" / name
                repo.mkdir(parents=True)
                self.git(repo, "init", "-q")
                (repo / "source.go").write_text("package example\n")
                if name == "fpl-core":
                    for module in ("packages/go/toolkit", "compat/go/fpl-kit"):
                        (repo / module).mkdir(parents=True)
                        (repo / module / "go.mod").write_text("module example.test/toolkit\n")
                    (repo / "contracts").mkdir()
                    (repo / "contracts/http.json").write_text("{}")
                    (repo / "go.mod").write_text(
                        "module github.com/future-props-lab/fpl-core\nrequire (\n"
                        " github.com/future-props-lab/fpl-core/packages/go/toolkit v0.1.0\n)\n"
                    )
                self.git(repo, "add", ".")
                self.git(repo, "commit", "-qm", "fixture")
            checkout = root / "snapshot"
            revisions = snapshot_go_sources(root, checkout)
            self.assertEqual(revisions["fpl-core"], revisions["fpl-kit"])
            self.assertTrue((checkout / "fpl-core/compat/go/fpl-kit/go.mod").is_file())
            self.assertIn("./fpl-core/packages/go/toolkit", (checkout / "go.work").read_text())
            bad = {**revisions, "fpl-kit": "0" * 40}
            with self.assertRaisesRegex(ValueError, "same snapshot"):
                snapshot_go_sources(root, root / "bad-snapshot", bad)

    def test_explicit_node_input_records_versions_and_refuses_missing_dependency(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source, target, dependencies = (
                root / "fpl-core",
                root / "target",
                root / "offline",
            )
            for path in [source, target, dependencies]:
                path.mkdir()
            (target / "package.json").write_text('{"dependencies":{"fixture":"1.2.3"}}')
            with patch.dict(
                os.environ, {"FPL_CORE_NODE_DEPENDENCIES": str(dependencies)}
            ):
                with self.assertRaisesRegex(
                    ValueError, "Missing explicit Core Node dependency"
                ):
                    node_dependencies(target, source)
                self.assertFalse((target / "node_modules").exists())
                package = dependencies / "fixture"
                package.mkdir()
                (package / "package.json").write_text(
                    '{"name":"fixture","version":"1.2.3"}'
                )
                node_dependencies(target, source)
                self.assertEqual(
                    (target / "node_modules").resolve(), dependencies.resolve()
                )
                receipt = json.loads(
                    (target / "node-dependency-inputs.json").read_text()
                )
                self.assertEqual(receipt["fixture"]["version"], "1.2.3")
                self.assertEqual(Path(receipt["fixture"]["path"]), package.resolve())

    @staticmethod
    def git(repo, *args):
        return subprocess.check_output(
            [
                "git",
                "-c",
                "user.name=Native Fixture",
                "-c",
                "user.email=native-fixture@example.invalid",
                *args,
            ],
            cwd=repo,
            text=True,
        )


if __name__ == "__main__":
    unittest.main()
