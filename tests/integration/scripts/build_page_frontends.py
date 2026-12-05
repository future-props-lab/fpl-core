"""Build committed page inputs with the exact public UI pin, without changing live assets."""

import hashlib
import json
import subprocess
import uuid
from concurrent.futures import ThreadPoolExecutor

from build_go_payloads import COMMANDS, ROOT
from build_native_connectors import archive, command, web_dependencies


def build_page_frontends(applications):
    if any(app not in COMMANDS or app == "fpl-core" for app in applications):
        raise ValueError("Unsupported page frontend provider")
    build = ROOT / ".runtime/page-frontend-builds" / str(uuid.uuid4())
    build.mkdir(parents=True)
    sources = build / "sources"
    revisions = {}
    libraries = {}
    for app in applications:
        repo = ROOT / "repos" / app
        revision = subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=repo, text=True
        ).strip()
        target = sources / app
        archive(repo, revision, target)
        (target / "node_modules").symlink_to(
            repo / "node_modules", target_is_directory=True
        )
        pin = json.loads((target / "fpl-core.lock.json").read_text())["revision"]
        if pin not in libraries:
            ui = build / ("core-ui-" + pin)
            core = ROOT / "repos/fpl-core"
            archive(core, pin, ui)
            (ui / "node_modules").symlink_to(
                core / "node_modules", target_is_directory=True
            )
            web_dependencies(ui, core)
            command(
                ["node", "node_modules/typescript/bin/tsc", "--noEmit"],
                ui / "web",
                build / "core-ui.log",
            )
            command(
                [
                    "node",
                    "node_modules/vite/bin/vite.js",
                    "build",
                    "--config",
                    "vite.library.config.ts",
                ],
                ui / "web",
                build / "core-ui.log",
            )
            libraries[pin] = ui
        web_dependencies(target, repo, libraries[pin])
        (target / ".runtime").mkdir(exist_ok=True)
        (target / ".runtime/core-source").symlink_to(
            libraries[pin], target_is_directory=True
        )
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
