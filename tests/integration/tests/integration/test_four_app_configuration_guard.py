"""Native stop must retain an unsaved integration configuration draft."""

import os
import subprocess
import sys
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
from go_page_fixture import APPS, Fixture

# Focused reruns retain explicit criterion IDs; unselected apps are not reported as passed.
selected = os.environ.get("FPL_PAGE_APPLICATION")
if selected and selected not in APPS:
    raise ValueError("Unknown FPL_PAGE_APPLICATION")
APPLICATIONS = [selected] if selected else list(APPS)


@pytest.fixture(scope="session")
def native_configuration_guard():
    f = Fixture(applications=APPLICATIONS)
    try:
        yield f, f.prepare()
    finally:
        f.close()


@pytest.mark.parametrize(
    "application",
    [
        pytest.param(app, marks=pytest.mark.twp("four-configuration-guard." + app))
        for app in APPLICATIONS
    ],
)
def test_configuration_guard(native_configuration_guard, application, twp_evidence):
    f, manifest = native_configuration_guard
    twp_evidence.attach(f.directory / "go-versions.json", mime="application/json")
    twp_evidence.step(
        "Refuse native stop with unsaved configuration, explicitly resume, save and stop",
        "Actual Go stop/save barrier and browser draft; no configured command, external service or model execution.",
    )
    output = f.directory / (application + "-configuration-guard-browser")
    result = subprocess.run(
        [
            "node",
            str(ROOT / "scripts/verify-go-pages.mjs"),
            str(manifest),
            application,
            str(output),
        ],
        check=False,
        cwd=ROOT,
        env={**os.environ, "FPL_PAGE_SUITE": "configuration-guard"},
        capture_output=True,
        text=True,
        timeout=180,
    )
    for name in [
        "configuration-stop-blocked.png",
        "failure.png",
        "trace.zip",
        "browser.json",
    ]:
        path = output / name
        if path.exists():
            twp_evidence.attach(
                path,
                mime={
                    ".png": "image/png",
                    ".zip": "application/zip",
                    ".json": "application/json",
                }[path.suffix],
            )
    assert result.returncode == 0, result.stderr[-5000:]
