"""Fixture inputs, engine isolation and receipts without a service, launcher or browser."""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

from suite_paths import SUITE

with patch.object(sys, "path", [str(SUITE / "scripts"), *sys.path]):
    import go_page_fixture as pages
    from build_page_frontends import web_files
    from go_environment import acceptance_root


class BrowserFixtureTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="browser fixture ")
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        (self.root / "repos/fpl-core").mkdir(parents=True)
        (self.root / "go.work").write_text("go 1.24.0\n")
        self.script = self.root / "engine.py"
        self.script.write_text("# synthetic engine\n")
        self.python = self.root / "python"
        for program in (self.python, self.root / "ffmpeg", self.root / "ffprobe"):
            program.write_text("#!/bin/sh\nexit 9\n")
            program.chmod(0o700)
        self.media = {
            "FPL_TEST_MEDIA_ENGINE_PYTHON": str(self.python),
            "FPL_TEST_MEDIA_ENGINE_SCRIPT": str(self.script),
            "FPL_TEST_MEDIA_TOOL_DIRECTORY": str(self.root),
        }
        self.video = {
            "FPL_TEST_VIDEO_ENGINE_PYTHON": str(self.python),
            "FPL_TEST_VIDEO_ENGINE_SCRIPT": str(self.script),
            "FPL_TEST_VIDEO_ENGINE_TOOL_DIRECTORY": str(self.root),
            "FPL_TEST_VIDEO_MEDIA_ENGINE_SCRIPT": str(self.script),
            "FPL_TEST_VIDEO_EXPORT_ENGINE_SCRIPT": str(self.script),
        }

    def fixture(self, env, *, committed=False):
        class SyntheticFixture(pages.Fixture):
            workspace = self.root

        with patch.dict(os.environ, {"FPL_GO": str(self.python), **env}, clear=True):
            fixture = SyntheticFixture(["video-editor"], runtime_parent=self.root, committed_web=committed)
        self.addCleanup(fixture.close)
        return fixture

    def test_combination_directory_selection(self):
        nested = self.root / "repos/fpl-core/tests/integration"
        with patch.dict(os.environ, {}, clear=True):
            self.assertEqual(acceptance_root(nested), self.root)
            self.assertEqual(acceptance_root(self.root), self.root)
            os.environ["FPL_ACCEPTANCE_ROOT"] = str(self.root)
            self.assertEqual(acceptance_root(self.root / "other"), self.root)
            for invalid in ("", ".", str(nested)):
                os.environ["FPL_ACCEPTANCE_ROOT"] = invalid
                with self.assertRaisesRegex(ValueError, "FPL_ACCEPTANCE_ROOT"):
                    acceptance_root(nested)

    def test_working_tree_receipt_covers_embedded_changes_and_the_compiled_program(self):
        source = self.root / "repos"
        app = "video-editor"
        embedded = source / app / "internal/project/default-timeline.json"
        embedded.parent.mkdir(parents=True)
        embedded.write_text('{"frame":1}')
        with (patch.object(pages, "APPS", {app: "fpl-video"}),
              patch.object(pages.subprocess, "check_output", side_effect=[
                  b"", "core", b"internal/project/default-timeline.json\0", "editor",
                  b"", "core", b"internal/project/default-timeline.json\0", "editor",
              ])):
            before = pages.working_versions(source)
            embedded.write_text('{"frame":2}')
            after = pages.working_versions(source)
        self.assertNotEqual(before[app], after[app])
        fixture = self.fixture({})
        fixture.working_tree = True
        (fixture.directory / pages.APPS[app]).write_bytes(b"test executable")
        with (patch.object(fixture, "prepare_web"), patch.object(fixture, "prepare_application", return_value={}),
              patch.object(pages, "working_versions", return_value=after)):
            fixture.prepare()
        report = json.loads((fixture.directory / "go-versions.json").read_bytes())
        self.assertEqual(report[app]["go_binary_sha256"], hashlib.sha256(b"test executable").hexdigest())

    def test_web_files_require_nonempty_index_and_reject_links(self):
        directory = self.root / "web"
        directory.mkdir()
        index = directory / "index.html"
        with self.assertRaises(ValueError):
            web_files(directory)
        index.touch()
        with self.assertRaises(ValueError):
            web_files(directory)
        index.write_text("index")
        assets = directory / "assets"
        assets.mkdir()
        (assets / "文件.js").write_bytes(b"one")
        hashes = web_files(directory)
        self.assertEqual(hashes["assets/文件.js"], hashlib.sha256(b"one").hexdigest())
        (assets / "文件.js").write_bytes(b"two")
        self.assertNotEqual(hashes, web_files(directory))
        link = self.root / "linked"
        link.symlink_to(directory, target_is_directory=True)
        with self.assertRaisesRegex(ValueError, "link"):
            web_files(link)
        (directory / "extra").symlink_to(self.script)
        with self.assertRaisesRegex(ValueError, "link"):
            web_files(directory)

    def test_prepare_web_override_has_receipt_without_build_or_launcher(self):
        builds = self.root / "prebuilt"
        web = builds / "video-editor/.runtime/web"
        web.mkdir(parents=True)
        (web / "index.html").write_bytes(b"app")
        fixture = self.fixture({"FPL_TEST_WEB_ROOT": str(builds)})
        with patch.object(pages, "build_page_frontends", side_effect=AssertionError):
            fixture.prepare_web()
        self.assertEqual(fixture.web_source, fixture.directory / "web-input")
        self.assertEqual(json.loads((fixture.directory / "web-versions.json").read_text()), {
            "video-editor": {"source": "prebuilt", "files": web_files(web)},
        })
        with self.assertRaisesRegex(ValueError, "FPL_TEST_WEB_ROOT"):
            self.fixture({"FPL_TEST_WEB_ROOT": "relative"}).prepare_web()

    def test_rebuilding_prebuilt_web_cannot_replace_the_registered_input(self):
        builds = self.root / "prebuilt"
        web = builds / "video-editor/.runtime/web"
        web.mkdir(parents=True)
        index = web / "index.html"
        index.write_bytes(b"original build")
        fixture = self.fixture({"FPL_TEST_WEB_ROOT": str(builds)})
        fixture.prepare_web()
        receipt = json.loads((fixture.directory / "web-versions.json").read_text())
        index.write_bytes(b"subsequent build")
        served = fixture.web_source / "video-editor/.runtime/web"
        self.assertEqual(web_files(served), receipt["video-editor"]["files"])
        self.assertEqual((served / "index.html").read_bytes(), b"original build")
        self.assertEqual(index.read_bytes(), b"subsequent build")

    def test_committed_web_does_not_take_local_override(self):
        versions = self.root / "versions.json"
        versions.write_text('{"video-editor":{"source":"synthetic"}}')
        fixture = self.fixture({"FPL_TEST_WEB_ROOT": "ignored"}, committed=True)
        with patch.object(pages, "build_page_frontends", return_value=(self.root, versions)) as build:
            fixture.prepare_web()
        build.assert_called_once_with(["video-editor"], root=self.root)
        self.assertEqual((fixture.directory / "web-versions.json").read_bytes(), versions.read_bytes())

    def test_explicit_inputs_disable_all_private_fallbacks(self):
        with patch.object(pages, "engine_paths", side_effect=AssertionError("private launcher")):
            for env in (self.media, self.video, {"FPL_TEST_WEB_ROOT": str(self.root)}):
                for app in pages.APPS:
                    actual = pages.browser_engines(self.root, app, env)
                    self.assertEqual(len(actual), 3 if env == self.media else
                                     5 if env == self.video and app == "video-editor" else 0)
            for key in self.video:
                partial = {k: v for k, v in self.video.items() if k != key}
                with self.assertRaisesRegex(ValueError, key):
                    pages.browser_engines(self.root, "video-editor", partial)

    def test_explicit_engine_paths_require_absolute_files_and_executables(self):
        for key, value in [
            ("FPL_TEST_VIDEO_ENGINE_PYTHON", str(self.script)),
            ("FPL_TEST_VIDEO_ENGINE_SCRIPT", "engine.py"),
            ("FPL_TEST_VIDEO_EXPORT_ENGINE_SCRIPT", str(self.root / "missing")),
            ("FPL_TEST_VIDEO_ENGINE_TOOL_DIRECTORY", str(self.root / "repos")),
        ]:
            with self.assertRaisesRegex(ValueError, key):
                pages.browser_engines(self.root, "video-editor", {**self.video, key: value})

    def test_runtime_parent_alias_uses_canonical_directory_for_go_workspace(self):
        actual = self.root / "runtime-real"
        actual.mkdir()
        alias = self.root / "runtime-alias"
        alias.symlink_to(actual, target_is_directory=True)

        class SyntheticFixture(pages.Fixture):
            workspace = self.root

        with patch.dict(os.environ, {"FPL_GO": str(self.python)}, clear=True):
            fixture = SyntheticFixture(["video-editor"], runtime_parent=alias)
        self.addCleanup(fixture.close)
        self.assertEqual(fixture.directory.parent, actual)
        self.assertEqual(fixture.directory, fixture.directory.resolve())

    def test_tools_only_audio_does_not_require_visual_python(self):
        inputs = {"FPL_TEST_MEDIA_TOOL_DIRECTORY": str(self.root)}
        with patch.object(pages, "engine_paths", side_effect=AssertionError("must not consult launcher")):
            self.assertEqual(pages.browser_engines(self.root, "audio-annotation", inputs),
                             {"FPL_MEDIA_ENGINE_TOOL_DIRECTORY": str(self.root)})

    def test_tools_only_selection_still_validates_both_executables(self):
        (self.root / "ffprobe").chmod(0o600)
        with self.assertRaisesRegex(ValueError, "FPL_TEST_MEDIA_TOOL_DIRECTORY"):
            pages.browser_engines(self.root, "audio-annotation",
                                  {"FPL_TEST_MEDIA_TOOL_DIRECTORY": str(self.root)})

    def test_visual_tools_only_selection_still_requires_media_engine(self):
        with self.assertRaises(ValueError):
            pages.browser_engines(self.root, "visual-workshop",
                                  {"FPL_TEST_MEDIA_TOOL_DIRECTORY": str(self.root)})

    def test_fixture_separates_go_build_and_per_app_engine_paths(self):
        env = {
            **self.media, **self.video,
            "FPL_TEST_PRESENTATION_ENGINE_PYTHON": str(self.python),
            "FPL_TEST_PRESENTATION_ENGINE_SCRIPT": str(self.script),
            "FPL_TEST_GALGAME_ENGINE_PYTHON": str(self.python),
            "FPL_TEST_GALGAME_ENGINE_SCRIPT": str(self.script),
            "FPL_VIDEO_ENGINE_PYTHON": "/ambient/python",
            "FPL_MEDIA_ENGINE_SCRIPT": "/ambient/script",
        }
        fixture = self.fixture(env)
        self.assertEqual(fixture.env["GOWORK"], str(self.root / "go.work"))
        self.assertEqual(fixture.env["GOPROXY"], "off")
        self.assertFalse(env.keys() & fixture.env.keys())
        for app, prefix in [
            ("video-editor", "VIDEO"), ("presentation-workshop", "PRESENTATION"),
            ("galgame-workshop", "GALGAME"), ("thought-workshop", "THOUGHT"),
        ]:
            expected = {k.replace("FPL_TEST_", "FPL_").replace("MEDIA_TOOL_DIRECTORY", "MEDIA_ENGINE_TOOL_DIRECTORY"): v
                        for k, v in env.items() if k.startswith(("FPL_TEST_MEDIA_", "FPL_TEST_" + prefix + "_"))}
            self.assertEqual(pages.browser_engines(self.root, app, fixture.test_inputs), expected)

    def test_init_serve_and_restart_manifest_use_the_same_video_selection(self):
        fixture = self.fixture({**self.video, "FPL_TEST_GALGAME_ENGINE_PYTHON": "/other"})
        selected = pages.browser_engines(self.root, "video-editor", self.video)
        with (patch.object(fixture, "build", return_value=self.root / "fpl-video"),
              patch.object(pages.socket, "socket") as socket,
              patch.object(pages.subprocess, "run") as init,
              patch.object(fixture, "start", return_value="http://127.0.0.1:12345") as start,
              patch.object(fixture, "request", return_value=({"url": "/login?state=synthetic"}, None))):
            socket.return_value.__enter__.return_value.getsockname.return_value = ("127.0.0.1", 12345)
            manifest = fixture.prepare_application("video-editor")
        self.assertEqual(manifest["control"]["environment"], selected)
        self.assertEqual(init.call_args.kwargs["env"], {**fixture.env, **selected})
        self.assertEqual(start.call_args.kwargs["env"], init.call_args.kwargs["env"])

    def test_cli_restarts_use_manifest_engine_selection_only(self):
        script = (SUITE / "scripts/editor-fixture.mjs").as_uri()
        code = f"""
          import {{editorEnvironment}} from {json.dumps(script)};
          const inherited = {{PATH:"bin", FPL_TEST_MEDIA_TOOL_DIRECTORY:"other",
            FPL_TEST_VIDEO_ENGINE_PYTHON:"other", FPL_PRESENTATION_ENGINE_PYTHON:"other"}};
          const control = {{environment: {{FPL_VIDEO_ENGINE_PYTHON:"selected", PATH:"ignored"}}}};
          console.log(JSON.stringify(editorEnvironment(control, inherited)));
        """
        env = json.loads(subprocess.check_output(["node", "--input-type=module", "-e", code], text=True))
        self.assertEqual(env, {"PATH": "bin", "FPL_VIDEO_ENGINE_PYTHON": "selected"})
