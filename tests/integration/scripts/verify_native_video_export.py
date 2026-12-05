"""Actual Chrome timeline edit, Video export and MP4 download; no models or private DB reads."""

import json
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
HERE = ROOT / ".local/native-video-export"
HERE.mkdir(parents=True, exist_ok=True)
sys.path.insert(0, str(ROOT / "scripts"))
from go_page_fixture import Fixture


class ExportFixture(Fixture):
    def snapshot_sources(self):
        super().snapshot_sources()
        self.env["FPL_VIDEO_EXPORT_ENGINE_SCRIPT"] = str(
            self.source / "video-editor/engines/video/export_engine.py"
        )


def main():
    profiles = HERE / "profiles"
    profiles.mkdir(exist_ok=True)
    applications = ["video-editor"]
    f = ExportFixture(
        applications=applications, runtime_parent=profiles, committed_web=True
    )
    report = {
        "models_called": 0,
        "scope": "actual-video-export-page",
        "checks": [],
        "cleanup": [],
    }
    try:
        manifest = f.prepare()
        report["browsers"] = {}
        for application in applications:
            output = f.directory / (application + "-browser")
            command = [
                "node",
                str(ROOT / "tests/integration/four-app-host/native-video-export.mjs"),
                str(manifest),
                application,
                str(output),
            ]
            result = subprocess.run(
                command,
                cwd=ROOT,
                check=False,
                capture_output=True,
                text=True,
                timeout=180,
            )
            browser_report = output / "browser.json"
            browser = (
                json.loads(browser_report.read_text())
                if browser_report.is_file()
                else {}
            )
            report["browsers"][application] = {
                "returncode": result.returncode,
                **browser,
            }
            if result.returncode:
                report["browsers"][application]["stderr"] = result.stderr[-6000:]
            report["checks"].append(
                application
                + ": fresh SSO, actual timeline edit, export and MP4 download, actual Chrome; no fake HTTP routes"
            )
        media = f.directory / "video-editor-browser" / "page-export.mp4"
        if media.is_file():
            probe = json.loads(
                subprocess.check_output(
                    [
                        "/opt/homebrew/bin/ffprobe",
                        "-v",
                        "error",
                        "-show_streams",
                        "-show_format",
                        "-of",
                        "json",
                        str(media),
                    ]
                )
            )
            video = next(x for x in probe["streams"] if x["codec_type"] == "video")
            pixel = subprocess.check_output(
                [
                    "/opt/homebrew/bin/ffmpeg",
                    "-v",
                    "error",
                    "-i",
                    str(media),
                    "-frames:v",
                    "1",
                    "-vf",
                    "format=rgb24,crop=1:1:iw/2:ih/2",
                    "-f",
                    "rawvideo",
                    "-",
                ]
            )
            report["media"] = {"probe": probe, "center_pixel": list(pixel)}
            (
                f.directory / "video-editor-browser" / "media-verification.json"
            ).write_text(json.dumps(report["media"], indent=2))
            assert (
                video["codec_name"] == "h264"
                and video["width"] == 1280
                and video["height"] == 720
                and video["r_frame_rate"] == "30/1"
            )
            assert int(video["nb_frames"]) == 30
            assert len(pixel) == 3 and all(
                abs(a - b) <= 5 for a, b in zip(pixel, [18, 52, 86])
            )
        report["go_versions"] = json.loads(
            (f.directory / "go-versions.json").read_text()
        )
        report["web_versions"] = json.loads(
            (f.directory / "web-versions.json").read_text()
        )
        if any(browser["returncode"] for browser in report["browsers"].values()):
            raise RuntimeError(
                "Actual browser action scenario failed; see retained evidence"
            )
    finally:
        for name in [*reversed(applications), "_core"]:
            app = f.apps.get(name)
            if not app or "control" not in app:
                continue
            control = app["control"]
            try:
                stopped = subprocess.run(
                    [control["binary"], "stop", "--data-root", control["dataRoot"]],
                    env=f.env,
                    check=False,
                    capture_output=True,
                    text=True,
                    timeout=45,
                )
                record = {"application": name, "returncode": stopped.returncode}
                if stopped.returncode == 0:
                    state = json.loads(stopped.stdout)
                    record.update({k: state[k] for k in ["running", "ready", "pid"]})
                else:
                    record["error"] = stopped.stderr[-1000:]
                report["cleanup"].append(record)
            except (OSError, ValueError, subprocess.SubprocessError) as error:
                report["cleanup"].append({"application": name, "error": str(error)})
        f.close()
        report["directory"] = str(f.directory)
        (f.directory / "video-export-report.json").write_text(
            json.dumps(report, ensure_ascii=False, indent=2)
        )
        print(
            json.dumps(
                {
                    "report": str(f.directory / "video-export-report.json"),
                    "checks": len(report["checks"]),
                }
            )
        )
    assert all(
        entry.get("returncode") == 0
        and entry.get("running") is False
        and entry.get("pid") == 0
        for entry in report["cleanup"]
    ), "Native cleanup was not acknowledged"


if __name__ == "__main__":
    main()
