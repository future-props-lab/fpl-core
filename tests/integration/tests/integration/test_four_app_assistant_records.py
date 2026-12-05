"""Assistant records and file operations in each independent native app; no model execution."""

from pathlib import Path
import os, subprocess, sys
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
def native_assistant_records():
    f = Fixture(applications=APPLICATIONS)
    try:
        yield f, f.prepare()
    finally:
        f.close()


@pytest.mark.parametrize(
    "application",
    [
        pytest.param(app, marks=pytest.mark.twp("four-assistant-records." + app))
        for app in APPLICATIONS
    ],
)
def test_assistant_records(native_assistant_records, application, twp_evidence):
    f, manifest = native_assistant_records
    twp_evidence.attach(f.directory / "go-versions.json", mime="application/json")
    twp_evidence.step(
        "Import, preview and download real attachments, then fork and delete assistant records",
        "Actual browser/app/Core contracts, >1MiB binary hash, source-file retention and native cleanup; message seed is explicit public API, 0 model calls.",
    )
    output = f.directory / (application + "-assistant-records-browser")
    result = subprocess.run(
        [
            "node",
            str(ROOT / "scripts/verify-go-pages.mjs"),
            str(manifest),
            application,
            str(output),
        ],
        cwd=ROOT,
        env={**os.environ, "FPL_PAGE_SUITE": "assistant-records"},
        capture_output=True,
        text=True,
        timeout=180,
    )
    for name in [
        "assistant-files.png",
        "assistant-preview.png",
        "assistant-fork.png",
        "assistant-deleted.png",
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
