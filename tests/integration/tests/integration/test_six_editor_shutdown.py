"""Current working-tree browsers and Go backends, with generated identities and stores."""
import json
import os
from pathlib import Path
import subprocess

import pytest

from acceptance_paths import ROOT, SUITE
from browser_evidence import attach_browser_file, check_browser_result
from go_page_fixture import Fixture, APPS

SELECTED = [os.environ["FPL_SHUTDOWN_APPLICATION"]] if os.environ.get("FPL_SHUTDOWN_APPLICATION") else list(APPS)


@pytest.fixture(scope="module")
def working_editors():
    fixture = Fixture(applications=SELECTED, working_tree=True)
    try:
        yield fixture, fixture.prepare()
    finally:
        fixture.close()


def stop_fixture(fixture, application):
    # CLI restarts are not children of the original Fixture. Always reap them,
    # even after a Chrome error or timeout, and only target this run's store.
    control = fixture.apps[application]["control"]
    data = Path(control["dataRoot"]).resolve()
    binary = Path(control["binary"]).resolve()
    root = fixture.directory.resolve()
    if application not in APPS or data != root / application or binary != root / APPS[application]:
        raise RuntimeError("Unexpected shutdown fixture paths")

    def cli(*args):
        return subprocess.run(
            [binary, *args, "--data-root", data],
            capture_output=True, check=True, timeout=60,
            env={**fixture.env, **control["environment"]},
        )

    cli("stop", "--discard")
    assert json.loads(cli("status").stdout)["running"] is False


@pytest.mark.parametrize("application", [
    pytest.param(app, marks=pytest.mark.twp("six-editor-shutdown." + app)) for app in SELECTED
])
def test_immediate_stop_and_two_windows(working_editors, application, twp_evidence):
    fixture, manifest = working_editors
    out = fixture.directory / "shutdown-evidence"
    twp_evidence.step(
        "真实编辑页输入后立即停服，再从新窗口读取",
        "两个独立窗口均保存；同文档冲突保留双方输入，用户选择版本后再停服重开。",
    )
    try:
        result = subprocess.run(
            ["node", SUITE / "scripts/verify-six-editor-shutdown.mjs", manifest, application, out],
            cwd=ROOT, capture_output=True, text=True, timeout=240,
        )
    finally:
        stop_fixture(fixture, application)

    secrets = [v for v in fixture.apps[application]["cookies"].values() if len(v) >= 8]
    for name in ["result.json", "immediate.png", "two-windows.png", "conflict.png", "trace.zip", "failure.png"]:
        path = out / application / name
        if path.exists():
            attach_browser_file(path, twp_evidence, secrets)
    for source in ("go-versions.json", "web-versions.json"):
        twp_evidence.attach(fixture.directory / source, mime="application/json")
    check_browser_result(result, secrets)
    for name in ("immediate.png", "two-windows.png", "conflict.png", "trace.zip"):
        assert (out / application / name).stat().st_size > 0, name
    report = json.loads((out / application / "result.json").read_text())
    assert report["app"] == application and report["status"] == "passed"
    assert all(set(row) == {"method", "path", "status"} for row in report["requests"])
    expected = [
        "immediate-stop-reopen",
        "two-windows-independent-stop-reopen",
        "same-document-conflict-preserves-both",
        "resolve-conflict-stop-reopen",
        "discard-one-window-saves-other",
    ]
    if application == "visual-workshop":
        expected.append("eleven-second-save-stop-reopen")
    if application == "presentation-workshop":
        expected.append("readonly-preview-allows-stop")
    assert report["steps"] == expected
