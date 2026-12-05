"""Read actual owned Skill versions, text and image files in each native app."""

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
def native_skill_reads():
    f = Fixture(applications=APPLICATIONS, seed_common=True, committed_web=True)
    try:
        yield f, f.prepare()
    finally:
        f.close()


@pytest.mark.parametrize(
    "application",
    [
        pytest.param(app, marks=pytest.mark.twp("four-skill-reads." + app))
        for app in APPLICATIONS
    ],
)
def test_skill_reads(native_skill_reads, application, twp_evidence):
    f, manifest = native_skill_reads
    twp_evidence.attach(f.directory / "go-versions.json", mime="application/json")
    twp_evidence.attach(f.directory / "web-versions.json", mime="application/json")
    twp_evidence.step(
        "Read, upload, version, configure and delete owned Skills",
        "Actual version files, Chinese text, exact preview/export image pixel [12,34,56,255], a downloaded three-file ZIP, persisted enabled/tag settings, actual v1/v2 uploads, default v2 after reload, and unchanged v1 ZIP; malformed ZIP rejected; confirmed deletion reloads absent and old archive is 404 while the original sample remains; no execution or model calls.",
    )
    output = f.directory / (application + "-skill-reads-browser")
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
        env={**os.environ, "FPL_PAGE_SUITE": "skill-reads"},
        capture_output=True,
        text=True,
        timeout=180,
    )
    for name in [
        "skill-text.png",
        "skill-image.png",
        "skill-versions.png",
        "skill-configuration.png",
        "skill-uploaded-versions.png",
        "skill-uploaded-default.png",
        "skill-deleted.png",
        "skill-export.zip",
        "uploaded-skill-version1.zip",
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
