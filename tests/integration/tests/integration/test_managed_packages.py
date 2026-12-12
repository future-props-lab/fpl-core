"""Verify the selected provider HEADs, never a cached installed profile."""

import json
import os
from pathlib import Path
import tempfile

import pytest

from acceptance_paths import ROOT
from connector_receipts import verify_connectors


@pytest.mark.twp("distribution.payloads")
def test_seven_self_contained_payloads(twp_evidence):
    receipt = Path(os.environ.get("FPL_DSH_RECEIPTS", ROOT / ".runtime/plugin-builds/native-connectors.json"))
    with tempfile.TemporaryDirectory(prefix="fpl-core-consumer-") as consumer:
        rows = verify_connectors(ROOT, receipt, Path(consumer))
    for row in rows:
        twp_evidence.step(row["application"], "核对提交、包身份、摘要、入口及分发文件清单。")
    twp_evidence.step("实际导入打包 Core", "缺少可选 inventory 和 MCP 提供方时仍可加载。")
    parent = ROOT / ".local/connector-receipts"
    parent.mkdir(parents=True, exist_ok=True)
    report = Path(tempfile.mkdtemp(dir=parent)) / "payloads.json"
    report.write_text(json.dumps(rows, indent=2))
    twp_evidence.attach(report, mime="application/json")
