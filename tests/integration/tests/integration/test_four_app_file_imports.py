"""Directory and ZIP imports in each independent native app; no model execution."""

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
def native_file_imports():
    f = Fixture(applications=APPLICATIONS, seed_common=True)
    try:
        yield f, f.prepare()
    finally:
        f.close()


@pytest.mark.parametrize(
    "application",
    [
        pytest.param(app, marks=pytest.mark.twp("four-file-imports." + app))
        for app in APPLICATIONS
    ],
)
def test_file_imports(native_file_imports, application, twp_evidence):
    f, manifest = native_file_imports
    twp_evidence.attach(f.directory / "go-versions.json", mime="application/json")
    twp_evidence.step(
        "Import actual directory and ZIP, then inspect text and original downloads",
        "Actual Go app/Core contracts, completed owner receipts, Chinese paths, empty ZIP directory and >1MiB complete binary hashes; 0 model calls.",
    )
    output = f.directory / (application + "-file-imports-browser")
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
        env={**os.environ, "FPL_PAGE_SUITE": "file-imports"},
        capture_output=True,
        text=True,
        timeout=180,
    )
    for name in [
        "directory-import.png",
        "archive-import.png",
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
