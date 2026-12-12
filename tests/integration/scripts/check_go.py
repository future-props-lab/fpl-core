"""Run the fixed local Go module combination without downloading a toolchain."""

from __future__ import annotations

import argparse
import json
from pathlib import Path
import subprocess
import sys

from go_environment import go_environment


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--race", action="store_true", help="检查并发数据竞争")
    parser.add_argument("--list", action="store_true", help="只列出固定模块与验证命令")
    parser.add_argument("--workspace", type=Path, default=Path(__file__).resolve().parents[1])
    args = parser.parse_args()
    root = args.workspace.resolve()
    executable, environment = go_environment(root)
    workspace = subprocess.run(
        [executable, "work", "edit", "-json"],
        cwd=root,
        env=environment,
        check=True,
        capture_output=True,
        text=True,
    )
    manifest = json.loads(workspace.stdout)
    patterns = []
    for module in manifest["Use"]:
        directory = (root / module["DiskPath"]).resolve()
        relative = directory.relative_to(root)
        if not (directory / "go.mod").is_file():
            parser.error(f"固定模块缺失：{relative}")
        patterns.append("./" + relative.as_posix() + "/...")
    command = [executable, "test", *(["-race"] if args.race else []), *patterns]
    if args.list:
        print(json.dumps({"go_version": manifest["Go"], "packages": patterns, "race": args.race}, ensure_ascii=False, indent=2))
        return 0
    return subprocess.run(command, cwd=root, env=environment, check=False).returncode


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        print(f"Go 组合验证未能运行：{error}", file=sys.stderr)
        raise SystemExit(1)
