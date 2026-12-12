"""Local Go selection shared by the prepared suite and workspace launchers."""

import json
import os
from pathlib import Path
import re
import runpy
import shutil
import subprocess

_SUITE = Path(__file__).resolve().parents[1]
CORE_SOURCE = _SUITE / "repos/fpl-core" if (_SUITE / "repos").is_dir() else _SUITE.parents[1]
_MODULES = runpy.run_path(str(CORE_SOURCE / "scripts/workshop_modules.py"))
COMMANDS = _MODULES["COMMANDS"]
write_workspace = _MODULES["write_workspace"]


def acceptance_root(suite: Path = _SUITE) -> Path:
    """Resolve the combination independently of the caller's current directory."""
    suite = suite.resolve()
    if "FPL_ACCEPTANCE_ROOT" in os.environ:
        override = os.environ["FPL_ACCEPTANCE_ROOT"]
        root = Path(override)
        if not root.is_absolute() or not (root / "go.work").is_file() or not (root / "repos/fpl-core").is_dir():
            raise ValueError("FPL_ACCEPTANCE_ROOT 必须为含 go.work 和 repos/fpl-core 的组合绝对目录。")
        return root.resolve()
    if (suite / "repos/fpl-core").is_dir():
        return suite
    if suite.parts[-4:] == ("repos", "fpl-core", "tests", "integration"):
        return suite.parents[3]
    return suite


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


def isolated_go(root, home):
    go, configured = go_environment(root)
    keys = ("HOME", "PATH", "GOWORK", "GOTOOLCHAIN", "GOPROXY", "GONOPROXY", "GOSUMDB",
            "GOTELEMETRY", "GOCACHE", "GOMODCACHE")
    env = {key: configured[key] for key in keys if key in configured}
    env["GOENV"] = "off"
    # Locate the offline toolchain caches before moving HOME to the fixture.
    if not env.get("GOCACHE") or not env.get("GOMODCACHE"):
        caches = subprocess.check_output([go, "env", "-json", "GOCACHE", "GOMODCACHE"],
                                         cwd=root, env=env, timeout=15)
        env.update(json.loads(caches))
    env.update(HOME=home, TMPDIR=home, TEMP=home, TMP=home)
    return go, env
