"""Run the fixed local Go module combination without downloading a toolchain."""

from __future__ import annotations

import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--race", action="store_true", help="检查并发数据竞争")
    parser.add_argument("--list", action="store_true", help="只列出固定模块与验证命令")
    args = parser.parse_args()
    bundled = ROOT / ".runtime/toolchains/go1.27.4/go/bin/go"
    executable = os.environ.get("FPL_GO") or shutil.which("go") or str(bundled)
    if not Path(executable).is_file():
        parser.error("Go 工具链不可用；请安装 go.work 声明的版本，或设置 FPL_GO。")
    environment = {
        **os.environ,
        "GOTOOLCHAIN": "local",
        "GOPROXY": os.environ.get("GOPROXY", "off"),
        "GOMODCACHE": os.environ.get("GOMODCACHE", str(ROOT / ".runtime/go-mod-cache")),
        "GOCACHE": os.environ.get("GOCACHE", str(ROOT / ".runtime/go-build-cache")),
    }
    workspace = subprocess.run(
        [executable, "work", "edit", "-json"],
        cwd=ROOT,
        env=environment,
        check=True,
        capture_output=True,
        text=True,
    )
    patterns = []
    for module in json.loads(workspace.stdout)["Use"]:
        directory = (ROOT / module["DiskPath"]).resolve()
        relative = directory.relative_to(ROOT)
        if not (directory / "go.mod").is_file():
            parser.error(f"固定模块缺失：{relative}")
        patterns.append("./" + relative.as_posix() + "/...")
    command = [executable, "test", *(["-race"] if args.race else []), *patterns]
    if args.list:
        print(json.dumps({"go_version": json.loads(workspace.stdout)["Go"], "packages": patterns, "race": args.race}, ensure_ascii=False, indent=2))
        return 0
    return subprocess.run(command, cwd=ROOT, env=environment, check=False).returncode


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        print(f"Go 组合验证未能运行：{error}", file=sys.stderr)
        raise SystemExit(1)
