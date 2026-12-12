"""Build committed page inputs with the exact public UI pin, without changing live assets."""

import hashlib
import json
import subprocess
import uuid
from pathlib import Path
from concurrent.futures import ThreadPoolExecutor

from build_inputs import archive, bind_workshop, build_core_ui, command, node_dependencies, web_dependencies
from go_environment import COMMANDS


def build_page_frontends(applications, *, root=Path(__file__).resolve().parents[1]):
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
        output = target / ".runtime/web"
        if not (output / "index.html").is_file():
            raise RuntimeError("Provider page output missing: " + app)
        # Keep exact generated input hashes independently from Go source versions.
        files = {
            path.relative_to(output).as_posix(): hashlib.sha256(
                path.read_bytes()
            ).hexdigest()
            for path in sorted(output.rglob("*"))
            if path.is_file()
        }
        revisions[app]["files"] = files

    with ThreadPoolExecutor(max_workers=4) as workers:
        list(workers.map(build_one, applications))
    (build / "web-versions.json").write_text(json.dumps(revisions, indent=2) + "\n")
    return sources, build / "web-versions.json"
