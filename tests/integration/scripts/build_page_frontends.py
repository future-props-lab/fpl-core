"""Build committed page inputs with the exact public UI pin, without changing live assets."""

import hashlib
import json
import subprocess
import uuid
from pathlib import Path
from concurrent.futures import ThreadPoolExecutor

from build_inputs import archive, bind_workshop, build_core_ui, command, node_dependencies, web_dependencies
from go_environment import COMMANDS, acceptance_root


def web_files(directory: Path) -> dict[str, str]:
    """Record the exact assets served, independently of any checkout revision."""
    index = directory / "index.html"
    if directory.is_symlink() or index.is_symlink():
        raise ValueError(f"Unexpected link in workshop web build: {directory}")
    if not index.is_file() or not index.stat().st_size:
        raise ValueError(f"Missing workshop web build: {directory}")
    result = {}
    for path in sorted(directory.rglob("*")):
        if path.is_symlink():
            raise ValueError(f"Unexpected link in workshop web build: {path}")
        if path.is_file():
            result[path.relative_to(directory).as_posix()] = hashlib.sha256(path.read_bytes()).hexdigest()
    return result


def build_page_frontends(applications, *, root=None):
    root = root if root is not None else acceptance_root()
    if any(app not in COMMANDS or app == "fpl-core" for app in applications):
        raise ValueError("Unsupported page frontend provider")
    build = root / ".runtime/page-frontend-builds" / str(uuid.uuid4())
    build.mkdir(parents=True)
    sources = build / "sources"
    revisions = {}
    libraries = {}
    for app in applications:
        repo = root / "repos" / app
        revision = subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=repo, text=True
        ).strip()
        target = sources / app
        archive(repo, revision, target)
        node_dependencies(target, repo)
        pin = json.loads((target / "fpl-core.lock.json").read_text())["revision"]
        if pin not in libraries:
            ui = build / ("core-ui-" + pin)
            core = root / "repos/fpl-core"
            archive(core, pin, ui)
            node_dependencies(ui, core)
            web_dependencies(ui, core)
            build_core_ui(ui, build / "core-ui.log")
            libraries[pin] = ui
        bind_workshop(target, repo, libraries[pin])
        revisions[app] = {"source": revision, "core_ui": pin}

    def build_one(app):
        target = sources / app
        command(["node", "scripts/build-web.mjs"], target, build / (app + ".log"))
        revisions[app]["files"] = web_files(target / ".runtime/web")

    with ThreadPoolExecutor(max_workers=4) as workers:
        list(workers.map(build_one, applications))
    (build / "web-versions.json").write_text(json.dumps(revisions, indent=2) + "\n")
    return sources, build / "web-versions.json"
