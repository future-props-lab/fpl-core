"""Check committed native connector receipts without executing application payloads."""

import base64
import hashlib
import io
import json
import os
from pathlib import Path, PurePosixPath
import re
import struct
import subprocess
import tarfile
import zipfile

from go_environment import COMMANDS
from go_sources import PROVIDERS, provider_revisions

CORE = "fpl-core"
OPTIONAL = {"@deepseek-ai/dsh-mcp-client", "@deepseek-ai/dsh-host-plugin-inventory"}
PLATFORMS = {"darwin-arm64": bytes.fromhex("cffaedfe0c000001"), "darwin-x64": bytes.fromhex("cffaedfe07000001")}
PRIVATE = {".local", ".runtime", ".git", ".venv", "venv", "worker-venv", "__pycache__", "node_modules",
           "plugin.json", "local-source.json", "service-installation.json", ".npmrc", "credentials.json"}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def check_path(name):
    path = PurePosixPath(name)
    require(path.parts and not path.is_absolute() and str(path) == name and
            not any(c in name for c in ("\\", ":", "\0")) and
            not any(part in PRIVATE | {".."} or part.startswith(".env") for part in path.parts),
            "Unsafe archive path or private configuration")


def check_content(data, root):
    # The Go task-error sanitizer itself contains a literal "/Users/" prefix.
    require(os.fsencode(root) not in data and b"/private/var/folders/" not in data and
            not re.search(rb'/Users/[A-Za-z0-9_.-]+/', data) and b'"/home/' not in data,
            "Build host path in package content")


def check_metadata(meta, source):
    for field in ("name", "version", "exports", "main", "dependencies", "peerDependencies",
                  "peerDependenciesMeta", "engines"):
        require(meta.get(field) == source.get(field), "Packed metadata differs from committed " + field)
    require(meta["engines"]["dsh"] == "0.2.2-rc.1 || 0.2.2-rc.5", "Unsupported DSH engine range")
    for field in ("dependencies", "devDependencies", "peerDependencies", "optionalDependencies"):
        for spec in meta.get(field, {}).values():
            require(not spec.startswith(("link:", "file:", "workspace:", ".", "/")), "Development dependency")


def read_package(raw, root):
    files = {}
    size = 0
    with tarfile.open(fileobj=io.BytesIO(raw), mode="r:gz") as package:
        for entry in package:
            check_path(entry.name)
            require(entry.isfile() and entry.name.startswith("package/"), "Invalid package entry")
            name = entry.name.removeprefix("package/")
            size += entry.size
            require(size <= 256 << 20 and name not in files, "Oversized or duplicate package entry")
            data = package.extractfile(entry).read()
            if name != "src/runtime/service.zip":
                check_content(data, root)
            files[name] = data
    return files


def supports_platform(data, platform):
    """Check a thin Mach-O or the matching slice of a universal media tool without running it."""
    header = PLATFORMS[platform]
    if len(data) < 32:
        return False
    if data.startswith(header):
        return True
    # FAT headers and architecture records use network byte order, including on Apple Silicon.
    magic, count = struct.unpack_from(">II", data)
    entry = {0xcafebabe: ">IIIII", 0xcafebabf: ">IIQQII"}.get(magic)
    if entry is None:
        return False
    stride = struct.calcsize(entry)
    end = 8 + count * stride
    if not count or end > len(data):
        return False
    target = int.from_bytes(header[4:], "little")
    found = False
    for index in range(count):
        cpu, _, offset, size, *_ = struct.unpack_from(entry, data, 8 + stride * index)
        if offset < end or offset + size > len(data):
            return False
        if cpu == target:
            if found or size < 32 or not data.startswith(header, offset):
                return False
            found = True
    return found


def check_payload(root, app, manifest, payload):
    platform, = manifest["platforms"]
    require(platform in PLATFORMS, "Unsupported native platform")
    binary = "bin/" + COMMANDS[app]
    require(manifest["protocol"] == 2 and manifest["runtime"] == "go" and
            manifest["executable"] == binary and manifest["web_root"] == "web" and
            manifest["payload"] == "service.zip", "Invalid native entry")
    require(len(payload) == manifest["byte_size"] <= 128 << 20 and
            hashlib.sha256(payload).hexdigest() == manifest["sha256"], "Payload digest or length")
    require(manifest["media"] == {"directory": "media/bin", "tools": ["ffmpeg", "ffprobe"]},
            "Media declaration")
    executable = {binary, "media/bin/ffmpeg", "media/bin/ffprobe"}
    required = executable | {"web/index.html", "media/manifest.json"}
    kinds = ["agent", "media"]
    extra = {"video-editor": "video", "presentation-workshop": "presentation", "galgame-workshop": "galgame"}
    if app in extra:
        kinds.append(extra[app])
    require([engine["kind"] for engine in manifest["engines"]] == kinds, "Missing or unexpected engine")
    for engine in manifest["engines"]:
        prefix = "engines/" + engine["kind"]
        require(engine["directory"] == prefix and engine["script"] == "engine.py" and
                engine["python"] == "3.13.15", "Invalid engine entry")
        required.update(prefix + "/" + item for item in ("engine.py", "uv.lock", "pyproject.toml"))
        if engine["kind"] == "video":
            for field, script in (("export_script", "export_engine.py"), ("media_script", "media_engine.py")):
                require(engine.get(field) == script, "Video engine entry")
                required.add(prefix + "/" + script)

    digest = hashlib.sha256()
    with zipfile.ZipFile(io.BytesIO(payload)) as archive:
        names = archive.namelist()
        require(len(names) == len(set(names)) and set(names) == set(manifest["files"]) and
                required <= set(names), "Payload file inventory")
        require(sum(item.file_size for item in archive.infolist()) == manifest["expanded_size"] <= 512 << 20,
                "Expanded payload size")
        for name in sorted(names):
            check_path(name)
            entry = archive.getinfo(name)
            mode = 0o100700 if name in executable else 0o100600
            require(entry.orig_filename == name and entry.external_attr >> 16 == mode,
                    "Unexpected file type or mode")
            require(name in (binary, "media/manifest.json") or name.startswith(("web/", "media/bin/",
                    *("engines/" + kind + "/" for kind in kinds))), "Unexpected payload directory")
            data = archive.read(entry)
            check_content(data, root)
            if name == "media/manifest.json":
                tools = json.loads(data)
                require({"media/bin/" + tool for tool in tools} ==
                        {item for item in names if item.startswith("media/bin/")}, "Media inventory")
                for tool, info in tools.items():
                    require(info["sha256"] == manifest["files"]["media/bin/" + tool] and
                            set(info["dependencies"]) <= tools.keys(), "Media dependencies or digest")
            if name == binary:
                require(data.startswith(PLATFORMS[platform]), "Mach-O platform mismatch")
            if name.startswith("media/bin/"):
                require(supports_platform(data, platform), "Media Mach-O platform mismatch")
            if name in required:
                require(data, "Empty required file")
            hashed = hashlib.sha256(data)
            require(hashed.hexdigest() == manifest["files"][name], "Payload member digest")
            if name.startswith("web/"):
                digest.update(name.encode() + b"\0" + hashed.digest())
    require(digest.hexdigest() == manifest["web_input_sha256"], "Web input digest")


def check_service(root, row, service, files):
    app = row["application"]
    platform = service["platform"]
    require(platform in PLATFORMS and service["runtime"] == "go", "Service platform or runtime")
    directory = root / "repos" / app / ".runtime/native-service-package" / platform
    require(Path(service["manifest"]).resolve(strict=True) == directory / "service.json",
            "Service receipt outside selected application")
    manifest = files["src/runtime/service.json"]
    require(manifest == (directory / "service.json").read_bytes(), "Packaged service manifest differs")
    meta = json.loads(manifest)
    require(meta["id"] == "dsh-" + app and meta["package"] == row["package"] and
            meta["version"] == row["version"] and meta["platforms"] == [platform], "Service identity")
    require(meta["source_revisions"] == service["source_revisions"] == row["go_revisions"] and
            meta["web_input_sha256"] == service["web_input_sha256"] == row["web_input_sha256"] and
            meta["sha256"] == service["sha256"], "Service provenance")
    check_payload(root, app, meta, files["src/runtime/service.zip"])
    return {"platform": platform, "payload_sha256": meta["sha256"], "payload_bytes": meta["byte_size"],
            "web_input_sha256": meta["web_input_sha256"], "files": len(meta["files"])}


def verify_connectors(root, receipt, consumer):
    revisions = provider_revisions(root)
    rows = json.loads(receipt.read_bytes())
    require(len(rows) == len(PROVIDERS) and {r.get("application") for r in rows} == set(PROVIDERS),
            "Require current Core and six native connector receipts")
    services = json.loads(receipt.with_name("native-services.json").read_bytes())
    require(len(services) == len(COMMANDS) and {r["application"] for r in services} == set(COMMANDS),
            "Require six service receipts")
    require(json.loads(receipt.with_name("native-six-apps.json").read_bytes()) ==
            [r for r in rows if r["application"] != CORE], "Six-app receipt mismatch")
    by_app = {r["application"]: r for r in services}
    summary = []
    for row in rows:
        app = row["application"]
        repo = root / "repos" / app
        package = "@dsh-plugin-fpl/dsh-" + ("core" if app == CORE else app)
        require(row["connector_revision"] == revisions[app] and row["go_revisions"] == revisions,
                "Connector revisions differ from selected HEADs")
        require(row["package"] == package and row["servicePayload"] is (app != CORE) and
                row["mode"] == ("library" if app == CORE else "native-payload"), "Connector identity or mode")
        artifact = Path(row["artifact"]).resolve(strict=True)
        require(artifact.parent.parent == root / ".runtime/native-plugin-packages" / app and
                artifact.is_file() and artifact.stat().st_size <= 256 << 20, "Unexpected artifact path")
        raw = artifact.read_bytes()
        sha = hashlib.sha256(raw).hexdigest()
        require(artifact.parent.name == sha and
                row["integrity"] == "sha512-" + base64.b64encode(hashlib.sha512(raw).digest()).decode(),
                "Connector integrity")
        files = read_package(raw, root)
        meta = json.loads(files["package.json"])

        def committed(name):
            return subprocess.check_output(["git", "show", revisions[app] + ":" + name], cwd=repo)

        check_metadata(meta, json.loads(committed("package.json")))
        require(meta["name"] == package and meta["version"] == row["version"], "Package identity")
        result = {"application": app, "package": package, "version": meta["version"],
                  "tarball_sha256": sha, "source_head": revisions[app]}
        if app == CORE:
            require(not any(name.endswith(("/service.zip", "/service.json")) for name in files),
                    "Standalone Core must not be packaged")
            runtime = meta["exports"]["./dsh-runtime"].removeprefix("./")
            require(files["lib/index.js"] and files["lib/native-tools.js"] and files[runtime], "Missing Core entry")
            verify_import(repo, consumer, meta, files)
        else:
            require(files["src/index.mjs"] and files["src/native-tools.json"] == committed("src/native-tools.json"),
                    "Native tools differ from committed contract")
            result.update(check_service(root, row, by_app[app], files))
        summary.append(result)
    return summary


def verify_import(repo, consumer, meta, files):
    modules = consumer / "node_modules"
    for name, data in files.items():
        target = modules / meta["name"] / name
        target.parent.mkdir(parents=True, exist_ok=True)
        with target.open("xb") as stream:
            stream.write(data)
    peers = {name for name, spec in meta["peerDependenciesMeta"].items() if spec.get("optional")}
    require(OPTIONAL <= peers, "Required optional providers")
    for name in (meta["dependencies"].keys() | meta["peerDependencies"].keys()) - peers:
        check_path(name)
        target = modules / name
        target.parent.mkdir(parents=True, exist_ok=True)
        target.symlink_to((repo / "node_modules" / name).resolve(strict=True), target_is_directory=True)
    script = """
        for (const peer of JSON.parse(process.argv[1])) {
          try { import.meta.resolve(peer); } catch (error) {
            if (error.code === 'ERR_MODULE_NOT_FOUND') continue;
            throw error;
          }
          throw Error('Unexpected optional peer');
        }
        await import('@dsh-plugin-fpl/dsh-core');
        await import('@dsh-plugin-fpl/dsh-core/dsh-runtime');
    """
    result = subprocess.run(["node", "--no-global-search-paths", "--input-type=module", "-e", script,
                             json.dumps(sorted(peers))], cwd=consumer, capture_output=True, timeout=30,
                            env={"PATH": os.environ["PATH"], "HOME": str(consumer)})
    require(result.returncode == 0, "Packed Core import without optional peers failed")
