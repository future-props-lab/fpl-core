"""Temporary Go identities and synthetic projects. Only Chrome response delivery is faulted."""

import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

import pytest

from acceptance_paths import ROOT, SUITE
from browser_evidence import attach_browser_file, check_browser_result
from go_page_fixture import Fixture

APPS = ("audio-annotation", "visual-workshop", "video-editor", "galgame-workshop", "presentation-workshop", "thought-workshop")
ENTRIES = ("home", "library")
EXTRA = {
    "presentation-workshop": ("copy", "template", "example", "conflict"),
    "audio-annotation": ("project-json", "recognition-json"),
}


def drop_detail(app, entry):
    return app != "audio-annotation" and entry != "home"


@pytest.mark.twp("project-create-recovery.all")
def test_project_create_recovery(twp_evidence):
    for name in ("FPL_TEST_WEB_ROOT", "FPL_TEST_MEDIA_ENGINE_PYTHON", "FPL_TEST_MEDIA_TOOL_DIRECTORY"):
        if not Path(os.environ.get(name, "")).is_absolute():
            pytest.fail(f"请提供显式测试路径 {name}")
    twp_evidence.step("准备六个隔离 Go 服务和合成账号", "使用当前工作树和显式指定的网页产物，在 Chrome 拦截成功应答。")
    # The pytest adapter reads attachments after teardown. Keep only the allowlisted
    # public receipts outside the auto-removed private accounts and service roots.
    parent = ROOT / ".local/project-create-recovery"
    parent.mkdir(parents=True, exist_ok=True)
    output = Path(tempfile.mkdtemp(dir=parent))
    with tempfile.TemporaryDirectory(dir=parent) as temp:
        fixture = Fixture(applications=APPS, working_tree=True, runtime_parent=Path(temp))
        try:
            manifest = fixture.prepare()
            result = subprocess.run(
                ["node", SUITE / "scripts/verify-project-create-recovery.mjs", manifest, output],
                cwd=ROOT, capture_output=True, text=True, timeout=900,
            )
            secrets = [v for app in fixture.apps.values() for v in app["cookies"].values() if v]
            cases = [
                (app, entry) for app in APPS
                for entry in ENTRIES + EXTRA.get(app, ())
            ]
            files = [output / "summary.json"]
            for name in ("go-versions.json", "web-versions.json"):
                files.append(shutil.copyfile(fixture.directory / name, output / name))
            for app, entry in cases:
                stages = ("uncertain", "opened", "reread") if drop_detail(app, entry) else ("uncertain", "opened")
                for stage in stages:
                    files.append(output / f"{app}-{entry}-{stage}.png")
            for path in files:
                if path.is_file() and not path.is_symlink():
                    attach_browser_file(path, twp_evidence, secrets)
            check_browser_result(result, secrets)
            for path in files:
                assert path.is_file() and not path.is_symlink() and path.stat().st_size > 0, path.name
            rows = json.loads((output / "summary.json").read_text())["tests"]
            assert [(row["app"], row["entry"]) for row in rows] == cases
            assert len({row["operationSha256"] for row in rows}) == len(cases)
            for row in rows:
                for key in ("operationSha256", "bodySha256"):
                    assert re.fullmatch(r"[0-9a-f]{64}", row[key])
                assert row["passed"] and row["sameOperationAndBody"] and row["createdCount"] == 1
                assert row["dropFirstDetail"] == drop_detail(row["app"], row["entry"])
                assert len(row["posts"]) == 2 and len(row["detailReads"]) == (2 if row["dropFirstDetail"] else 1)
                if row["app"] == "audio-annotation":
                    assert row["recordingVerified"] and len(row["uploads"]) == 1 and 200 <= row["uploads"][0] < 300
                    if row["entry"] == "recognition-json":
                        assert row["sourceKind"] == "json" and row["segmentFieldsOnly"]
                if row["entry"] in ("template", "example"):
                    assert row["sourceRemoved"]
                if row["entry"] == "conflict":
                    assert row["sourcePreserved"]
                assert all(200 <= status < 300 for status in row["posts"] + row["detailReads"])
                twp_evidence.step(f'{row["app"]} {row["entry"]} 同号重试，核对唯一新增记录',
                                  f'详情读取 {len(row["detailReads"])} 次，打开 {row["destination"]}')
        finally:
            fixture.close()
