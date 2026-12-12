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
from build_inputs import archive, node_dependencies, web_dependencies
from build_native_connectors import assert_same_inputs
from go_sources import PROVIDERS, snapshot_go_sources, validate_source_revisions, write_go_workspace


class NativeBuildInputsTest(unittest.TestCase):
    def test_web_only_archive_does_not_require_host_connector_modules(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            target = root / "workshop"
            selected = target / ".runtime/core-source"
            selected.mkdir(parents=True)
            node_dependencies(target, root / "web-only")
            self.assertEqual((target / "node_modules/@dsh-plugin-fpl/dsh-core").resolve(),
                             selected.resolve())

    def test_archived_connector_uses_the_selected_runtime_even_with_a_local_checkout(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            target, source = root / "source tree", root / "developer checkout"
            target.mkdir()
            (target / "package.json").write_text(json.dumps({
                "devDependencies": {"@dsh-plugin-fpl/dsh-core": "link:.runtime/core-source"}
            }))
            installed = source / "node_modules"
            local = installed / "@dsh-plugin-fpl/dsh-core"
            local.mkdir(parents=True)
            (local / "index.mjs").write_text("working tree")
            (installed / "esbuild").mkdir()
            (installed / "@deepseek-ai").mkdir()
            selected = target / ".runtime/core-source"
            selected.mkdir(parents=True)
            (selected / "index.mjs").write_text("chosen commit")

            node_dependencies(target, source)
            modules = target / "node_modules"
            self.assertEqual((modules / "@dsh-plugin-fpl/dsh-core").resolve(), selected)
            self.assertEqual((modules / "@dsh-plugin-fpl/dsh-core/index.mjs").read_text(), "chosen commit")
            for dependency in ("esbuild", "@deepseek-ai"):
                self.assertEqual((modules / dependency).resolve(), installed / dependency)
            self.assertEqual((local / "index.mjs").read_text(), "working tree")

    def test_design_packages_come_from_selected_core_not_installed_copy(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            core, app, source = root / "core", root / "app", root / "source"
            installed = source / "web/node_modules/@fpl/navigation"
            installed.mkdir(parents=True)
            (installed / "index.js").write_text("working tree")
            (app / "web").mkdir(parents=True)
            (app / "web/package.json").write_text(json.dumps({"dependencies": {
                "@fpl/" + name: "file:../.runtime/core-source/packages/js/design/" + name
                for name in ("navigation", "assistant-runtime", "account-ui", "controls")
            }}))
            (core / "packages/js/core-ui").mkdir(parents=True)
            package = core / "packages/js/design/navigation"
            (package / "node_modules").mkdir(parents=True)
            (package / "index.js").write_text("pinned")
            for name in ("assistant-runtime", "account-ui", "controls"):
                module = package.parent / name
                module.mkdir()
                (module / "index.ts").write_text(name)
            web_dependencies(app, source, core)
            for name in ("assistant-runtime", "account-ui", "controls"):
                entry = app / "web/node_modules/@fpl" / name / "index.ts"
                self.assertEqual(entry.read_text(), name)
            selected = app / "web/node_modules/@fpl/navigation"
            self.assertEqual((selected / "index.js").read_text(), "pinned")
            self.assertFalse((selected / "node_modules").exists())

    def test_core_design_sources_resolve_the_selected_controls_and_external_deps(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source, target = root / "fpl-core", root / "core snapshot"
            installed = source / "web/node_modules"
            (installed / "@fpl/controls").mkdir(parents=True)
            (installed / "@fpl/controls/selected.css").write_text("working tree")
            (installed / "react").mkdir()
            (installed / "react/package.json").write_text('{"version":"19.0.0"}')
            (target / "web").mkdir(parents=True)
            (target / "web/package.json").write_text(json.dumps({
                "dependencies": {"@fpl/controls": "workspace:*", "react": "^19"},
            }))
            package = target / "packages/js/design/controls"
            package.mkdir(parents=True)
            (package / "package.json").write_text('{"name":"@fpl/controls"}')
            (package / "selected.css").write_text("selected")
            named = target / "packages/js/runtime/desktop"
            named.mkdir(parents=True)
            (named / "package.json").write_text('{"name":"@fpl/desktop-runtime"}')
            with patch.dict(os.environ, {"FPL_CORE_WEB_DEPENDENCIES": str(installed)}):
                web_dependencies(target, source)
            for prefix in ("web", "packages/js"):
                modules = target / prefix / "node_modules"
                self.assertEqual((modules / "@fpl/controls/selected.css").read_text(), "selected")
                self.assertEqual((modules / "@fpl/desktop-runtime").resolve(), named.resolve())
                self.assertEqual((modules / "react").resolve(), (installed / "react").resolve())
            self.assertEqual((installed / "@fpl/controls/selected.css").read_text(), "working tree")
            self.assertEqual(list(json.loads((target / "web-dependency-inputs.json").read_text())), ["react"])

    def test_connector_checks_core_pin_but_allows_metadata_only_commit(self):
        with tempfile.TemporaryDirectory() as directory:
            repo = Path(directory)
            self.git(repo, "init", "-q")
            (repo / "web").mkdir()
            entry = repo / "web/index.ts"
            entry.write_text("selected")
            self.git(repo, "add", ".")
            self.git(repo, "commit", "-qm", "A")
            pin = self.git(repo, "rev-parse", "HEAD").strip()
            (repo / "tests/integration").mkdir(parents=True)
            (repo / "tests/integration/workshops.lock.json").write_text("{}")
            self.git(repo, "add", ".")
            self.git(repo, "commit", "-qm", "B")
            selected = self.git(repo, "rev-parse", "HEAD").strip()
            assert_same_inputs(repo, pin, selected, "app")
            entry.write_text("changed")
            self.git(repo, "commit", "-qam", "C")
            with self.assertRaisesRegex(ValueError, "differ from its pin"):
                assert_same_inputs(repo, pin, self.git(repo, "rev-parse", "HEAD").strip(), "app")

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
                if name != "fpl-core":
                    (repo / "go.mod").write_text(f"module {name}\nrequire github.com/future-props-lab/fpl-core v0.6.7\n")
                if name == "fpl-core":
                    (repo / "go.mod").write_text("module github.com/future-props-lab/fpl-core\n\ngo 1.27.4\nrequire (\n github.com/future-props-lab/fpl-core/packages/go/toolkit v0.0.0-20261205172218-891e4f3d371d\n)\n")
                    (repo / "packages/go/toolkit").mkdir(parents=True)
                    (repo / "packages/go/toolkit/go.mod").write_text("module github.com/future-props-lab/fpl-core/packages/go/toolkit\ngo 1.27.4\n")
                    (repo / "contracts").mkdir()
                    (repo / "contracts/README.md").write_text("# Public contracts\n")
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
            self.assertIn("fpl-core v0.6.7 => ./fpl-core", (target / "go.work").read_text())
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

    def test_prepared_and_snapshot_workspaces_follow_the_selected_versions(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            sources = root / "repos"
            core = sources / "fpl-core"
            toolkit = core / "packages/go/toolkit"
            toolkit.mkdir(parents=True)
            (toolkit / "go.mod").write_text("module github.com/future-props-lab/fpl-core/packages/go/toolkit\n")
            (core / "go.mod").write_text("go 1.30.2\nrequire github.com/future-props-lab/fpl-core/packages/go/toolkit v0.4.5\n")
            for app in ("visual-workshop", "audio-annotation"):
                (sources / app).mkdir()
                (sources / app / "go.mod").write_text("require (\n github.com/future-props-lab/fpl-core v0.8.1 // fixed\n)\n")
            modules = ["visual-workshop", "audio-annotation", "fpl-core", "non-go-connector"]
            write_go_workspace(root, sources, modules)
            write_go_workspace(sources, sources, modules)
            prepared = (root / "go.work").read_text()
            self.assertIn("go 1.30.2", prepared)
            self.assertIn("toolkit v0.4.5 => ./repos/fpl-core/packages/go/toolkit", prepared)
            self.assertNotIn("non-go-connector", prepared)
            self.assertEqual(prepared.replace("./repos/", "./"), (sources / "go.work").read_text())
            (sources / "audio-annotation/go.mod").write_text("require github.com/future-props-lab/fpl-core v0.7.1\n")
            with self.assertRaisesRegex(ValueError, "Expected one pinned"):
                write_go_workspace(root, sources, modules)
            self.assertEqual((root / "go.work").read_text(), prepared)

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
