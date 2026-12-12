"""Build independent Go payload candidates from exact committed sources."""

import argparse
import json
import os
from pathlib import Path
import platform
import runpy
import shutil
import uuid

from go_environment import COMMANDS, go_environment
from go_sources import snapshot_go_sources

ROOT = Path(__file__).resolve().parents[1]


def build(args):
    root = args.workspace.resolve()
    tools = args.media_tool_directory
    if not tools.is_absolute():
        raise ValueError("Media tools require an explicit absolute directory")
    for name in ("ffmpeg", "ffprobe"):
        if not (tools / name).is_file() or not os.access(tools / name, os.X_OK):
            raise ValueError(f"Missing executable {name} in --media-tool-directory")
    if platform.system() != "Darwin":
        raise ValueError("Native candidates currently target macOS")
    go, env = go_environment(root)
    # Only pass the selected build settings to the snapshotted provider.
    settings = {key: env[key] for key in (
        "GOTOOLCHAIN", "GOPROXY", "GONOPROXY", "GOSUMDB", "GOTELEMETRY",
        "GOMODCACHE", "GOCACHE",
    ) if key in env}
    settings["FPL_GO"] = go

    fixed = None
    if args.source_revisions_file:
        fixed = json.loads(args.source_revisions_file.read_text())
        if not isinstance(fixed, dict):
            raise ValueError("Source revisions must identify the fixed provider commits")
    source = root / ".runtime/native-service-builds" / str(uuid.uuid4()) / "source"
    revisions = snapshot_go_sources(root, source, fixed)
    core = source / "fpl-core"
    helper = core / "scripts/package-native.py"
    if not helper.is_file():
        raise ValueError("Selected Core commit lacks scripts/package-native.py")
    package = runpy.run_path(str(helper))["build_application"]

    target = "darwin-" + ("arm64" if platform.machine() == "arm64" else "x64")
    receipts = []
    for app in dict.fromkeys(args.application or COMMANDS):
        repo = root / "repos" / app
        web = (args.web_input_root or root / "repos") / app / ".runtime/web"
        manifest = package(
            core, source / app, web, repo / ".runtime/native-service-package" / target,
            revisions, tools, settings,
        )
        data = json.loads(manifest.read_text())
        if data["byte_size"] > 128 << 20 or data["expanded_size"] > 512 << 20:
            raise ValueError("Native payload exceeds installer bounds")
        if args.stage_connectors:
            destination = repo / "src/runtime"
            destination.mkdir(parents=True, exist_ok=True)
            for name in ("service.json", "service.zip"):
                shutil.copy2(manifest.parent / name, destination / name)
        receipts.append({
            "application": app, "runtime": "go", "platform": target,
            "manifest": str(manifest), "sha256": data["sha256"],
            "source_revisions": revisions, "web_input_sha256": data["web_input_sha256"],
        })
    output = root / ".runtime/plugin-builds/native-services.json"
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_text(json.dumps(receipts, indent=2) + "\n")
    print(json.dumps({"built": len(receipts), "receipt": str(output), "installed": False}))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--workspace", type=Path, default=ROOT)
    parser.add_argument("--application", action="append", choices=list(COMMANDS))
    parser.add_argument("--stage-connectors", action="store_true")
    parser.add_argument("--web-input-root", type=Path)
    parser.add_argument("--source-revisions-file", type=Path)
    parser.add_argument("--media-tool-directory", type=Path, required=True)
    args = parser.parse_args()
    try:
        build(args)
    except ValueError as error:
        parser.error(str(error))


if __name__ == "__main__":
    main()
