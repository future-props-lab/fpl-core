"""Shared file, model and integration pages against each native Go application."""

from pathlib import Path
import hashlib, os, subprocess, sys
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
def native_common():
    f = Fixture(applications=APPLICATIONS, seed_common=True)
    try:
        yield f, f.prepare()
    finally:
        f.close()


@pytest.mark.parametrize(
    "application",
    [
        pytest.param(app, marks=pytest.mark.twp("four-common-pages." + app))
        for app in APPLICATIONS
    ],
)
def test_common_pages(native_common, application, twp_evidence):
    f, manifest = native_common
    twp_evidence.attach(f.directory / "go-versions.json", mime="application/json")
    twp_evidence.step(
        "Open common file, model and integration pages",
        "Actual Go HTTP APIs; no substituted provider routes.",
    )
    output = f.directory / (application + "-common-browser")
    result = subprocess.run(
        [
            "node",
            str(ROOT / "scripts/verify-go-pages.mjs"),
            str(manifest),
            application,
            str(output),
        ],
        cwd=ROOT,
        env={**os.environ, "FPL_PAGE_SUITE": "common"},
        capture_output=True,
        text=True,
        timeout=150,
    )
    for name in [
        "files.png",
        "file-preview.png",
        "file-changes.png",
        "archive-export.png",
        "library-export.zip",
        "file-removal.png",
        "models.png",
        "integrations.png",
        "integrations-工具-API.png",
        "integrations-MCP.png",
        "integrations-Skill.png",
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
    twp_evidence.step(
        "Read retained immutable original after UI removal",
        "Core public resource content remains available to its original owner.",
    )
    resource = f.apps[application]["publicResourceId"]
    data, _ = f.request(
        f.core, f.apps["_core"]["cookies"], "GET", f"/v1/resources/{resource}/content"
    )
    assert data == "Native Go public file proof."

    uploaded_name = f.apps[application]["publicFileName"].replace(
        "common-proof", "uploaded-proof"
    )
    resources, _ = f.request(f.core, f.apps["_core"]["cookies"], "GET", "/v1/resources")
    uploaded = [row for row in resources["items"] if row["name"] == uploaded_name]
    assert len(uploaded) == 1
    content, _ = f.request(
        f.core,
        f.apps["_core"]["cookies"],
        "GET",
        f"/v1/resources/{uploaded[0]['id']}/content",
    )
    expected = ("Native streamed upload proof.\n" * 40000).encode()
    assert (
        hashlib.sha256(content.encode()).hexdigest()
        == hashlib.sha256(expected).hexdigest()
    )
