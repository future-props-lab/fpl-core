"""Build separate native provider candidates; never initialize or install business data."""

import argparse
import hashlib
import json
import os
import platform
import shutil
import subprocess
import sys
import uuid
import zipfile
from pathlib import Path

from go_sources import snapshot_go_sources

ROOT = Path(__file__).resolve().parents[1]
COMMANDS = {
    "fpl-core": "fpl-core",
    "visual-workshop": "fpl-visual",
    "video-editor": "fpl-video",
    "presentation-workshop": "fpl-presentation",
    "thought-workshop": "fpl-thought",
}


def tree(source: Path, prefix: str, files: dict[str, bytes]):
    for path in sorted(source.rglob("*")):
        if path.is_symlink():
            raise ValueError("Payload refuses symlinks: " + str(path))
        if path.is_file():
            name = path.relative_to(source)
            if any(
                part in {".git", ".local", "node_modules", "__pycache__", ".venv"}
                for part in name.parts
            ) or path.suffix in {".pyc", ".pyo"}:
                continue
            files[prefix + "/" + name.as_posix()] = path.read_bytes()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--application", action="append", choices=list(COMMANDS))
    parser.add_argument(
        "--stage-connectors",
        action="store_true",
        help="Copy candidates only to ignored connector runtime inputs",
    )
    parser.add_argument("--web-input-root", type=Path)
    parser.add_argument("--source-revisions-file", type=Path)
    parser.add_argument(
        "--media-tool-directory",
        type=Path,
        help="Explicit FFmpeg/ffprobe source directory; bundle their complete macOS closure",
    )
    args = parser.parse_args()
    if platform.system() != "Darwin" or platform.machine() not in {"arm64", "x86_64"}:
        raise ValueError(
            "This candidate builder targets the current macOS platform only"
        )
    arch = "arm64" if platform.machine() == "arm64" else "x64"
    target = "darwin-" + arch
    build = ROOT / ".runtime/native-service-builds" / str(uuid.uuid4())
    build.mkdir(parents=True)
    fixed = (
        json.loads(args.source_revisions_file.read_text())
        if args.source_revisions_file
        else None
    )
    revisions = snapshot_go_sources(ROOT, build / "source", fixed)
    media = None
    if args.media_tool_directory is not None:
        if not args.media_tool_directory.is_absolute():
            raise ValueError("Media input must be an explicit absolute directory")
        media = build / "media"
        # Go snapshots intentionally exclude unrelated scripts. Obtain this
        # packaging helper from the same committed Core revision explicitly.
        media_builder = build / "bundle-media.py"
        media_builder.write_bytes(
            subprocess.check_output(
                ["git", "show", revisions["fpl-core"] + ":scripts/bundle-media.py"],
                cwd=ROOT / "repos/fpl-core",
            )
        )
        subprocess.run(
            [
                sys.executable,
                str(media_builder),
                str(media / "bin"),
                "--tool-directory",
                str(args.media_tool_directory),
            ],
            check=True,
        )
    env = {
        **os.environ,
        "GOTOOLCHAIN": "local",
        "GOPROXY": "off",
        "GOMODCACHE": str(ROOT / ".runtime/go-mod-cache"),
        "GOCACHE": str(ROOT / ".runtime/go-build-cache"),
        "GOWORK": str(build / "source/go.work"),
    }
    receipts = []
    for app in args.application or COMMANDS:
        repo = ROOT / "repos" / app
        config = json.loads(
            subprocess.check_output(
                ["git", "show", revisions[app] + ":service.config.json"],
                cwd=repo,
                text=True,
            )
        )
        package = json.loads(
            subprocess.check_output(
                ["git", "show", revisions[app] + ":package.json"], cwd=repo, text=True
            )
        )
        web = (args.web_input_root / app if args.web_input_root else repo) / (
            "web/dist" if app == "fpl-core" else ".runtime/web"
        )
        if not (web / "index.html").is_file():
            raise ValueError("Build the provider web first: " + app)
        binary = build / COMMANDS[app]
        subprocess.run(
            [
                str(ROOT / ".runtime/toolchains/go1.27.4/go/bin/go"),
                "build",
                "-trimpath",
                "-buildvcs=false",
                "-o",
                str(binary),
                "./cmd/" + COMMANDS[app],
            ],
            cwd=build / "source" / app,
            env=env,
            check=True,
        )
        files = {"bin/" + COMMANDS[app]: binary.read_bytes()}
        tree(web, "web", files)
        web_hash = hashlib.sha256()
        for name, data in sorted(files.items()):
            if name.startswith("web/"):
                web_hash.update(name.encode() + b"\0" + hashlib.sha256(data).digest())
        engines = []
        kind = (
            "video"
            if app == "video-editor"
            else "agent"
            if app == "fpl-core"
            else "presentation"
            if app == "presentation-workshop"
            else None
        )
        if kind:
            engine = build / "source" / app / "engines" / kind
            for name in ("engine.py", "pyproject.toml", "uv.lock"):
                if not (engine / name).is_file():
                    raise ValueError(
                        "Missing committed engine input: " + str(engine / name)
                    )
            tree(engine, "engines/" + kind, files)
            engines = [
                {
                    "kind": kind,
                    "directory": "engines/" + kind,
                    "script": "engine.py",
                    "python": "3.13.15",
                }
            ]
            if kind == "video" and (engine / "export_engine.py").is_file():
                engines[0]["export_script"] = "export_engine.py"
            if kind == "video" and (engine / "media_engine.py").is_file():
                engines[0]["media_script"] = "media_engine.py"
        if app in {"presentation-workshop", "thought-workshop"}:
            # One shared source, packaged as an independent locked environment.
            # Video posters use the same verified tool closure as native video.
            shared = build / "source/fpl-core/engines/media"
            for name in ("engine.py", "pyproject.toml", "uv.lock"):
                if not (shared / name).is_file():
                    raise ValueError(
                        "Missing committed image engine: " + str(shared / name)
                    )
            tree(shared, "engines/media", files)
            engines.append(
                {
                    "kind": "media",
                    "directory": "engines/media",
                    "script": "engine.py",
                    "python": "3.13.15",
                }
            )
        needs_media_tools = any(
            e["kind"] in {"agent", "video", "media"} for e in engines
        )
        if media is not None and needs_media_tools:
            tree(media, "media", files)
        output = repo / ".runtime/native-service-package" / target
        output.mkdir(parents=True, exist_ok=True)
        archive = output / "service.zip"
        with zipfile.ZipFile(
            archive, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=6
        ) as bundle:
            for name, data in sorted(files.items()):
                info = zipfile.ZipInfo(name, date_time=(2020, 1, 1, 0, 0, 0))
                info.compress_type = zipfile.ZIP_DEFLATED
                info.external_attr = (
                    0o100700
                    if name.startswith("bin/")
                    or name in {"media/bin/ffmpeg", "media/bin/ffprobe"}
                    else 0o100600
                ) << 16
                bundle.writestr(info, data)
        manifest = {
            "protocol": 2,
            "runtime": "go",
            "id": config["id"],
            "name": config["name"],
            "port": config["port"],
            "version": package["version"],
            "package": package["name"],
            "platforms": [target],
            "executable": "bin/" + COMMANDS[app],
            "web_root": "web",
            "source_revisions": revisions,
            "web_input_sha256": web_hash.hexdigest(),
            "engines": engines,
            "payload": "service.zip",
            "sha256": hashlib.sha256(archive.read_bytes()).hexdigest(),
            "byte_size": archive.stat().st_size,
            "expanded_size": sum(map(len, files.values())),
            "files": {
                name: hashlib.sha256(data).hexdigest()
                for name, data in sorted(files.items())
            },
        }
        if media is not None and needs_media_tools:
            manifest["media"] = {
                "directory": "media/bin",
                "tools": ["ffmpeg", "ffprobe"],
            }
        if manifest["byte_size"] > 128 << 20 or manifest["expanded_size"] > 512 << 20:
            raise ValueError("Native payload exceeds bounded installer contract")
        (output / "service.json").write_text(
            json.dumps(manifest, ensure_ascii=False, indent=2) + "\n"
        )
        if args.stage_connectors:
            destination = repo / ("lib/runtime" if app == "fpl-core" else "src/runtime")
            destination.mkdir(parents=True, exist_ok=True)
            for name in ("service.json", "service.zip"):
                shutil.copy2(output / name, destination / name)
        receipts.append(
            {
                "application": app,
                "runtime": "go",
                "platform": target,
                "manifest": str(output / "service.json"),
                "sha256": manifest["sha256"],
                "source_revisions": revisions,
                "web_input_sha256": manifest["web_input_sha256"],
            }
        )
    result = ROOT / ".runtime/plugin-builds/native-services.json"
    result.parent.mkdir(parents=True, exist_ok=True)
    result.write_text(json.dumps(receipts, indent=2) + "\n")
    print(
        json.dumps({"built": len(receipts), "receipt": str(result), "installed": False})
    )


if __name__ == "__main__":
    main()
