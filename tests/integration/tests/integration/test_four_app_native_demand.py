"""Real packed Core/four plugins in both actual DSH hosts, provider-owned Go CLI."""

from pathlib import Path
import json, os, subprocess, sys
import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
from go_page_fixture import Fixture


@pytest.fixture(scope="session")
def native_demand():
    # Production control rejects .local installation paths; ephemeral system runtime
    # holds only fresh generated Go roots and exact committed provider snapshots.
    f = Fixture(runtime_parent=Path("/private/tmp"))
    f.on_demand = True
    try:
        yield f, f.prepare()
    finally:
        # Provider commands own any daemon created by the Harness. No PID probing.
        failures = []
        for app in [*reversed(f.application_ids), "_core"]:
            control = f.apps.get(app, {}).get("control")
            if control:
                result = subprocess.run(
                    [control["binary"], "stop", "--data-root", control["dataRoot"]],
                    env=f.env,
                    capture_output=True,
                    timeout=45,
                )
                if result.returncode:
                    failures.append(app)
        f.close()
        assert not failures, "Owned native fixture cleanup failed: " + ", ".join(
            failures
        )


@pytest.mark.parametrize(
    "version",
    [
        pytest.param("0.2.2-rc.1", marks=pytest.mark.twp("four-native-demand.current")),
        pytest.param("0.2.2-rc.5", marks=pytest.mark.twp("four-native-demand.next")),
    ],
)
def test_native_demand(native_demand, version, twp_evidence):
    f, manifest = native_demand
    twp_evidence.attach(f.directory / "go-versions.json", mime="application/json")
    twp_evidence.step(
        "First requests start only the selected providers through their native CLIs",
        "Actual packed plugins and both DSH hosts; fresh initialized synthetic roots; no model calls.",
    )
    result = subprocess.run(
        ["node", "scripts/verify-four-apps-harness.mjs"],
        cwd=ROOT,
        env={
            **f.env,
            "FPL_HARNESS_SCENARIO": "native-demand",
            "FPL_HARNESS_VERSION": version,
            "FPL_NATIVE_MANIFEST": str(manifest),
            "FPL_NATIVE_CORE_ORIGIN": f.apps["_core"]["origin"],
        },
        capture_output=True,
        text=True,
        timeout=120,
    )
    suffix = "" if version == "0.2.2-rc.5" else "-" + version
    report = ROOT / (".local/four-apps/harness-native-demand" + suffix + "/report.json")
    if report.exists():
        twp_evidence.attach(report, mime="application/json")
    assert result.returncode == 0, result.stderr[-4000:]
    data = json.loads(report.read_text())
    assert data["passed"]
    assert data["modelCalls"] == 0
