"""Build isolated candidate tarballs from committed sources, without installing services."""

import argparse
import base64
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import uuid
from pathlib import Path

from build_inputs import archive, bind_workshop, build_core_ui, command, node_dependencies, web_dependencies
from go_environment import COMMANDS
from go_sources import provider_revisions, validate_source_revisions


def assert_same_inputs(repo, pin, selected, app):
    if not isinstance(pin, str) or not re.fullmatch("[0-9a-f]{40}", pin):
        raise ValueError(f"{app}: expected full Core revision")
    result = subprocess.run(
        ["git", "diff", "--quiet", pin, selected, "--", "packages", "web", "engines", "scripts",
         "internal", "src", "contracts", "go.mod", "go.sum", "package.json", "pnpm-lock.yaml", "pnpm-workspace.yaml"],
        cwd=repo,
    )
    if result.returncode:
        raise ValueError(f"{app}: selected Core build inputs differ from its pin")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--workspace", type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument("--source-revisions-file", type=Path)
    parser.add_argument("--media-tool-directory", type=Path, required=True)
    args = parser.parse_args()
    root = args.workspace.resolve()
    if not args.media_tool_directory.is_absolute():
        parser.error("Media tools require an explicit absolute directory")
    fixed = (
        json.loads(args.source_revisions_file.read_text())
        if args.source_revisions_file
        else None
    )
    if args.source_revisions_file and fixed is None:
        parser.error("Source revisions must identify the fixed provider commits")
    validate_source_revisions(fixed)
    build = root / ".runtime/native-connector-builds" / str(uuid.uuid4())
    build.mkdir(parents=True)
    sources = build / "sources"
    log = build / "build.log"
    revisions = provider_revisions(root, fixed)
    version_file = build / "source-revisions.json"
    version_file.write_text(json.dumps(revisions, indent=2) + "\n")
    for app in ["fpl-core", *COMMANDS]:
        archive(root / "repos" / app, revisions[app], sources / app)
        node_dependencies(sources / app, root / "repos" / app)
    core = sources / "fpl-core"
    web_dependencies(core, root / "repos/fpl-core")
    build_core_ui(core, log)
    command(["node", "scripts/build.mjs"], core, log)
    for app in COMMANDS:
        target = sources / app
        pin = json.loads((target / "fpl-core.lock.json").read_text())["revision"]
        # A combination lock may follow the selected provider commit. Any
        # change in the build inputs must first be reviewed and pinned.
        selected = revisions["fpl-core"]
        if pin != selected:
            assert_same_inputs(root / "repos/fpl-core", pin, selected, app)
        bind_workshop(target, root / "repos" / app, core)
        command(["node", "scripts/build-web.mjs"], target, log)
    command(
        [
            sys.executable, str(Path(__file__).with_name("build_go_payloads.py")),
            "--workspace", str(root), "--web-input-root", str(sources),
            "--source-revisions-file", str(version_file),
            "--media-tool-directory", str(args.media_tool_directory),
        ],
        root, log,
    )
    payloads = json.loads(
        (root / ".runtime/plugin-builds/native-services.json").read_text()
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
        output = root / ".runtime/native-plugin-packages" / app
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
                    "npm_config_cache": str(root / ".runtime/npm-cache"),
                },
            )
        )[0]
        names = {item["path"] for item in result["files"]}
        required = (
            {
                "package.json",
                "lib/index.js",
                "packages/js/runtime/dsh/index.mjs",
                "packages/js/runtime/dsh/transport.mjs",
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
            + base64.b64encode(hashlib.sha512(artifact.read_bytes()).digest())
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
    output = root / ".runtime/plugin-builds/native-connectors.json"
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
