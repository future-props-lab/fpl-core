from pathlib import Path
import json, subprocess, os
import pytest

ROOT = Path(__file__).resolve().parents[2]


@pytest.mark.parametrize(
    "version",
    [
        pytest.param("0.2.2-rc.5", marks=pytest.mark.twp("four-harness.host")),
        pytest.param("0.2.2-rc.1", marks=pytest.mark.twp("four-harness.host-rc1")),
    ],
)
def test_four_real_harness_plugins(version, twp_evidence):
    result = subprocess.run(
        ["node", "scripts/verify-four-apps-harness.mjs"],
        cwd=ROOT,
        env={**os.environ, "FPL_HARNESS_VERSION": version},
        capture_output=True,
        text=True,
        timeout=90,
    )
    twp_evidence.step(
        "Load four packed plugins in DSH and execute public reads",
        "Host is real; providers and lifecycle capability are synthetic.",
    )
    report = ROOT / (
        ".local/four-apps/harness"
        + ("" if version == "0.2.2-rc.5" else "-" + version)
        + "/report.json"
    )
    if report.exists():
        twp_evidence.attach(report, mime="application/json")
    assert result.returncode == 0, result.stderr[-5000:]
    assert json.loads(report.read_text())["passed"]


@pytest.mark.parametrize(
    "version",
    [
        pytest.param(
            "0.2.2-rc.5", marks=pytest.mark.twp("four-harness.visual-migration")
        ),
        pytest.param(
            "0.2.2-rc.1", marks=pytest.mark.twp("four-harness.visual-migration-rc1")
        ),
    ],
)
def test_visual_migration_in_real_harness(version, twp_evidence):
    result = subprocess.run(
        ["node", "scripts/verify-four-apps-harness.mjs"],
        cwd=ROOT,
        env={
            **os.environ,
            "FPL_HARNESS_SCENARIO": "migration",
            "FPL_HARNESS_VERSION": version,
        },
        capture_output=True,
        text=True,
        timeout=90,
    )
    twp_evidence.step(
        "Recover legacy binding and run approved mutation through the new visual plugin",
        "Real DSH transport and agent; synthetic provider; unknown tasks must not replay.",
    )
    report = ROOT / (
        ".local/four-apps/harness-migration"
        + ("" if version == "0.2.2-rc.5" else "-" + version)
        + "/report.json"
    )
    if report.exists():
        twp_evidence.attach(report, mime="application/json")
    assert result.returncode == 0, result.stderr[-5000:]
    value = json.loads(report.read_text())
    assert (
        value["passed"]
        and value["legacyBindingPreserved"]
        and not value["unknownTasksReplayed"]
    )
    assert value["writes"] == 1
