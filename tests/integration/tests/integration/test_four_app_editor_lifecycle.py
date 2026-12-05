"""Native Go + real browser evidence, never substitute old Python or mocked APIs."""

from pathlib import Path
import json, os, subprocess, sys, os
import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
from go_page_fixture import Fixture, APPS

# Focused reruns retain explicit criterion IDs; unselected apps are not reported as passed.
selected = os.environ.get("FPL_PAGE_APPLICATION")
if selected and selected not in APPS:
    raise ValueError("Unknown FPL_PAGE_APPLICATION")
APPLICATIONS = [selected] if selected else list(APPS)


@pytest.fixture(scope="session")
def native_pages():
    f = Fixture(applications=APPLICATIONS)
    try:
        yield f, f.prepare()
    finally:
        f.close()


@pytest.mark.parametrize(
    "application",
    [
        pytest.param(app, marks=pytest.mark.twp("four-editor-lifecycle." + app))
        for app in APPLICATIONS
    ],
)
def test_native_editor_lifecycle(native_pages, application, twp_evidence):
    f, manifest = native_pages
    twp_evidence.attach(f.directory / "go-versions.json", mime="application/json")
    twp_evidence.step(
        "Open independent homepage and projects using a native Go service",
        "Native CLI stop + actual browser persistence; IME refusal, explicit resume and restart.",
    )
    output = f.directory / (application + "-content-browser")
    result = subprocess.run(
        [
            "node",
            str(ROOT / "scripts/verify-go-lifecycle.mjs"),
            str(manifest),
            application,
            str(output),
        ],
        cwd=ROOT,
        env={**os.environ, "FPL_PAGE_SUITE": "content"},
        capture_output=True,
        text=True,
        timeout=180,
    )
    for name in [
        "home.png",
        "projects.png",
        "dark-projects.png",
        "saved-editor.png",
        "blocked.png",
        "dirty-editor.png",
        "restarted-editor.png",
        "narrow-projects.png",
        "plugin-pairing.png",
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
