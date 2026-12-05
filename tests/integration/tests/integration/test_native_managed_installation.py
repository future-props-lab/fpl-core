"""Fresh committed native candidates in both actual DSH hosts and a real browser."""

from pathlib import Path
import json, os, socket, subprocess
import pytest

ROOT = Path(__file__).resolve().parents[2]


@pytest.mark.parametrize(
    "version",
    [
        pytest.param("0.2.2-rc.1", marks=pytest.mark.twp("native-managed.current")),
        pytest.param("0.2.2-rc.5", marks=pytest.mark.twp("native-managed.next")),
    ],
)
def test_native_managed_installation(version, twp_evidence, tmp_path):
    apps = [
        "core",
        "visual-workshop",
        "video-editor",
        "presentation-workshop",
        "thought-workshop",
    ]
    ports = []
    sockets = []
    try:
        for _ in apps:
            s = socket.socket()
            s.bind(("127.0.0.1", 0))
            sockets.append(s)
            ports.append(s.getsockname()[1])
    finally:
        for s in sockets:
            s.close()
    origins = dict(zip(apps, ["http://127.0.0.1:" + str(port) for port in ports]))
    manifest = tmp_path / "origins.json"
    manifest.write_text(json.dumps(origins))
    manifest.chmod(0o600)
    twp_evidence.attach(
        ROOT / ".runtime/plugin-builds/native-connectors.json", mime="application/json"
    )
    twp_evidence.step(
        "Install native programs through actual packed DSH plugins, then use real browser consent",
        "No preinitialized roots, no virtual login, no application/bridge token used as user Bearer, 0 models; all providers stop through CLI after plugin detach.",
    )
    result = subprocess.run(
        ["node", "scripts/verify-four-apps-harness.mjs"],
        cwd=ROOT,
        env={
            **os.environ,
            "FPL_HARNESS_SCENARIO": "native-managed",
            "FPL_HARNESS_VERSION": version,
            "FPL_NATIVE_INSTALL_MANIFEST": str(manifest),
        },
        capture_output=True,
        text=True,
        timeout=420,
    )
    suffix = "" if version == "0.2.2-rc.5" else "-" + version
    output = ROOT / (".local/four-apps/harness-native-managed" + suffix)
    for path in [
        output / "report.json",
        *sorted((output / "browser").glob("*.png")),
        output / "browser/browser.json",
        output / "browser/trace.zip",
    ]:
        if path.exists():
            twp_evidence.attach(
                path,
                mime={
                    ".json": "application/json",
                    ".png": "image/png",
                    ".zip": "application/zip",
                }[path.suffix],
            )
    assert result.returncode == 0, result.stderr[-3000:]
    report = json.loads((output / "report.json").read_text())
    assert report["passed"]
    assert report["modelCalls"] == 0
