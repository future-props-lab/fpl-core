"""Materialize exact committed Go providers for acceptance and candidate packaging."""

import io
import re
import subprocess
import tarfile
from pathlib import Path

from go_environment import COMMANDS, write_workspace

PROVIDERS = ("fpl-core", *COMMANDS)


def validate_source_revisions(revisions):
    if revisions is not None and (
        not isinstance(revisions, dict)
        or set(revisions) != set(PROVIDERS)
        or any(
            not isinstance(value, str) or re.fullmatch(r"[a-f0-9]{40}", value) is None
            for value in revisions.values()
        )
    ):
        raise ValueError("Provider snapshots require exact commit revisions for all providers")


def provider_revisions(workspace: Path, revisions=None):
    validate_source_revisions(revisions)
    core = workspace / "repos/fpl-core"
    core_ref = revisions["fpl-core"] if revisions else "HEAD"
    core_revision = subprocess.check_output(["git", "rev-parse", core_ref], cwd=core, text=True).strip()
    resolved = {}
    for repo in PROVIDERS:
        if repo == "fpl-core":
            resolved[repo] = core_revision
        elif revisions:
            resolved[repo] = revisions[repo]
        else:
            resolved[repo] = subprocess.check_output(
                ["git", "rev-parse", "HEAD"], cwd=workspace / "repos" / repo, text=True
            ).strip()
    return resolved


def snapshot_go_sources(
    workspace: Path, target: Path, revisions=None
) -> dict[str, str]:
    validate_source_revisions(revisions)
    target.mkdir(parents=True)
    versions = {}
    fixed = provider_revisions(workspace, revisions)
    modules = []
    for repo in PROVIDERS:
        directory = workspace / "repos" / repo
        revision = fixed[repo]
        paths = subprocess.check_output(
            ["git", "ls-tree", "-r", "--name-only", revision], cwd=directory, text=True
        ).splitlines()
        # Complete package roots include embedded SQL and owned fixture formats.
        selected = {path.split("/", 1)[0] for path in paths if path.endswith(".go")}
        if repo == "fpl-core":
            selected.difference_update({"packages", "compat", "tests"})
            selected.update({"packages/go", "contracts"})
            selected.update(path for path in ("scripts/package-native.py", "scripts/bundle-media.py", "scripts/workshop_modules.py") if path in paths)
        selected.update(path for path in ("go.mod", "go.sum", "package.json") if path in paths)
        for engine in (
            "engines/video",
            "engines/agent",
            "engines/local-speech",
            "engines/presentation",
            "engines/media",
            "engines/rendering",
        ):
            if any(path.startswith(engine + "/") for path in paths):
                selected.add(engine)
        archive = subprocess.check_output(
            ["git", "archive", "--format=tar", revision, *sorted(selected)],
            cwd=directory,
        )
        destination = target / repo
        destination.mkdir()
        with tarfile.open(fileobj=io.BytesIO(archive)) as bundle:
            bundle.extractall(destination, filter="data")
        versions[repo] = revision
        modules.append(repo)
    write_go_workspace(target, target, modules)
    return versions


def write_go_workspace(root: Path, sources: Path, modules):
    """Derive the same Go workspace from selected sources in either suite layout."""
    write_workspace(root / "go.work", sources / "fpl-core",
                    [sources / name for name in modules if name in COMMANDS])
