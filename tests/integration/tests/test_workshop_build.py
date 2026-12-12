"""Exercise source-only workshop tooling without a Git checkout, pnpm or real user data."""

import os
import runpy
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import call, patch

TOOLS = Path("packages/js/runtime/workshop-build")


def write(path, content):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(content)


class WorkshopBuildTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.base = Path(temporary.name).resolve()
        self.core = self.base / "core-ui-snapshot"
        self.root = self.base / "renamed workshop"
        self.link = self.root / ".runtime/core-source"
        self.link.parent.mkdir(parents=True)
        self.link.symlink_to(self.core)
        shutil.copytree(Path(__file__).resolve().parents[3] / TOOLS, self.core / TOOLS)
        self.install = runpy.run_path(str(self.core / TOOLS / "install.py"))["install_workshop"]

    def test_install_order_and_desktop_opt_in_or_refresh(self):
        install = ("pnpm", "install", "--frozen-lockfile")
        launcher = self.root / "desktop"
        steps = [
            call(install, cwd=self.core, check=True),
            call(("pnpm", "--dir", "web", "exec", "vite", "build", "--config",
                  "vite.library.config.ts"), cwd=self.core, check=True),
            call(install, cwd=self.root, check=True),
            call((*install, "--force"), cwd=self.root / "web", check=True),
            call(("node", "scripts/build-web.mjs"), cwd=self.root, check=True),
        ]
        for explicit, existing in ((False, False), (True, False), (False, True)):
            with self.subTest(explicit=explicit, existing=existing), patch("subprocess.run") as run:
                if existing:
                    (launcher / "node_modules").mkdir(parents=True)
                self.install(self.root, desktop=explicit)
                desktop = [
                    call((*install, "--force"), cwd=launcher, check=True),
                    call(("node", "-e", "require('node:fs').accessSync(require('electron'))"),
                         cwd=launcher, check=True),
                ] if explicit or existing else []
                self.assertEqual(run.call_args_list, steps + desktop)

    def test_install_stops_on_failed_command_or_wrong_selection(self):
        with patch("subprocess.run", side_effect=subprocess.CalledProcessError(1, "pnpm")) as run:
            with self.assertRaises(subprocess.CalledProcessError):
                self.install(self.root)
            run.assert_called_once()
            self.link.unlink()
            self.link.symlink_to(self.base)
            with self.assertRaisesRegex(ValueError, "selection changed"):
                self.install(self.root)
            run.assert_called_once()

    def test_selected_assets_and_local_brand_do_not_leak_to_normal_build(self):
        write(self.root / "src/icon.svg", "workshop")
        write(self.core / "web/public/providers/example.svg", "selected")
        web = self.root / "web"
        write(web / "node_modules/typescript/bin/tsc",
              "if (process.argv[2] !== '--noEmit') process.exit(1);")
        write(web / "node_modules/vite/bin/vite.js", """
const fs = require('node:fs');
if (process.argv[2] !== 'build') process.exit(1);
fs.rmSync('../.runtime/web', {recursive:true, force:true});
fs.mkdirSync('../.runtime/web');
fs.writeFileSync('../.runtime/web/index.html', process.env.DSH_FPL_INCLUDE_LOCAL_BRAND);
""")
        script = self.root / "build.mjs"
        write(script, f"""
import {{ buildWorkshopWeb }} from './.runtime/core-source/{TOOLS}/build-web.mjs';
await buildWorkshopWeb(import.meta.dirname, {{local:process.argv.includes('--local')}});
""")

        def build(*args):
            return subprocess.run(
                ["node", str(script), *args], cwd=self.base, capture_output=True,
                text=True, env={**os.environ, "DSH_FPL_INCLUDE_LOCAL_BRAND": "1"},
            )

        output = self.root / ".runtime/web"
        write(output / "index.html", "previous")
        self.assertIn("缺少原版加载素材", build("--local").stderr)
        self.assertEqual((output / "index.html").read_text(), "previous")
        for name in ("divergence-meter.webp", "dr-pepper.webp", "flip-phone.webp",
                     "gel-banana.webp", "kurisu-run.png", "kurisu-run.webm",
                     "kurisu-run.webp", "loading-dial.svg", "metal-upa.webp",
                     "phonewave.webp", "pocket-watch.webp", "time-machine.webp"):
            write(self.root / ".runtime/assets/brand/loading" / name, "fixture")
        write(self.root / ".runtime/assets/brand/mark", "app")
        write(self.core / ".runtime/assets/brand/mark", "core")
        build("--local").check_returncode()
        self.assertEqual((output / "index.html").read_text(), "1")
        self.assertEqual((output / "brand/mark").read_text(), "app")
        self.assertEqual((output / "core-assets/brand/mark").read_text(), "core")
        build().check_returncode()
        self.assertEqual((output / "index.html").read_text(), "0")
        self.assertFalse((output / "brand").exists())
        self.assertFalse((output / "core-assets/brand").exists())
        self.assertEqual((output / "app-icon.svg").read_text(), "workshop")
        for directory in ("providers", "core-assets/providers"):
            self.assertEqual((output / directory / "example.svg").read_text(), "selected")


if __name__ == "__main__":
    unittest.main()
