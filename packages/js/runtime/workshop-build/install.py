"""Install a workshop using this already selected Core while the caller holds its setup lock."""

import subprocess
from pathlib import Path


def install_workshop(root: Path, *, desktop: bool = False) -> None:
    core = Path(__file__).resolve().parents[4]
    if (root / ".runtime/core-source").resolve(strict=True) != core:
        raise ValueError("Workshop Core selection changed before installation")

    def run(directory, *args):
        subprocess.run(args, cwd=directory, check=True)

    install = ("pnpm", "install", "--frozen-lockfile")
    run(core, *install)
    run(core, "pnpm", "--dir", "web", "exec", "vite", "build", "--config", "vite.library.config.ts")
    run(root, *install)
    # Refresh file: packages even when their versions did not change.
    run(root / "web", *install, "--force")
    run(root, "node", "scripts/build-web.mjs")

    launcher = root / "desktop"
    if desktop or (launcher / "node_modules").exists():
        run(launcher, *install, "--force")
        # Recent Electron versions fetch their executable on first import.
        run(launcher, "node", "-e", "require('node:fs').accessSync(require('electron'))")
