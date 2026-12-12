"""Real Chrome, a committed Go editor, and an isolated one-second MP4 export."""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys

SUITE = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(SUITE / "scripts"))
from go_environment import acceptance_root
from go_page_fixture import APPS, Fixture, browser_engines

ROOT = acceptance_root(SUITE)
APP = "video-editor"


def verify_browser(browser):
    if (browser.get("failure") or browser.get("modelsCalled") != 0
            or browser.get("errors") != [] or browser.get("editorClosed") is not True):
        raise ValueError("Video export needs an error-free model-free session and a confirmed editor close")
    requests = browser.get("requests")
    if not requests or any(not 200 <= r["status"] < 400 for r in requests):
        raise ValueError("Video export API responses are missing or unsuccessful")
    checks = browser.get("checks", [])
    if [item.get("kind") for item in checks] != [
        "ui-timeline-save-reload", "ui-export-preflight-submit", "ui-completed-mp4-download",
    ] or checks[-1].get("publicOriginalSHAEqual") is not True:
        raise ValueError("Missing timeline, export or verified original download")
    timeline, preflight, _ = checks
    if (timeline.get("durationUs") != 1_000_000 or timeline.get("color") != "#123456"
            or preflight.get("preset") != "720p30" or preflight.get("frameCount") != 30
            or not preflight.get("taskId")):
        raise ValueError("Export receipt does not match the one-second 720p30 timeline")
    return checks[-1]["sha256"]


def verify_media(probe, pixel):
    videos = [stream for stream in probe["streams"] if stream["codec_type"] == "video"]
    if len(videos) != 1:
        raise ValueError("Expected one exported video stream")
    video = videos[0]
    if video["codec_name"] != "h264" or (video["width"], video["height"]) != (1280, 720):
        raise ValueError("Expected a 1280x720 H.264 export")
    if video["r_frame_rate"] != "30/1" or int(video["nb_frames"]) != 30:
        raise ValueError("Expected 30 frames at 30 FPS")
    if len(pixel) != 3 or any(abs(a - b) > 5 for a, b in zip(pixel, [18, 52, 86])):
        raise ValueError("Exported center pixel differs from #123456")


def inspect_media(media, tools):
    probe = json.loads(subprocess.check_output([
        tools / "ffprobe", "-v", "error", "-show_streams", "-show_format", "-of", "json", media,
    ], timeout=45))
    probe["format"].pop("filename", None)
    pixel = subprocess.check_output([
        tools / "ffmpeg", "-v", "error", "-i", media, "-frames:v", "1",
        "-vf", "format=rgb24,crop=1:1:iw/2:ih/2", "-f", "rawvideo", "-",
    ], timeout=45)
    verify_media(probe, pixel)
    return {"probe": probe, "center_pixel": list(pixel), "sha256": hashlib.sha256(media.read_bytes()).hexdigest()}


def stop_editor(fixture):
    control = fixture.apps[APP]["control"]
    root = fixture.directory.resolve()
    if (Path(control["dataRoot"]).resolve() != root / APP
            or Path(control["binary"]).resolve() != root / APPS[APP]):
        raise ValueError("Unexpected export fixture paths")
    env = {**fixture.env, **control["environment"]}
    state = {}
    for action in ("stop", "status"):
        result = subprocess.run(
            [control["binary"], action, "--data-root", control["dataRoot"]],
            env=env, check=False, capture_output=True, text=True, timeout=45,
        )
        if result.returncode:
            message = result.stderr
            for secret in fixture.apps[APP]["cookies"].values():
                if secret:
                    message = message.replace(secret, "[redacted]")
            raise RuntimeError(f"Editor {action} failed: {message[:500]}")
        state = json.loads(result.stdout)
        if state["running"] is not False or state["ready"] is not False or state["pid"] != 0:
            raise RuntimeError(f"Editor {action} did not confirm shutdown")
    return {"application": APP, "returncode": 0, **{k: state[k] for k in ("running", "ready", "pid")}}


def main():
    if not os.environ.get("FPL_TEST_VIDEO_ENGINE_TOOL_DIRECTORY"):
        raise ValueError("Explicit FPL_TEST_VIDEO_ENGINE_* inputs required for video export")
    engines = browser_engines(ROOT, APP, os.environ)
    tools = Path(engines["FPL_VIDEO_ENGINE_TOOL_DIRECTORY"])
    fixture = Fixture(
        applications=[APP], runtime_parent=ROOT / ".local/native-video-export/profiles",
        committed_web="FPL_TEST_WEB_ROOT" not in os.environ,
    )
    report = {"scope": "actual-video-export-page", "checks": [], "browsers": {}, "cleanup": []}
    directory = fixture.directory
    try:
        manifest = fixture.prepare()
        for name in ("go", "web"):
            report[name + "_versions"] = json.loads((directory / f"{name}-versions.json").read_text())
        output = directory / (APP + "-browser")
        result = subprocess.run([
            "node", SUITE / "tests/integration/four-app-host/native-video-export.mjs",
            manifest, APP, output,
        ], cwd=ROOT, env=fixture.env, capture_output=True, text=True, timeout=180)
        receipt = output / "browser.json"
        browser = json.loads(receipt.read_text()) if receipt.is_file() else {}
        report["browsers"][APP] = {**browser, "returncode": result.returncode}
        if result.returncode:
            raise RuntimeError("Video export browser failed. Inspect the sanitized browser report.")
        download_hash = verify_browser(browser)
        report["models_called"] = browser["modelsCalled"]
        report["checks"].append("Authenticated editor, timeline, preflight, export and MP4 download")
        media = inspect_media(output / "page-export.mp4", tools)
        if media["sha256"] != download_hash:
            raise ValueError("Inspected MP4 differs from the browser download")
        report["media"] = media
        (output / "media-verification.json").write_text(json.dumps(media, indent=2))
    finally:
        try:
            if APP in fixture.apps:
                report["cleanup"].append(stop_editor(fixture))
        finally:
            fixture.close()
            path = directory / "video-export-report.json"
            path.write_text(json.dumps(report, ensure_ascii=False, indent=2))
            print(json.dumps({"report": str(path), "checks": len(report["checks"])}))
    if len(report["cleanup"]) != 1:
        raise RuntimeError("Missing video editor shutdown receipt")


if __name__ == "__main__":
    main()
