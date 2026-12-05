"""Presentation and common image engine closures use fixed source snapshots."""

import hashlib
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))
from build_go_payloads import tree
from go_sources import PROVIDERS, snapshot_go_sources


class PresentationPayloadTest(unittest.TestCase):
    def test_pinned_complete_codec_tree_not_head_or_live_python_backend(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            revisions = {}
            for name in PROVIDERS:
                repo = root / "repos" / name
                repo.mkdir(parents=True)
                self.git(repo, "init", "-q")
                (repo / "source.go").write_text("package source\n")
                if name == "presentation-workshop":
                    for path in [
                        "engine.py",
                        "pyproject.toml",
                        "uv.lock",
                        "source-manifest.json",
                        "fpl_presentation_codec/business/pptx_export.py",
                    ]:
                        target = repo / "engines/presentation" / path
                        target.parent.mkdir(parents=True, exist_ok=True)
                        target.write_text("# committed codec A " + path)
                    archived = repo / "python/fpl_presentation/business.py"
                    archived.parent.mkdir(parents=True)
                    archived.write_text("# old backend must not be an engine")
                if name == "fpl-core":
                    for path in ["engine.py", "pyproject.toml", "uv.lock"]:
                        shared = repo / "engines/media" / path
                        shared.parent.mkdir(parents=True, exist_ok=True)
                        shared.write_text("# committed shared A " + path)
                self.git(repo, "add", ".")
                self.git(repo, "commit", "-qm", "A")
                revisions[name] = self.git(repo, "rev-parse", "HEAD").strip()
                if name == "presentation-workshop":
                    target.write_text("# changed live codec B")
                    self.git(repo, "add", ".")
                    self.git(repo, "commit", "-qm", "B")
            destination = root / "snapshot"
            snapshot_go_sources(root, destination, revisions)
            engine = destination / "presentation-workshop/engines/presentation"
            payload = {}
            tree(engine, "engines/presentation", payload)
            self.assertEqual(len(payload), 5)
            self.assertTrue(
                all(b"committed codec A" in value for value in payload.values())
            )
            self.assertFalse((destination / "presentation-workshop/python").exists())
            shared_files = {}
            tree(destination / "fpl-core/engines/media", "engines/media", shared_files)
            self.assertEqual(len(shared_files), 3)
            self.assertTrue(
                all(b"committed shared A" in value for value in shared_files.values())
            )
            (engine / "linked.py").symlink_to(engine / "engine.py")
            with self.assertRaisesRegex(ValueError, "symlinks"):
                tree(engine, "engines/presentation", {})

    @staticmethod
    def git(repo, *arguments):
        return subprocess.check_output(
            [
                "git",
                "-c",
                "user.name=Payload Fixture",
                "-c",
                "user.email=fixture@example.invalid",
                *arguments,
            ],
            cwd=repo,
            text=True,
        )


class PresentationMediaSelectionTest(unittest.TestCase):
    def test_shared_media_engine_gets_complete_explicit_tool_closure(self):
        for app in ["presentation-workshop", "thought-workshop"]:
            for with_tools in [True, False]:
                with self.subTest(app=app, with_tools=with_tools):
                    self.check_shared_media(app, with_tools)

    def check_shared_media(self, app, with_tools):
        import json
        from unittest.mock import patch

        import build_go_payloads as builder

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            repo = root / "repos" / app
            web = repo / ".runtime/web"
            web.mkdir(parents=True)
            (web / "index.html").write_text("<main>synthetic builder</main>")
            versions = dict.fromkeys(PROVIDERS, "a" * 40)

            def snapshot(_root, destination, _fixed):
                engine = destination / "presentation-workshop/engines/presentation"
                engine.mkdir(parents=True)
                for name in ["engine.py", "uv.lock", "pyproject.toml"]:
                    (engine / name).write_text("# owned presentation " + name)
                shared = destination / "fpl-core/engines/media"
                shared.mkdir(parents=True)
                for name in ["engine.py", "uv.lock", "pyproject.toml"]:
                    (shared / name).write_text("# shared image " + name)
                return versions

            def output(arguments, **_kwargs):
                path = arguments[-1]
                if path.endswith(":service.config.json"):
                    return json.dumps(
                        {
                            "id": "dsh-" + app,
                            "name": "Presentation",
                            "port": 9364,
                        }
                    )
                if path.endswith(":package.json"):
                    return json.dumps(
                        {
                            "name": "@dsh-plugin-fpl/dsh-" + app,
                            "version": "fixture",
                        }
                    )
                if path.endswith(":scripts/bundle-media.py"):
                    return b"# explicit builder input"
                raise AssertionError(arguments)

            def execute(arguments, **_kwargs):
                if "-o" in arguments:
                    Path(arguments[arguments.index("-o") + 1]).write_bytes(
                        b"synthetic Go binary"
                    )
                else:
                    media = Path(arguments[2])
                    media.mkdir(parents=True)
                    (media / "ffmpeg").write_bytes(b"synthetic media")
                    (media / "ffprobe").write_bytes(b"synthetic probe")
                    (media / "libsynthetic.dylib").write_bytes(b"synthetic dependency")
                    (media.parent / "manifest.json").write_text("{}")

            with (
                patch.object(builder, "ROOT", root),
                patch.object(builder.platform, "system", return_value="Darwin"),
                patch.object(builder.platform, "machine", return_value="arm64"),
                patch.object(builder, "snapshot_go_sources", side_effect=snapshot),
                patch.object(builder.subprocess, "check_output", side_effect=output),
                patch.object(builder.subprocess, "run", side_effect=execute),
                patch.object(
                    sys,
                    "argv",
                    [
                        "build",
                        "--application",
                        app,
                        *(
                            ["--media-tool-directory", str(root / "explicit-media")]
                            if with_tools
                            else []
                        ),
                    ],
                ),
            ):
                builder.main()
            manifest = json.loads(
                (
                    repo / ".runtime/native-service-package/darwin-arm64/service.json"
                ).read_text()
            )
            self.assertEqual(
                [e["kind"] for e in manifest["engines"]],
                (
                    ["presentation", "media"]
                    if app == "presentation-workshop"
                    else ["media"]
                ),
            )
            self.assertEqual(
                manifest["files"]["engines/media/engine.py"],
                hashlib.sha256(b"# shared image engine.py").hexdigest(),
            )
            if not with_tools:
                self.assertNotIn("media", manifest)
                self.assertFalse(
                    any(name.startswith("media/") for name in manifest["files"])
                )
                return
            self.assertEqual(
                manifest["media"],
                {"directory": "media/bin", "tools": ["ffmpeg", "ffprobe"]},
            )
            for name, data in {
                "media/bin/ffmpeg": b"synthetic media",
                "media/bin/ffprobe": b"synthetic probe",
                "media/bin/libsynthetic.dylib": b"synthetic dependency",
                "media/manifest.json": b"{}",
            }.items():
                self.assertEqual(
                    manifest["files"][name], hashlib.sha256(data).hexdigest()
                )


if __name__ == "__main__":
    unittest.main()
