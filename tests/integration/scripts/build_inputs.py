"""Build committed sources with selected @fpl packages and offline third-party dependencies."""

import io
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile


def command(args, cwd, log):
    with log.open("a") as output:
        subprocess.run(
            args, cwd=cwd, check=True, stdout=output, stderr=subprocess.STDOUT,
            env={**os.environ, "npm_config_cache": str(log.parent / "npm-cache"),
                 "DSH_FPL_INCLUDE_LOCAL_BRAND": "0"},
        )


def archive(repo, revision, target):
    if not isinstance(revision, str) or not re.fullmatch("[0-9a-f]{40}", revision):
        raise ValueError("Expected a full commit ID")
    data = subprocess.check_output(["git", "archive", "--format=tar", revision], cwd=repo)
    target.mkdir(parents=True)
    with tarfile.open(fileobj=io.BytesIO(data)) as bundle:
        bundle.extractall(target, filter="data")


def external_dependencies(target, source, *, web):
    folder = "web" if web else "."
    kind = "web" if web else "node"
    override = os.environ.get(f"FPL_CORE_{kind.upper()}_DEPENDENCIES") if source.name == "fpl-core" else None
    if not override:
        return source / folder / "node_modules"
    dependencies = Path(override).expanduser().resolve(strict=True)
    label = "web" if web else "Node"
    if not dependencies.is_dir():
        raise ValueError(f"Core {label} dependency input must be an existing directory")
    manifest = json.loads((target / folder / "package.json").read_text())
    versions = {}
    for name in {**manifest.get("dependencies", {}), **manifest.get("devDependencies", {})}:
        if web and name.startswith("@fpl/"):
            continue  # Supplied exclusively by the selected Core snapshot below.
        package = dependencies / name / "package.json"
        if not package.is_file():
            raise ValueError(f"Missing explicit Core {label} dependency: {name}")
        versions[name] = {
            "version": json.loads(package.read_text())["version"],
            "path": str(package.parent.resolve()),
        }
    (target / f"{kind}-dependency-inputs.json").write_text(json.dumps(versions, indent=2) + "\n")
    return dependencies


def link_external_packages(dependencies, destination, excluded):
    destination.mkdir()
    for item in dependencies.iterdir():
        if item.name not in excluded and (not item.name.startswith(".") or item.name == ".bin"):
            (destination / item.name).symlink_to(item.resolve(), target_is_directory=item.is_dir())


def node_dependencies(target, source):
    dependencies = external_dependencies(target, source, web=False)
    destination = target / "node_modules"
    if source.name == "fpl-core":
        destination.symlink_to(dependencies, target_is_directory=True)
        return
    # The developer checkout may point at a different Core. bind_workshop
    # supplies the selected .runtime/core-source inside this archive.
    if dependencies.is_dir():
        link_external_packages(dependencies, destination, {"@dsh-plugin-fpl", "@fpl"})
    else:
        # A web-only build doesn't install the optional connector toolchain.
        destination.mkdir()
    scope = destination / "@dsh-plugin-fpl"
    scope.mkdir()
    (scope / "dsh-core").symlink_to("../../.runtime/core-source", target_is_directory=True)


def core_packages(core, destination):
    # Both web/ and packages/js/* import design packages. The two trees must
    # resolve @fpl imports from this archive, never the developer's checkout.
    packages = core / "packages/js"
    scope = destination / "@fpl"
    scope.mkdir()
    for pattern in ("*/package.json", "*/*/package.json"):
        for metadata in sorted(packages.glob(pattern)):
            name = json.loads(metadata.read_text())["name"]
            if name.startswith("@fpl/"):
                if not re.fullmatch(r"@fpl/[a-z0-9][a-z0-9._-]*", name):
                    raise ValueError("Invalid Core package name: " + name)
                (scope / name.removeprefix("@fpl/")).symlink_to(metadata.parent.resolve(), target_is_directory=True)
    (packages / "node_modules").symlink_to(destination.resolve(), target_is_directory=True)


def web_dependencies(target, source, core_ui=None):
    dependencies = external_dependencies(target, source, web=True)
    destination = target / "web/node_modules"
    link_external_packages(dependencies, destination, {"@fpl", "@dsh-plugin-fpl"})
    if core_ui is None:
        core_packages(target, destination)
        return
    scope = destination / "@fpl"
    scope.mkdir()
    manifest = json.loads((target / "web/package.json").read_text())
    prefix = "file:../.runtime/core-source/packages/js/"
    for name, spec in {**manifest.get("dependencies", {}), **manifest.get("devDependencies", {})}.items():
        if not name.startswith("@fpl/"):
            continue
        package = name.removeprefix("@fpl/")
        path = Path(spec.removeprefix(prefix))
        if (not spec.startswith(prefix) or not package or "/" in package or package in (".", "..")
                or path.is_absolute() or ".." in path.parts or path.name != package):
            raise ValueError("Invalid local Core package: " + name)
        shutil.copytree(core_ui / "packages/js" / path, scope / package, ignore=shutil.ignore_patterns("node_modules"))


def build_core_ui(core, log):
    command(["node", "scripts/prepare-assets.mjs"], core, log)
    command(["node", "node_modules/typescript/bin/tsc", "--noEmit"], core / "web", log)
    command(["node", "node_modules/vite/bin/vite.js", "build", "--config", "vite.library.config.ts"],
            core / "web", log)


def bind_workshop(target, repo, ui):
    web_dependencies(target, repo, ui)
    (target / ".runtime").mkdir(exist_ok=True)
    (target / ".runtime/core-source").symlink_to(ui.resolve(), target_is_directory=True)
