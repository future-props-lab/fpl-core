"""Temporary local identities for the external-process DSH acceptance."""
from hashlib import sha256
from http.client import HTTPConnection
import io
import json
import os
from pathlib import Path
import signal
import subprocess
import tempfile
from urllib.parse import urlsplit
import wave

from acceptance_paths import ROOT, SUITE
from go_environment import isolated_go
from go_page_fixture import Fixture


def upload_silence(app):
    stream = io.BytesIO()
    with wave.open(stream, "wb") as wav:
        wav.setparams((1, 2, 8000, 0, "NONE", ""))
        wav.writeframes(bytes(16000))
    body = (b'--dsh-proof\r\nContent-Disposition: form-data; name="upload"; filename="proof.wav"\r\n'
            b'Content-Type: audio/wav\r\n\r\n' + stream.getvalue() + b'\r\n--dsh-proof--\r\n')
    origin, cookies = app["origin"], app["cookies"]
    conn = HTTPConnection("127.0.0.1", urlsplit(origin).port, timeout=15)
    try:
        conn.request("POST", "/v1/files", body=body, headers={
            "Content-Type": "multipart/form-data; boundary=dsh-proof",
            "Origin": origin, "Cookie": "; ".join(f"{k}={v}" for k, v in cookies.items()),
            "X-CSRF-Token": next(v for k, v in cookies.items() if k.endswith("_csrf")),
        })
        response = conn.getresponse()
        if response.status != 200:
            raise RuntimeError(f"Temporary audio upload failed ({response.status})")
        return json.loads(response.read())["id"]
    finally:
        conn.close()


def run_host(home, manifest):
    env = {k: os.environ[k] for k in ("PATH", "FPL_DSH_BIN", "FPL_DSH_RECEIPTS") if k in os.environ}
    env.update(HOME=home, TMPDIR=home, FPL_ACCEPTANCE_ROOT=str(ROOT))
    command = ["node", str(SUITE / "scripts/verify-embedded-dsh.mjs"), "--go", str(manifest)]
    with subprocess.Popen(command, env=env, cwd=ROOT, stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL, start_new_session=True) as process:
        try:
            stdout, _ = process.communicate(timeout=180)
        except BaseException:
            # The Node runner owns the host subprocess, including on timeout.
            try:
                os.killpg(process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            raise
        if process.returncode:
            raise RuntimeError("Isolated six-app DSH execution failed")
        return json.loads(stdout)


def check_retained(fixture, report):
    # Reopen the list through the local session, independently of DSH tool results.
    for item in report["calls"]:
        app = item["app"]
        target = fixture.apps[app]
        path = f"/v1/{app}/" + ("knowledge-bases" if app == "thought-workshop" else "projects")
        if item["path"] != path:
            raise AssertionError(f"{app} returned a different project path")
        data, _ = fixture.request(target["origin"], target["cookies"], "GET", path)
        rows = data if isinstance(data, list) else data["items"]
        if len(rows) != 1 or rows[0]["title"] != "DSH " + app:
            raise AssertionError(f"{app} did not retain exactly one approved project")
        if sha256(rows[0]["id"].encode()).hexdigest() != item.pop("projectDigest"):
            raise AssertionError(f"{app} returned a different project after detaching")
        item["retainedAfterDetach"] = True


def verify_embedded_go():
    if not os.environ.get("FPL_TEST_MEDIA_ENGINE_PYTHON") or not os.environ.get("FPL_TEST_MEDIA_TOOL_DIRECTORY"):
        raise RuntimeError("Specify FPL_TEST_MEDIA_ENGINE_PYTHON and FPL_TEST_MEDIA_TOOL_DIRECTORY")
    with tempfile.TemporaryDirectory(prefix="six-dsh-") as home:
        if ".local" in Path(home).resolve().parts:
            raise RuntimeError("Choose a system TMPDIR outside .local for the DSH runtime")
        fixture = Fixture(runtime_parent=Path(home))
        _, fixture.env = isolated_go(ROOT, home)
        fixture.env["GOMAXPROCS"] = "2"
        try:
            fixture.prepare()
            manifest = fixture.directory / "dsh-input.json"
            manifest.write_text(json.dumps({
                "origins": {app: value["origin"] for app, value in fixture.apps.items()},
                "audio": upload_silence(fixture.apps["audio-annotation"]),
            }))
            report = run_host(home, manifest)
            check_retained(fixture, report)
            report["goRevisions"] = json.loads((fixture.directory / "go-versions.json").read_text())
            report["sameRevisions"] = all(
                item["revision"] == report["goRevisions"][item["id"]] for item in report["packages"]
            )
            return report
        finally:
            fixture.close()
