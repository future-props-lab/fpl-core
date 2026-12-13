"""Exercise source-only workshop tooling without a Git checkout, pnpm or real user data."""

import multiprocessing
import os
import runpy
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import call, patch

from suite_paths import CORE

TOOLS = Path("packages/js/runtime/workshop-build")


def write(path, content):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(content)


def simulate_setup(root, channel, hold):
    core = (root / ".runtime/core-source").resolve()
    install = runpy.run_path(str(core / TOOLS / "install.py"))["install_workshop"]
    bundle = core / "packages/js/core-ui/dist/index.js"

    def command(args, *, cwd, check):
        if "vite" in args:
            write(bundle, root.name)
        elif cwd == root / "web":
            if hold:
                channel.send("copy")
                if not channel.poll(15):
                    raise TimeoutError("test never released UI copy")
                channel.recv()
            channel.send(bundle.read_text())

    with patch("subprocess.run", side_effect=command):
        channel.send("starting")
        install(root)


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
        shutil.copytree(CORE / TOOLS, self.core / TOOLS)
        self.install = runpy.run_path(str(self.core / TOOLS / "install.py"))["install_workshop"]

    def start_setup(self, root, *, hold=False):
        ctx = multiprocessing.get_context("spawn")
        parent, child = ctx.Pipe()
        process = ctx.Process(target=simulate_setup, args=(root, child, hold))
        process.start()
        child.close()

        def cleanup():
            parent.close()
            if process.is_alive():
                process.terminate()
            process.join(timeout=5)

        self.addCleanup(cleanup)
        self.assertTrue(parent.poll(10))
        self.assertEqual(parent.recv(), "starting")
        if hold:
            self.assertTrue(parent.poll(10))
            self.assertEqual(parent.recv(), "copy")
        return process, parent

    def check_copy(self, worker, channel, root):
        worker.join(timeout=10)
        self.assertEqual(worker.exitcode, 0)
        self.assertEqual(channel.recv(), root.name)

    def check_concurrent_install(self, shared):
        other_core = self.base / "other Core"
        if shared:
            other_core.symlink_to(self.core)
        else:
            shutil.copytree(CORE / TOOLS, other_core / TOOLS)
        other = self.base / "second workshop"
        (other / ".runtime").mkdir(parents=True)
        (other / ".runtime/core-source").symlink_to(other_core)

        first, a = self.start_setup(self.root, hold=True)
        second, b = self.start_setup(other)
        reached_copy = b.poll(0.5 if shared else 5)
        a.send("continue")
        self.check_copy(first, a, self.root)
        self.check_copy(second, b, other)
        self.assertEqual(reached_copy, not shared)

    def test_shared_core_protects_bundle_until_copy_finishes(self):
        self.check_concurrent_install(shared=True)

    def test_different_core_builds_run_in_parallel(self):
        self.check_concurrent_install(shared=False)

    def test_failed_install_releases_shared_core(self):
        with patch("subprocess.run", side_effect=subprocess.CalledProcessError(1, "pnpm")):
            with self.assertRaises(subprocess.CalledProcessError):
                self.install(self.root)
        self.check_copy(*self.start_setup(self.root), self.root)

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

    def test_setup_checks_the_installed_connector_before_building_web(self):
        write(self.root / "package.json", '{"peerDependencies":{"@dsh-plugin-fpl/dsh-core":"^0.5.0"}}')
        runtime = self.root / "node_modules/@dsh-plugin-fpl/dsh-core"
        runtime.parent.mkdir(parents=True)
        with patch("subprocess.run") as run:
            for source in (None, self.base):
                if source:
                    runtime.symlink_to(source)
                with self.assertRaisesRegex(ValueError, "installed DSH runtime"):
                    self.install(self.root)
                self.assertEqual(run.call_count, 3)
                run.reset_mock()
            runtime.unlink()
            runtime.symlink_to(self.link)
            self.install(self.root)
            self.assertEqual(run.call_count, 5)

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
await buildWorkshopWeb(import.meta.dirname, {{local:process.argv.includes('--local'), brand:{{mark:'mark'}}}});
""")

        def build(*args):
            return subprocess.run(
                ["node", str(script), *args], cwd=self.base, capture_output=True,
                text=True, env={**os.environ, "DSH_FPL_INCLUDE_LOCAL_BRAND": "1"},
            )

        output = self.root / ".runtime/web"
        write(output / "index.html", "previous")
        self.assertIn("本机品牌资源缺失或不可读", build("--local").stderr)
        self.assertEqual((output / "index.html").read_text(), "previous")
        for name in ("divergence-meter.webp", "dr-pepper.webp", "flip-phone.webp",
                     "gel-banana.webp", "kurisu-run.png", "kurisu-run.webm",
                     "kurisu-run.webp", "loading-dial.svg", "metal-upa.webp",
                     "phonewave.webp", "pocket-watch.webp", "time-machine.webp"):
            write(self.root / ".runtime/assets/brand/loading" / name, "fixture")
        write(self.root / ".runtime/assets/brand/mark", "app")
        for name in ("amadeus.fpllive2d", "amadeus-poster.png", "amadeus-stage-poster.png"):
            write(self.root / ".runtime/assets/brand/amadeus" / name, "avatar fixture")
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

    def test_stale_file_snapshot_preserves_previous_build_before_compilation(self):
        write(self.root / "src/icon.svg", "workshop")
        write(self.core / "web/public/providers/example.svg", "provider")
        package = self.core / "packages/js/core-ui"
        installed = self.root / "web/node_modules/@fpl/core-ui"
        write(package / "package.json", '{"name":"@fpl/core-ui","files":["dist"]}')
        write(package / "dist/files.js", "export const revision = 'old';")
        shutil.copytree(package, installed)
        write(self.root / "web/package.json",
              '{"dependencies":{"@fpl/core-ui":"file:../.runtime/core-source/packages/js/core-ui"}}')
        output = self.root / ".runtime/web/index.html"
        write(output, "previous")
        write(package / "dist/files.js", "export const revision = 'new';")
        script = self.root / "check.mjs"
        write(script, f"""
import {{ buildWorkshopWeb }} from './.runtime/core-source/{TOOLS}/build-web.mjs';
await buildWorkshopWeb(import.meta.dirname);
""")
        result = subprocess.run(["node", str(script)], capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("本地文件依赖快照未就绪或已过期", result.stderr)
        self.assertIn("--offline --frozen-lockfile --force", result.stderr)
        self.assertEqual(output.read_text(), "previous")
        # Registry and immutable tarball consumers are independently installed.
        check = self.root / "snapshot.mjs"
        write(check, f"""
import {{ assertWorkshopCoreUISnapshot }} from './.runtime/core-source/{TOOLS}/core-ui-snapshot.mjs';
console.log(JSON.stringify(await assertWorkshopCoreUISnapshot(import.meta.dirname)));
""")
        shutil.rmtree(installed)
        shutil.copytree(package, installed)
        result = subprocess.run(["node", str(check)], capture_output=True, text=True, check=True)
        self.assertIn('"files":2', result.stdout)
        for directory in (package, installed):
            write(directory / "dist/unmatched.js", "stale or missing chunk")
            result = subprocess.run(["node", str(check)], capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("dist/unmatched.js", result.stderr)
            (directory / "dist/unmatched.js").unlink()
        original = (package / "package.json").read_text()
        for unsupported in ("dist/*", "../outside", "/absolute"):
            write(package / "package.json", '{"files":["' + unsupported + '"]}')
            result = subprocess.run(["node", str(check)], capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("包内字面路径", result.stderr)
        write(package / "package.json", original)
        for dependency in ("^0.1.0", "file:../core-ui-0.1.0.tgz"):
            write(self.root / "web/package.json", '{"dependencies":{"@fpl/core-ui":"' + dependency + '"}}')
            shutil.rmtree(installed, ignore_errors=True)
            result = subprocess.run(["node", str(check)], capture_output=True, text=True, check=True)
            self.assertEqual(result.stdout.strip(), "undefined")


if __name__ == "__main__":
    unittest.main()
