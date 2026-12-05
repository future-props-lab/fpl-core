"""Bundle installed macOS FFmpeg tools with their non-system Mach-O dependencies."""

import argparse
import hashlib
import json
import shutil
import subprocess
from pathlib import Path

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("output", type=Path)
parser.add_argument("--tool-directory", type=Path)
args = parser.parse_args()
output = args.output
output.mkdir(parents=True, exist_ok=True)
if args.tool_directory is not None:
    if not args.tool_directory.is_absolute() or not args.tool_directory.is_dir():
        raise ValueError("媒体工具输入必须是显式绝对目录")
    pending = [args.tool_directory / name for name in ["ffmpeg", "ffprobe"]]
else:
    # Keep the existing desktop builder contract. Native service payloads pass
    # an explicit directory and never discover their tool inputs through PATH.
    pending = [Path(shutil.which(name) or "") for name in ["ffmpeg", "ffprobe"]]
if any(not p.is_file() for p in pending):
    raise SystemExit("构建机需要 FFmpeg 与 ffprobe，安装包将包含其运行副本。")
seen = {}
manifest = {}
while pending:
    source = pending.pop().resolve()
    if source.name in seen:
        if seen[source.name] != source:
            raise ValueError("媒体动态库名称冲突：" + source.name)
        continue
    seen[source.name] = source
    target = output / source.name
    shutil.copy2(source, target)
    target.chmod(0o755)
    lines = subprocess.check_output(
        ["/usr/bin/otool", "-L", source], text=True
    ).splitlines()[1:]
    dependencies = []
    for line in lines:
        dependency = line.strip().split(" (", 1)[0]
        if dependency.startswith(("/System/", "/usr/lib/")):
            continue
        if dependency == str(source) or dependency == str(source.resolve()):
            continue
        path = Path(dependency)
        if not path.is_absolute() or not path.is_file():
            raise ValueError("无法解析媒体动态库：" + dependency)
        resolved = path.resolve()
        subprocess.run(
            [
                "/usr/bin/install_name_tool",
                "-change",
                dependency,
                "@loader_path/" + resolved.name,
                target,
            ],
            check=True,
            capture_output=True,
        )
        dependencies.append(resolved.name)
        pending.append(resolved)
    if target.suffix == ".dylib":
        subprocess.run(
            [
                "/usr/bin/install_name_tool",
                "-id",
                "@loader_path/" + target.name,
                target,
            ],
            check=True,
            capture_output=True,
        )
    manifest[target.name] = {"dependencies": dependencies}
# install_name_tool invalidates upstream signatures. Resources are not reliably
# discovered by codesign --deep, so sign every relocated binary explicitly.
for name, item in manifest.items():
    target = output / name
    subprocess.run(
        ["/usr/bin/codesign", "--force", "--sign", "-", target],
        check=True,
        capture_output=True,
    )
    subprocess.run(
        ["/usr/bin/codesign", "--verify", "--strict", target],
        check=True,
        capture_output=True,
    )
    target.chmod(0o700 if name in {"ffmpeg", "ffprobe"} else 0o600)
    item["sha256"] = hashlib.sha256(target.read_bytes()).hexdigest()
(output.parent / "manifest.json").write_text(json.dumps(manifest, indent=2))
