"""Tool API and MCP configuration in each native app; no external execution."""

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
def native_integration_configuration():
    f = Fixture(applications=APPLICATIONS, seed_common=True)
    try:
        yield f, f.prepare()
    finally:
        f.close()


@pytest.mark.parametrize(
    "application",
    [
        pytest.param(app, marks=pytest.mark.twp("four-integration-configuration." + app))
        for app in APPLICATIONS
    ],
)
def test_integration_configuration(native_integration_configuration, application, twp_evidence):
    f, manifest = native_integration_configuration
    twp_evidence.attach(f.directory / "go-versions.json", mime="application/json")
    twp_evidence.step(
        "Create, edit and delete Tool API/MCP settings, inspect retained discovery facts",
        "Actual Go app/Core settings, encrypted credential retain/clear and CAS; no validation, command execution or model calls.",
    )
    output = f.directory / (application + "-integration-configuration-browser")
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
        env={**os.environ, "FPL_PAGE_SUITE": "integration-configuration"},
        capture_output=True,
        text=True,
        timeout=180,
    )
    for name in [
        "tool-api-configuration.png",
        "mcp-retained-tools.png",
        "mcp-configuration.png",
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
