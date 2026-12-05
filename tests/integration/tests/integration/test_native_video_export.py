import json
import os
import subprocess
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]


@pytest.mark.twp("native-video-export.page")
def test_actual_video_export_page(twp_evidence):
    twp_evidence.step(
        "Edit nonempty timeline in Chrome, explicitly preflight/export, then download actual MP4",
        "Pinned UI with committed native Go and dedicated Video Python engine; no model or private DB read.",
    )
    result = subprocess.run(
        [
            str(ROOT / "repos/presentation-workshop/.runtime/venv/bin/python"),
            str(ROOT / "scripts/verify_native_video_export.py"),
        ],
        cwd=ROOT,
        check=False,
        env=os.environ.copy(),
        capture_output=True,
        text=True,
        timeout=870,
    )
    records = []
    for line in result.stdout.splitlines():
        try:
            record = json.loads(line)
        except ValueError:
            continue
        if "report" in record:
            records.append(record)
    assert records, result.stderr[-6000:]
    report_path = Path(records[-1]["report"])
    directory = report_path.parent
    twp_evidence.attach(report_path, mime="application/json")
    for name in ["go-versions.json", "web-versions.json"]:
        path = directory / name
        if path.is_file():
            twp_evidence.attach(path, mime="application/json")
    for browser in directory.glob("*-browser"):
        for path in sorted(browser.iterdir()):
            if path.suffix in [".png", ".json", ".zip", ".mp4"]:
                twp_evidence.attach(
                    path,
                    mime={
                        ".png": "image/png",
                        ".json": "application/json",
                        ".zip": "application/zip",
                        ".mp4": "video/mp4",
                    }[path.suffix],
                )
    report = json.loads(report_path.read_text())
    twp_evidence.step(
        "Verify UI completion/download, public original SHA, codec/frame count and center pixel; native stops",
        json.dumps(
            {
                app: browser.get("checks", [])
                for app, browser in report.get("browsers", {}).items()
            },
            ensure_ascii=False,
        ),
    )
    assert result.returncode == 0, result.stderr[-6000:]
    assert report["media"]["center_pixel"]
    assert len(report["browsers"]) == 1
    assert len(report["cleanup"]) == 2
    assert all(
        item.get("running") is False
        and item.get("ready") is False
        and item.get("pid") == 0
        for item in report["cleanup"]
    )
    for browser in report["browsers"].values():
        assert browser["returncode"] == 0
        assert len(browser["checks"]) == 3
        assert browser["modelsCalled"] == 0
        assert not browser["errors"]
        assert all(request["status"] < 400 for request in browser["requests"])
