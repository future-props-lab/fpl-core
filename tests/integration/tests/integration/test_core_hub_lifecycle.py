"""Retained acceptance IDs, migrated from the retired Hub to application-owned Core."""
import json
import os
from pathlib import Path
import subprocess
import tempfile

import pytest

from acceptance_paths import ROOT, SUITE
from go_environment import isolated_go
from go_evidence import verified_tests
from node_evidence import require_connector, verified_tap

CORE = ROOT / "repos/fpl-core"
APPS = {"visual-workshop", "video-editor", "presentation-workshop", "thought-workshop",
        "galgame-workshop", "audio-annotation"}


def evidence_for(request):
    try:
        return request.getfixturevalue("twp_evidence")
    except pytest.FixtureLookupError:
        return None


def invoke(args, env, cwd, name):
    # Host and Go diagnostics may contain session material. Keep only safe results.
    result = subprocess.run(args, env=env, cwd=cwd, capture_output=True, timeout=600)
    if result.returncode:
        pytest.fail(f"{name} 失败（退出码 {result.returncode}）。请单独复查该验收命令。")
    return result


def record(evidence, name, details):
    if evidence:
        parent = ROOT / ".local/embedded-dsh"
        parent.mkdir(parents=True, exist_ok=True)
        receipt = Path(tempfile.mkdtemp(dir=parent)) / (name + ".json")
        receipt.write_text(json.dumps(details, indent=2))
        evidence.step(name, "隔离状态，无真实模型、用户数据或独立 Core 进程。")
        evidence.attach(receipt, mime="application/json")


@pytest.mark.twp("unified-hub.lifecycle")
def test_core_hub_lifecycle(request, tmp_path):
    evidence = evidence_for(request)
    env = {key: os.environ[key] for key in ("PATH", "FPL_DSH_BIN", "FPL_DSH_RECEIPTS") if key in os.environ}
    env["FPL_ACCEPTANCE_ROOT"] = str(ROOT)
    name = "actual-packed-dsh-application-lifecycle"
    screenshot = tmp_path / "dsh-execution-report.png"
    result = invoke(["node", str(SUITE / "scripts/verify-embedded-dsh.mjs"), str(screenshot)], env, ROOT, name)
    report = json.loads(result.stdout)
    if report["passed"] is not True or report["standaloneCoreRegistered"] is not False:
        pytest.fail("DSH 内嵌工坊验证失败")
    if {call["app"] for call in report["calls"]} != APPS:
        pytest.fail("六工坊未全部完成工具调用")
    record(evidence, name, report)
    if evidence:
        evidence.step("核对六个只读工具的返回结果", "截图为真实 DSH 调用的数据报告，数据由本机合成 HTTP 提供。")
        evidence.attach(screenshot, mime="image/png")


@pytest.mark.twp("unified-hub.safety")
def test_core_hub_safety(request):
    require_connector(CORE)
    evidence = evidence_for(request)
    with tempfile.TemporaryDirectory(prefix="fpl-safety-") as home:
        go, env = isolated_go(ROOT, home)
        env["DSH_HOME"] = str(Path(home) / "dsh")
        name = "provider-save-gates-and-unknown-task-restart"
        result = invoke([go, "test", "-json", "-count=1", "./packages/go/apphost", "./packages/go/embedded"],
                        env, CORE, name)
        checked = verified_tests(result, {
            "github.com/future-props-lab/fpl-core/packages/go/apphost": [
                "TestExplicitOwnerAliasesRejectAccountMergingAndChains",
                "TestControlledStopWaitsForSaveAndResumesOnlyCompletedLeases",
                "TestStopReportsActualSaveFailureWithoutDiscardingLease",
                "TestEditorBarrierRequiresEveryDurableSaveAndKeepsDisconnectedWindows",
            ],
            "github.com/future-props-lab/fpl-core/packages/go/embedded": [
                "TestEmbeddedUnknownModelTaskSurvivesRestartWithoutResubmission",
            ],
        })
        record(evidence, name, {"requiredTests": checked})
        name = "local-artifacts-cancellation-tamper-and-download"
        suites = ["tests/embedded-dsh-runtime.test.mjs", "tests/app-distribution.test.mjs"]
        result = invoke(["node", "--test", "--test-reporter=tap", *suites], env, CORE, name)
        record(evidence, name, {"suites": suites, "passed": verified_tap(result, minimum=6)})


@pytest.mark.twp("packed-embedded-go.lifecycle")
def test_embedded_go_connectors(request):
    from embedded_go import verify_embedded_go

    report = verify_embedded_go()
    assert report["sameRevisions"] is True, "Connector and Go revisions differ"
    assert report["passed"] is True and report["standaloneCoreRegistered"] is False
    assert report["registrations"] == [sorted(APPS), sorted(APPS - {"visual-workshop"}), []]
    assert sorted(report["readyAfterDetach"]) == sorted(APPS)
    assert sorted(call["app"] for call in report["calls"] if call["createdAndListed"]) == sorted(APPS)
    assert [call["app"] for call in report["calls"] if call["rejectedThenApproved"]] == ["visual-workshop"]
    assert all(call["retainedAfterDetach"] for call in report["calls"])
    record(evidence_for(request), "packed-dsh-six-go", report)
