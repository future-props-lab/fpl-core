"""Local Go selection shared by the prepared suite and workspace launchers."""

import os
from pathlib import Path
import re
import runpy
import shutil

_SUITE = Path(__file__).resolve().parents[1]
CORE_SOURCE = _SUITE / "repos/fpl-core" if (_SUITE / "repos").is_dir() else _SUITE.parents[1]
_MODULES = runpy.run_path(str(CORE_SOURCE / "scripts/workshop_modules.py"))
COMMANDS = _MODULES["COMMANDS"]
write_workspace = _MODULES["write_workspace"]


def go_environment(root: Path) -> tuple[str, dict[str, str]]:
    work = root / "go.work"
    if not work.is_file():
        raise ValueError("缺少 go.work，请先准备组合目录或指定 --workspace。")
    declaration = re.search(r"^\s*go\s+(\d+\.\d+(?:\.\d+)?)\b", work.read_text(), re.MULTILINE)
    if not declaration:
        raise ValueError("go.work 缺少有效的 Go 版本声明。")
    version = declaration.group(1)
    configured = os.environ.get("FPL_GO")
    if configured:
        executable = shutil.which(configured)
    else:
        bundled = root / ".runtime/toolchains" / ("go" + version) / "go/bin/go"
        executable = shutil.which("go") or shutil.which(str(bundled))
    if not executable:
        raise ValueError(f"请安装满足 go.work 声明的 Go {version}，或设置 FPL_GO 指向可执行文件。")

    env = {
        **os.environ,
        "GOWORK": str(work),
        "GOTOOLCHAIN": "local",
        "GOPROXY": "off",
        "GONOPROXY": "none",
        "GOSUMDB": "off",
        "GOTELEMETRY": "off",
    }
    for key, cache in (("GOMODCACHE", "go-mod-cache"), ("GOCACHE", "go-build-cache")):
        directory = root / ".runtime" / cache
        if directory.is_dir() and not env.get(key):
            env[key] = str(directory)
    return os.path.abspath(executable), env
