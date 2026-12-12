"""Install a workshop using this already selected Core while the caller holds its setup lock."""

import fcntl
import json
import os
import subprocess
from pathlib import Path


def install_workshop(root: Path, *, desktop: bool = False) -> None:
    core = Path(__file__).resolve().parents[4]
    if (root / ".runtime/core-source").resolve(strict=True) != core:
        raise ValueError("Workshop Core selection changed before installation")

    # Different workshops can select the same local Core through aliases.
    # Lock the directory inode, without leaving a file in the selected tree.
    fd = os.open(core, os.O_RDONLY | os.O_DIRECTORY)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX)
        _install(core, root, desktop)
    finally:
        os.close(fd)


def _install(core: Path, root: Path, desktop: bool) -> None:
    def run(directory, *args):
        subprocess.run(args, cwd=directory, check=True)

    install = ("pnpm", "install", "--frozen-lockfile")
    run(core, *install)
    run(core, "pnpm", "--dir", "web", "exec", "vite", "build", "--config", "vite.library.config.ts")
    run(root, *install)
    # pnpm resolves the public peer through a local override. Check the actual
    # installation, not a particular YAML layout or a developer checkout name.
    manifest = root / "package.json"
    connector = "@dsh-plugin-fpl/dsh-core"
    if manifest.is_file() and connector in json.loads(manifest.read_text()).get("peerDependencies", {}):
        installed = root / "node_modules" / connector
        if installed.resolve() != core:
            raise ValueError("The installed DSH runtime does not use the selected Core")
    # Refresh file: packages even when their versions did not change.
    run(root / "web", *install, "--force")
    run(root, "node", "scripts/build-web.mjs")

    launcher = root / "desktop"
    if desktop or (launcher / "node_modules").exists():
        run(launcher, *install, "--force")
        # Recent Electron versions fetch their executable on first import.
        run(launcher, "node", "-e", "require('node:fs').accessSync(require('electron'))")
