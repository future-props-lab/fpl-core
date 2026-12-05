"""Materialize exact committed Go providers for acceptance and candidate packaging."""

import io
import re
import subprocess
import tarfile
from pathlib import Path

PROVIDERS = (
    "fpl-kit",
    "fpl-core",
    "visual-workshop",
    "video-editor",
    "presentation-workshop",
    "thought-workshop",
)


def validate_source_revisions(revisions):
    if revisions is not None and (
        not isinstance(revisions, dict)
        or set(revisions) != set(PROVIDERS)
        or any(
            not isinstance(value, str) or re.fullmatch(r"[a-f0-9]{40}", value) is None
            for value in revisions.values()
        )
    ):
        raise ValueError("Provider snapshots require six exact commit revisions")


def provider_revisions(workspace: Path, revisions=None):
    validate_source_revisions(revisions)
    core = workspace / "repos/fpl-core"
    core_ref = revisions["fpl-core"] if revisions else "HEAD"
    core_revision = subprocess.check_output(["git", "rev-parse", core_ref], cwd=core, text=True).strip()
    merged = subprocess.run(
        ["git", "cat-file", "-e", core_revision + ":compat/go/fpl-kit/go.mod"],
        cwd=core, stderr=subprocess.DEVNULL,
    ).returncode == 0
    if merged and revisions and revisions["fpl-kit"] != core_revision:
        raise ValueError("The integrated toolkit and Core require the same snapshot")
    resolved = {}
    for repo in PROVIDERS:
        if repo == "fpl-core" or (merged and repo == "fpl-kit"):
            resolved[repo] = core_revision
        elif revisions:
            resolved[repo] = revisions[repo]
        else:
            resolved[repo] = subprocess.check_output(
                ["git", "rev-parse", "HEAD"], cwd=workspace / "repos" / repo, text=True
            ).strip()
    return resolved, merged


def snapshot_go_sources(
    workspace: Path, target: Path, revisions=None
) -> dict[str, str]:
    validate_source_revisions(revisions)
    target.mkdir(parents=True)
    versions = {}
    fixed, merged = provider_revisions(workspace, revisions)
    modules = []
    for repo in PROVIDERS:
        if merged and repo == "fpl-kit":
            versions[repo] = fixed[repo]
            continue
        directory = workspace / "repos" / repo
        revision = fixed[repo]
        paths = subprocess.check_output(
            ["git", "ls-tree", "-r", "--name-only", revision], cwd=directory, text=True
        ).splitlines()
        # Complete package roots include embedded SQL and owned fixture formats.
        selected = {path.split("/", 1)[0] for path in paths if path.endswith(".go")}
        if merged and repo == "fpl-core":
            selected.difference_update({"packages", "compat", "tests"})
            selected.update({"packages/go", "compat/go", "contracts"})
        selected.update(path for path in ("go.mod", "go.sum") if path in paths)
        for engine in (
            "engines/video",
            "engines/agent",
            "engines/local-speech",
            "engines/presentation",
            "engines/media",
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
    kit = "./fpl-core/compat/go/fpl-kit" if merged else "./fpl-kit"
    if merged:
        modules.extend(("fpl-core/compat/go/fpl-kit", "fpl-core/packages/go/toolkit"))
    work = (
        "go 1.27.4\n\nuse (\n"
        + "".join("./" + name + "\n" for name in modules)
        + ")\n"
    )
    work += f"replace github.com/future-props-lab/fpl-kit v0.1.0 => {kit}\n"
    work += "replace github.com/future-props-lab/fpl-core v0.6.0 => ./fpl-core\n"
    if merged:
        dependency = next(line.strip() for line in (target / "fpl-core/go.mod").read_text().splitlines()
                          if line.strip().startswith("github.com/future-props-lab/fpl-core/packages/go/toolkit "))
        work += f"replace {dependency} => ./fpl-core/packages/go/toolkit\n"
    (target / "go.work").write_text(work)
    return versions
