import asyncio
import json
import pytest

from acceptance_paths import ROOT

def exercise(version, twp_evidence):
    # Only this historical scenario requires its optional HTTP client.
    from verify_managed_plugins import Host

    matrix = json.loads((ROOT / ".local/plugin-managed-setup/harness-matrix.json").read_text())
    host = Host(next(row for row in matrix if row["version"] == version))
    try:
        asyncio.run(host.run())
    finally:
        for step in host.steps:
            twp_evidence.step(step["title"], status=step["status"])
        report = host.control / "report.json"
        if report.exists():
            twp_evidence.attach(report, mime="application/json")
        for screenshot in host.control.glob("*.png"):
            twp_evidence.attach(screenshot, mime="image/png")


@pytest.mark.twp("managed-setup.current")
def test_current_host(twp_evidence):
    exercise("0.2.2-rc.1", twp_evidence)


@pytest.mark.twp("managed-setup.next")
def test_next_host(twp_evidence):
    exercise("0.2.2-rc.5", twp_evidence)
