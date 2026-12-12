"""Synthetic native editor render and download with private fixture credentials."""

import hashlib
import json
from pathlib import Path
import subprocess
import sys

import pytest

from acceptance_paths import SUITE, ROOT
from browser_evidence import attach_browser_file, check_browser_result
from verify_native_video_export import APP, verify_browser, verify_media


@pytest.mark.twp("native-video-export.page")
def test_actual_video_export_page(twp_evidence):
    twp_evidence.step(
        "Edit a nonempty timeline, run preflight, export and download the MP4 in Chrome",
        "Identified UI assets, committed native Go and an explicit Video engine. No model calls.",
    )
    result = subprocess.run(
        [sys.executable, "-B", SUITE / "scripts/verify_native_video_export.py"],
        cwd=ROOT, capture_output=True, text=True, timeout=870,
    )
    records = [json.loads(line) for line in result.stdout.splitlines() if line.startswith('{"report":')]
    assert records, "No video export receipt"
    report_path = Path(records[-1]["report"]).resolve()
    directory = report_path.parent
    assert directory.parent == (ROOT / ".local/native-video-export/profiles").resolve()
    assert report_path.name == "video-export-report.json"
    manifest = directory / "private-browser.json"
    if not manifest.is_file():
        pytest.fail("Editor fixture did not finish initialization", pytrace=False)
    fixture = json.loads(manifest.read_text())[APP]
    secrets = [s for s in fixture["cookies"].values() if len(s) >= 8]
    output = directory / (APP + "-browser")
    for path in [report_path, directory / "go-versions.json", directory / "web-versions.json",
                 *sorted(output.glob("*"))]:
        if path.is_file() and not path.is_symlink() and path.suffix in {".png", ".json", ".zip"}:
            attach_browser_file(path, twp_evidence, secrets)
    check_browser_result(result, secrets)
    report = json.loads(report_path.read_text())
    assert report["models_called"] == 0 and set(report["browsers"]) == {APP}
    assert report["cleanup"] == [{
        "application": APP, "returncode": 0, "running": False, "ready": False, "pid": 0,
    }]
    browser = report["browsers"][APP]
    assert browser["returncode"] == 0
    download_hash = verify_browser(browser)
    media = report["media"]
    verify_media(media["probe"], media["center_pixel"])
    video = output / "page-export.mp4"
    assert not video.is_symlink()
    assert hashlib.sha256(video.read_bytes()).hexdigest() == media["sha256"] == download_hash
    for name in ["trace.zip", "saved-nonempty-timeline.png", "preflight-30frames.png",
                 "completed-download.png", "browser.json", "media-verification.json"]:
        assert (output / name).stat().st_size > 0
    twp_evidence.attach(video, mime="video/mp4")
    twp_evidence.step(
        "Verify public original SHA, H.264, frame count, center pixel and editor shutdown",
        json.dumps(browser["checks"], ensure_ascii=False),
    )
