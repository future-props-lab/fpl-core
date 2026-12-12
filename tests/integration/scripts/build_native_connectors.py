"""Build isolated candidate tarballs from committed sources, without installing services."""

import argparse
import hashlib
import io
import json
import os
import shutil
import subprocess
import tarfile
import uuid
from pathlib import Path

from build_go_payloads import COMMANDS, ROOT
from go_sources import provider_revisions, validate_source_revisions


def command(args, cwd, log):
    with log.open("a") as output:
        subprocess.run(
            args,
            cwd=cwd,
            check=True,
            stdout=output,
            stderr=subprocess.STDOUT,
            env={**os.environ, "npm_config_cache": str(ROOT / ".runtime/npm-cache")},
        )


def archive(repo, revision, target):
    data = subprocess.check_output(
        ["git", "archive", "--format=tar", revision], cwd=repo
    )
    target.mkdir(parents=True)
    with tarfile.open(fileobj=io.BytesIO(data)) as bundle:
        bundle.extractall(target, filter="data")


def web_dependencies(target, source, core_ui=None):
    destination = target / "web/node_modules"
    if core_ui is None:
        dependencies = source / "web/node_modules"
        if source.name == "fpl-core" and os.environ.get("FPL_CORE_WEB_DEPENDENCIES"):
            dependencies = (
                Path(os.environ["FPL_CORE_WEB_DEPENDENCIES"])
                .expanduser()
                .resolve(strict=True)
            )
            if not dependencies.is_dir():
                raise ValueError(
                    "Core web dependency input must be an existing directory"
                )
            manifest = json.loads((target / "web/package.json").read_text())
            versions = {}
            for name in {
                **manifest.get("dependencies", {}),
                **manifest.get("devDependencies", {}),
            }:
                package = dependencies / name / "package.json"
                if not package.is_file():
                    raise ValueError("Missing explicit Core web dependency: " + name)
                versions[name] = {
                    "version": json.loads(package.read_text())["version"],
                    "path": str(package.parent.resolve()),
                }
            (target / "web-dependency-inputs.json").write_text(
                json.dumps(versions, indent=2) + "\n"
            )
        destination.symlink_to(dependencies, target_is_directory=True)
        # The library build resolves peer imports from the shared package sources.
        for package in ("layout", "editor-session"):
            module = target / "packages/js/design" / package
            if module.is_dir():
                (module / "node_modules").symlink_to(dependencies.resolve(), target_is_directory=True)
        return
    destination.mkdir()
    for item in (source / "web/node_modules").iterdir():
        if item.name != "@fpl":
            (destination / item.name).symlink_to(
                item.resolve(), target_is_directory=item.is_dir()
            )
    scope = destination / "@fpl"
    scope.mkdir()
    # Local file dependencies must come from the selected Core revision.
    # Linking the developer's installed navigation package can mask a stale pin.
    manifest = json.loads((target / "web/package.json").read_text())
    selected = {"core-ui": "packages/js/core-ui"}
    for package, path in (("navigation", "packages/js/design/navigation"),
                          ("http-errors", "packages/js/sdk/http-errors")):
        if manifest.get("dependencies", {}).get("@fpl/" + package) == "file:../.runtime/core-source/" + path:
            selected[package] = path
    for item in (source / "web/node_modules/@fpl").iterdir():
        if item.name not in selected and item.name != "navigation":
            (scope / item.name).symlink_to(
                item.resolve(), target_is_directory=item.is_dir()
            )
    for package, path in selected.items():
        shutil.copytree(core_ui / path, scope / package, ignore=shutil.ignore_patterns("node_modules"))


def node_dependencies(target, source):
    dependencies = source / "node_modules"
    if source.name == "fpl-core" and os.environ.get("FPL_CORE_NODE_DEPENDENCIES"):
        dependencies = (
            Path(os.environ["FPL_CORE_NODE_DEPENDENCIES"])
            .expanduser()
            .resolve(strict=True)
        )
        if not dependencies.is_dir():
            raise ValueError("Core Node dependency input must be an existing directory")
        manifest = json.loads((target / "package.json").read_text())
        versions = {}
        for name in {
            **manifest.get("dependencies", {}),
            **manifest.get("devDependencies", {}),
        }:
            package = dependencies / name / "package.json"
            if not package.is_file():
                raise ValueError("Missing explicit Core Node dependency: " + name)
            versions[name] = {
                "version": json.loads(package.read_text())["version"],
                "path": str(package.parent.resolve()),
            }
        (target / "node-dependency-inputs.json").write_text(
            json.dumps(versions, indent=2) + "\n"
        )
    (target / "node_modules").symlink_to(dependencies, target_is_directory=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source-revisions-file", type=Path)
    parser.add_argument("--media-tool-directory", type=Path)
    args = parser.parse_args()
    fixed = (
        json.loads(args.source_revisions_file.read_text())
        if args.source_revisions_file
        else None
    )
    validate_source_revisions(fixed)
    build = ROOT / ".runtime/native-connector-builds" / str(uuid.uuid4())
    build.mkdir(parents=True)
    sources = build / "sources"
    log = build / "build.log"
    revisions = provider_revisions(ROOT, fixed)
    version_file = build / "source-revisions.json"
    version_file.write_text(json.dumps(revisions, indent=2) + "\n")
    for app in ["fpl-core", *COMMANDS]:
        archive(ROOT / "repos" / app, revisions[app], sources / app)
        node_dependencies(sources / app, ROOT / "repos" / app)
    core = sources / "fpl-core"
    web_dependencies(core, ROOT / "repos/fpl-core")
    command(["node", "scripts/prepare-assets.mjs"], core, log)
    command(["node", "node_modules/typescript/bin/tsc", "--noEmit"], core / "web", log)
    command(["node", "node_modules/vite/bin/vite.js", "build", "--config", "vite.library.config.ts"], core / "web", log)
    command(["node", "scripts/build.mjs"], core, log)
    libraries = {}
    for app in COMMANDS:
        if app == "fpl-core":
            continue
        revision = revisions["fpl-core"]
        if revision not in libraries:
            ui = build / ("core-ui-" + revision)
            archive(ROOT / "repos/fpl-core", revision, ui)
            node_dependencies(ui, ROOT / "repos/fpl-core")
            web_dependencies(ui, ROOT / "repos/fpl-core")
            command(
                [
                    "node",
                    "node_modules/vite/bin/vite.js",
                    "build",
                    "--config",
                    "vite.library.config.ts",
                ],
                ui / "web",
                log,
            )
            libraries[revision] = ui
        ui = libraries[revision]
        target = sources / app
        web_dependencies(target, ROOT / "repos" / app, ui)
        (target / ".runtime").mkdir(exist_ok=True)
        (target / ".runtime/core-source").symlink_to(ui, target_is_directory=True)
        command(["node", "scripts/build-web.mjs"], target, log)
    command(
        [
            "python3",
            str(ROOT / "scripts/build_go_payloads.py"),
            "--web-input-root",
            str(sources),
            "--source-revisions-file",
            str(version_file),
            *(
                ["--media-tool-directory", str(args.media_tool_directory)]
                if args.media_tool_directory
                else []
            ),
        ],
        ROOT,
        log,
    )
    payloads = json.loads(
        (ROOT / ".runtime/plugin-builds/native-services.json").read_text()
    )
    receipts = []
    for row in [{"application":"fpl-core", "source_revisions":revisions, "web_input_sha256":None}, *payloads]:
        app = row["application"]
        target = sources / app
        destination = target / ("lib/runtime" if app == "fpl-core" else "src/runtime")
        destination.mkdir(parents=True, exist_ok=True)
        for name in (["service.json", "service.zip"] if app != "fpl-core" else []):
            shutil.copy2(Path(row["manifest"]).parent / name, destination / name)
        metadata = json.loads((target / "package.json").read_text())
        if app != "fpl-core" and metadata.get("scripts", {}).get("build:connector"):
            command(["node", "scripts/build-connector.mjs"], target, log)
        output = ROOT / ".runtime/native-plugin-packages" / app
        output.mkdir(parents=True, exist_ok=True)
        result = json.loads(
            subprocess.check_output(
                [
                    "npm",
                    "pack",
                    "--ignore-scripts",
                    "--json",
                    "--pack-destination",
                    str(output),
                ],
                cwd=target,
                env={
                    **os.environ,
                    "npm_config_cache": str(ROOT / ".runtime/npm-cache"),
                },
            )
        )[0]
        names = {item["path"] for item in result["files"]}
        required = (
            {
                "package.json",
                "lib/index.js",
            }
            if app == "fpl-core"
            else {
                "src/index.mjs",
                "src/native-tools.json",
                "src/runtime/service.json",
                "src/runtime/service.zip",
            }
        )
        if app == "visual-workshop":
            required.update(
                {"lib/visual/index.js", "lib/visual/client.js", "lib/visual/tools.json"}
            )
        if not required.issubset(names):
            raise ValueError(
                "Missing packed native entry: " + ", ".join(sorted(required - names))
            )
        artifact = output / result["filename"]
        actual = (
            "sha512-"
            + __import__("base64")
            .b64encode(hashlib.sha512(artifact.read_bytes()).digest())
            .decode()
        )
        if actual != result["integrity"]:
            raise ValueError("Packed candidate integrity mismatch")
        immutable = (
            output / hashlib.sha256(artifact.read_bytes()).hexdigest() / artifact.name
        )
        immutable.parent.mkdir(exist_ok=True)
        if immutable.exists():
            if immutable.read_bytes() != artifact.read_bytes():
                raise ValueError("Immutable candidate bytes differ")
            artifact.unlink()
        else:
            artifact.rename(immutable)
        artifact = immutable
        if any(
            "/.env" in file["path"] or file["path"].endswith("/plugin.json")
            for file in result["files"]
        ):
            raise ValueError("Candidate contains private state")
        receipts.append(
            {
                "application": app,
                "package": result["name"],
                "version": result["version"],
                "artifact": str(artifact),
                "integrity": actual,
                "mode": "library" if app == "fpl-core" else "native-payload",
                "servicePayload": app != "fpl-core",
                "connector_revision": revisions[app],
                "go_revisions": row["source_revisions"],
                "web_input_sha256": row["web_input_sha256"],
            }
        )
    output = ROOT / ".runtime/plugin-builds/native-connectors.json"
    output.write_text(json.dumps(receipts, indent=2) + "\n")
    (output.parent / "native-six-apps.json").write_text(
        json.dumps(
            [row for row in receipts if row["application"] != "fpl-core"], indent=2
        )
        + "\n"
    )
    print(
        json.dumps(
            {
                "built": len(receipts),
                "receipt": str(output),
                "installed": False,
                "source": "committed snapshots",
            }
        )
    )


if __name__ == "__main__":
    main()
