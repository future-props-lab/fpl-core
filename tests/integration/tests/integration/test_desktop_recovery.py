"""Local recovery and the user-approved six-product UI, with real provider boundaries."""

import json
import subprocess
from pathlib import Path

import pytest

from acceptance_paths import ROOT


@pytest.mark.twp("desktop-recovery.ui")
@pytest.mark.parametrize(
    "product",
    [
        "visual-workshop",
        "video-editor",
        "presentation-workshop",
        "thought-workshop",
        "galgame-workshop",
        "audio-annotation",
    ],
)
def test_updated_desktop_ui(product, request):
    result = subprocess.run(
        ["node", str(ROOT / "tests/desktop_recovery_ui.mjs"), product],
        cwd=ROOT,
        capture_output=True,
        text=True,
        timeout=180,
        check=False,
    )
    assert result.returncode == 0, result.stderr[-6000:]
    output = ROOT / "repos" / product / ".local/desktop-recovery-ui"
    value = json.loads((output / "result.json").read_text())
    assert (
        value["passed"]
        and value["originalCharacter"]
        and not value["errors"]
        and not value["failedAssets"]
    )
    try:
        evidence = request.getfixturevalue("twp_evidence")
    except pytest.FixtureLookupError:
        return
    evidence.step("启动独立桌面候选", "使用隔离账号与数据，包含包内 Python 和 Core")
    evidence.step(
        "检查首页、图像和添加连接菜单",
        "三区入口、原角色素材、两个连接类型及应用设置菜单可用",
    )
    evidence.attach(output / "result.json", mime="application/json")
    for name in [
        "home-light.png",
        "home-dark.png",
        "home-narrow.png",
        "loading.png",
        "connection-menu.png",
        "projects.png",
    ]:
        evidence.attach(output / name, mime="image/png")


@pytest.mark.twp("desktop-recovery.cache-upgrade")
def test_http_cache_upgrade(request):
    result = subprocess.run(
        ["node", str(ROOT / "tests/desktop_cache_upgrade.mjs")],
        cwd=ROOT,
        capture_output=True,
        text=True,
        timeout=180,
        check=False,
    )
    assert result.returncode == 0, result.stderr[-3000:]
    output = ROOT / "repos/audio-annotation/.local/desktop-cache-upgrade/result.json"
    assert all(json.loads(output.read_text()).values())
    try:
        evidence = request.getfixturevalue("twp_evidence")
    except pytest.FixtureLookupError:
        return
    evidence.step(
        "重现旧占位图 HTTP 缓存", "使用保留的旧候选和隔离状态保存占位图与本地数据"
    )
    evidence.step(
        "升级同一状态目录", "新候选加载原素材，localStorage 标记和原账号身份保持"
    )
    evidence.attach(output, mime="application/json")
