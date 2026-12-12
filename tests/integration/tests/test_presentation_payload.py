"""Exercise the pinned native builder with real Git archives and ZIPs."""

import argparse
from contextlib import redirect_stdout
import hashlib
import io
import json
import os
from pathlib import Path
import runpy
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
import zipfile

from suite_paths import CORE, SUITE

with patch.object(sys, "path", [str(SUITE / "scripts"), *sys.path]):
    import build_go_payloads as builder
    from go_sources import PROVIDERS

# Only the Go compiler and Mach-O relocation are substituted in this portable test.
GO = '''#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
work = Path(os.environ["GOWORK"]).read_text().splitlines()
if os.environ["GOPROXY"] != "off" or os.environ["GOTOOLCHAIN"] != "local":
    raise RuntimeError("online toolchain")
paths = [Path(json.loads(line)) for line in work if line.startswith('"')]
replacements = [Path(json.loads(line.split("=> ")[1])) for line in work if line.startswith("replace ")]
if Path.cwd() not in paths or len(paths) != 3 or replacements != paths[:2]:
    raise RuntimeError("workspace path with spaces was not quoted")
Path(sys.argv[sys.argv.index("-o") + 1]).write_bytes(b"synthetic Go binary")
'''

BUNDLE = '''
from pathlib import Path
import sys
output = Path(sys.argv[1])
source = Path(sys.argv[3])
if sys.argv[2] != "--tool-directory" or not source.is_absolute():
    raise RuntimeError("missing explicit tools")
output.mkdir(parents=True)
for tool in ("ffmpeg", "ffprobe", "libsynthetic.dylib"):
    (output / tool).write_bytes((source / tool).read_bytes())
(output.parent / "manifest.json").write_text("{}")
'''


def write(path, content):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(content)


def git(repo, *args):
    return subprocess.check_output([
        "git", "-c", "user.name=Payload Fixture", "-c", "user.email=fixture@example.invalid",
        "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", *args,
    ], cwd=repo, text=True).strip()


class PresentationPayloadTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        base = SUITE / ".local"
        base.mkdir(exist_ok=True)
        temp = tempfile.TemporaryDirectory(dir=base, prefix="payload 有空格 ")
        cls.addClassCleanup(temp.cleanup)
        cls.root = root = Path(temp.name)
        cls.tools = root / "installed tools"
        cls.web = root / "frontend inputs"
        cls.go = root / "offline go"
        write(cls.go, GO)
        cls.go.chmod(0o700)
        for name in ("ffmpeg", "ffprobe", "libsynthetic.dylib"):
            write(cls.tools / name, "synthetic " + name)
            (cls.tools / name).chmod(0o700)
        write(root / "go.work", "go 1.27.4\n")
        cls.revisions = {}
        for name in PROVIDERS:
            repo = root / "repos" / name
            repo.mkdir(parents=True)
            git(repo, "init", "-q")
            write(repo / "source.go", "package source\n")
            write(repo / "package.json", json.dumps({"name": name, "version": "1.0.0"}))
            module = f"module github.com/future-props-lab/{name}\n\ngo 1.27.4\n"
            if name == "fpl-core":
                module += "require (\n github.com/future-props-lab/fpl-core/packages/go/toolkit v0.0.1\n)\n"
                write(repo / "packages/go/toolkit/go.mod", "module github.com/future-props-lab/fpl-core/packages/go/toolkit\ngo 1.27.4\n")
                write(repo / "contracts/README.md", "public contracts")
                write(repo / "scripts/package-native.py", (CORE / "scripts/package-native.py").read_text())
                write(repo / "scripts/workshop_modules.py", (CORE / "scripts/workshop_modules.py").read_text())
                write(repo / "scripts/bundle-media.py", BUNDLE)
                engines = ["media", "agent"]
            else:
                module += "require (\n github.com/future-props-lab/fpl-core v0.6.0\n)\n"
                engines = ["presentation"] if name == "presentation-workshop" else []
                write(repo / ".runtime/web/index.html", "wrong working version")
                write(cls.web / name / ".runtime/web/index.html", "selected frontend")
            write(repo / "go.mod", module)
            for kind in engines:
                engine = repo / "engines" / kind
                for item in ("engine.py", "pyproject.toml", "uv.lock"):
                    write(engine / item, f"committed {kind} {item}")
                write(engine / ".venv/bin/python", "not shipped")
            if name == "presentation-workshop":
                write(engine / "source-manifest.json", "{}")
                write(engine / "fpl_presentation_codec/business/pptx_export.py", "committed codec A")
                write(repo / "python/fpl_presentation/business.py", "retired backend")
            git(repo, "add", "-f", ".")
            git(repo, "commit", "-qm", "A")
            cls.revisions[name] = git(repo, "rev-parse", "HEAD")
            if name == "presentation-workshop":
                write(engine / "fpl_presentation_codec/business/pptx_export.py", "codec B")
            elif name == "fpl-core":
                write(repo / "scripts/package-native.py", 'raise RuntimeError("unselected HEAD")')
                write(repo / "engines/media/engine.py", "media B")
            else:
                continue
            git(repo, "commit", "-qam", "B")
        write(root / "pins.json", json.dumps(cls.revisions))

    def test_pinned_engine_closures_and_explicit_web_and_tools(self):
        cli = ["build", "--workspace", str(self.root), "--web-input-root", str(self.web),
               "--source-revisions-file", str(self.root / "pins.json"), "--stage-connectors",
               "--media-tool-directory", str(self.tools), "--application", "presentation-workshop",
               "--application", "thought-workshop"]
        with (patch.dict(os.environ, {"FPL_GO": str(self.go), "GOPROXY": "direct"}),
              patch.object(builder.platform, "system", return_value="Darwin"),
              patch.object(sys, "argv", cli), redirect_stdout(io.StringIO())):
            builder.main()
            self.assertEqual(os.environ["GOPROXY"], "direct")
        receipts = json.loads((self.root / ".runtime/plugin-builds/native-services.json").read_text())
        self.assertEqual([r["application"] for r in receipts], ["presentation-workshop", "thought-workshop"])
        for receipt in receipts:
            with self.subTest(app=receipt["application"]):
                self.check_archive(receipt)

    def check_archive(self, receipt):
        app = receipt["application"]
        manifest = Path(receipt["manifest"])
        package = json.loads(manifest.read_text())
        expected = ["agent", "media"] + (["presentation"] if app == "presentation-workshop" else [])
        self.assertEqual([entry["kind"] for entry in package["engines"]], expected)
        self.assertEqual(package["source_revisions"], self.revisions)
        self.assertEqual(receipt["source_revisions"], self.revisions)
        self.assertEqual(package["media"], {"directory": "media/bin", "tools": ["ffmpeg", "ffprobe"]})
        self.assertEqual(receipt["web_input_sha256"], hashlib.sha256(
            b"web/index.html\0" + hashlib.sha256(b"selected frontend").digest()
        ).hexdigest())
        archive = manifest.with_name("service.zip")
        self.assertEqual(receipt["sha256"], hashlib.sha256(archive.read_bytes()).hexdigest())
        for file in (manifest, archive):
            staged = self.root / "repos" / app / "src/runtime" / file.name
            self.assertEqual(file.read_bytes(), staged.read_bytes())
        contents = {package["executable"]: b"synthetic Go binary", "web/index.html": b"selected frontend",
                    "media/manifest.json": b"{}"}
        for name in ("ffmpeg", "ffprobe", "libsynthetic.dylib"):
            contents["media/bin/" + name] = ("synthetic " + name).encode()
        for kind in expected:
            for item in ("engine.py", "pyproject.toml", "uv.lock"):
                contents[f"engines/{kind}/{item}"] = f"committed {kind} {item}".encode()
        if app == "presentation-workshop":
            contents["engines/presentation/source-manifest.json"] = b"{}"
            contents["engines/presentation/fpl_presentation_codec/business/pptx_export.py"] = b"committed codec A"
        with zipfile.ZipFile(archive) as bundle:
            self.assertEqual(bundle.namelist(), sorted(contents))
            for name, data in contents.items():
                self.assertEqual(bundle.read(name), data)
                self.assertEqual(package["files"][name], hashlib.sha256(data).hexdigest())
        self.assertEqual(package["expanded_size"], sum(map(len, contents.values())))

    def test_rejects_both_linked_web_root_and_nested_links(self):
        package = runpy.run_path(str(CORE / "scripts/package-native.py"))["build_application"]
        app = self.root / "repos/presentation-workshop"
        web = self.root / "web"
        write(web / "index.html", "page")
        linked = self.root / "linked"
        linked.symlink_to(web, target_is_directory=True)
        with patch.dict(os.environ, {"FPL_GO": "missing-host-go"}):
            for source in (linked, web):
                if source == web:
                    (app / "engines/presentation/linked.py").symlink_to("engine.py")
                with self.subTest(source=source.name), self.assertRaisesRegex(ValueError, "symlinks"):
                    package(self.root / "repos/fpl-core", app, source, self.root / "rejected",
                            self.revisions, self.tools, {"FPL_GO": str(self.go), "GOTOOLCHAIN": "local", "GOPROXY": "off"})

    def test_relative_and_missing_tools_are_rejected_before_staging(self):
        for tools, message in ((Path("relative"), "absolute"), (self.root / "no tools", "ffmpeg")):
            with self.subTest(tools=tools), self.assertRaisesRegex(ValueError, message):
                builder.build(argparse.Namespace(workspace=self.root, media_tool_directory=tools))


if __name__ == "__main__":
    unittest.main()
