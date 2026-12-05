"""Actual DSH packages call native Go APIs using explicit isolated app pairing."""

from pathlib import Path
import json, os, subprocess, sys
import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
from go_page_fixture import Fixture


@pytest.fixture(scope="session")
def native_harness():
    f = Fixture()
    try:
        yield f.prepare()
    finally:
        f.close()


@pytest.mark.parametrize(
    "application",
    [
        pytest.param(app, marks=pytest.mark.twp("four-native-harness." + app))
        for app in [
            "visual-workshop",
            "video-editor",
            "presentation-workshop",
            "thought-workshop",
        ]
    ],
)
def test_native_harness(native_harness, application, twp_evidence):
    twp_evidence.attach(
        Path(native_harness).parent / "go-versions.json", mime="application/json"
    )
    twp_evidence.step(
        "Read and create through the packed plugin and actual DSH executor",
        "Native Go provider; generated identity; lifecycle control supplied by isolated fixture.",
    )
    result = subprocess.run(
        ["node", "scripts/verify-four-apps-harness.mjs"],
        cwd=ROOT,
        env={
            **os.environ,
            "FPL_HARNESS_SCENARIO": "native",
            "FPL_NATIVE_APPLICATION": application,
            "FPL_NATIVE_MANIFEST": str(native_harness),
        },
        capture_output=True,
        text=True,
        timeout=90,
    )
    report = ROOT / ".local/four-apps/harness-native/report.json"
    if report.exists():
        twp_evidence.attach(report, mime="application/json")
    assert result.returncode == 0, result.stderr[-5000:]
    assert json.loads(report.read_text())["passed"]


@pytest.mark.parametrize(
    "scenario",
    [
        pytest.param(
            "native-core", marks=pytest.mark.twp("four-native-harness.core-bridge")
        ),
        pytest.param(
            "native-assembled", marks=pytest.mark.twp("four-native-harness.assembled")
        ),
    ],
)
def test_actual_core_bridge(native_harness, scenario, twp_evidence):
    twp_evidence.attach(
        Path(native_harness).parent / "go-versions.json", mime="application/json"
    )
    core = json.loads(Path(native_harness).read_text())["_core"]
    twp_evidence.step(
        "Load the actual Core plugin and use provider-issued bridge credentials",
        "No application token or injected Core service may replace the real authenticated bridge.",
    )
    result = subprocess.run(
        ["node", "scripts/verify-four-apps-harness.mjs"],
        cwd=ROOT,
        env={
            **os.environ,
            "FPL_HARNESS_SCENARIO": scenario,
            "FPL_NATIVE_MANIFEST": str(native_harness),
            "FPL_NATIVE_CORE_ORIGIN": core["origin"],
        },
        capture_output=True,
        text=True,
        timeout=90,
    )
    report = ROOT / (".local/four-apps/harness-" + scenario + "/report.json")
    if report.exists():
        twp_evidence.attach(report, mime="application/json")
    assert result.returncode == 0, result.stderr[-5000:]
    assert json.loads(report.read_text())["passed"]
