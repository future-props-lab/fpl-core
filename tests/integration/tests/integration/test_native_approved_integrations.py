import json
import os
import subprocess
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]


@pytest.mark.twp("native-approved-integrations.pages")
def test_actual_approved_integration_pages(twp_evidence):
    twp_evidence.step(
        "Actual four independent Chrome approval flows through Go and one owned HTTP attempt each",
        "No model, no fake HTTP route; only fixture source run is explicitly synthetic",
    )
    p = subprocess.run(
        [
            str(ROOT / "repos/presentation-workshop/.runtime/venv/bin/python"),
            str(ROOT / "scripts/verify_native_approved_integrations.py"),
        ],
        cwd=ROOT,
        check=False,
        env=os.environ.copy(),
        text=True,
        capture_output=True,
        timeout=850,
    )
    records = [
        json.loads(line) for line in p.stdout.splitlines() if line.startswith("{")
    ]
    assert records, p.stderr[-5000:]
    report = Path(records[-1]["report"])
    r = json.loads(report.read_text())
    twp_evidence.attach(report, mime="application/json")
    for folder in report.parent.glob("*-browser"):
        for file in folder.iterdir():
            if file.suffix in [".json", ".png", ".zip"]:
                twp_evidence.attach(
                    file,
                    mime={
                        ".json": "application/json",
                        ".png": "image/png",
                        ".zip": "application/zip",
                    }[file.suffix],
                )
    for name in ["go-versions.json", "web-versions.json"]:
        twp_evidence.attach(report.parent / name, mime="application/json")
    twp_evidence.step(
        "Check exact HTTP bytes, persistent task and explicit replay refusal, then normal stops",
        str(r.get("checks")),
    )
    assert p.returncode == 0, p.stderr[-5000:]
    assert r["passed"] and len(r["checks"]) == 4 and r["outbound_requests"] == 4
    assert all(
        b["returncode"] == 0 and len(b["checks"]) == 2 and not b["errors"]
        for b in r["browsers"].values()
    )
    assert len(r["cleanup"]) == 5 and all(
        not x["running"] and not x["ready"] and x["pid"] == 0 and x["returncode"] == 0
        for x in r["cleanup"]
    )
