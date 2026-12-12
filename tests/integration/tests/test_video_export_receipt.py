"""Export checks must fail closed even if the browser exited successfully."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from suite_paths import SUITE

with patch.object(sys, "path", [str(SUITE / "scripts"), *sys.path]):
    import verify_native_video_export as export


class VideoExportReceipt(unittest.TestCase):
    def test_browser_needs_successful_requests_and_an_ordered_receipt(self):
        steps = [{"kind": "ui-timeline-save-reload", "durationUs": 1_000_000, "color": "#123456"},
                 {"kind": "ui-export-preflight-submit", "preset": "720p30", "frameCount": 30, "taskId": "id"},
                 {"kind": "ui-completed-mp4-download", "publicOriginalSHAEqual": True, "sha256": "a" * 64}]
        receipt = dict(modelsCalled=0, errors=[], editorClosed=True, requests=[{"status": 200}], checks=steps)
        self.assertEqual(export.verify_browser(receipt), "a" * 64)
        for change in (dict(failure="failed"), dict(modelsCalled=1), dict(errors=["error"]),
                       dict(editorClosed=False), dict(requests=[]), dict(requests=[{"status": 409}]),
                       dict(checks=[]), dict(checks=steps[::-1]),
                       dict(checks=[steps[0], {**steps[1], "frameCount": 29}, steps[-1]]),
                       dict(checks=[*steps[:2], {**steps[2], "publicOriginalSHAEqual": False}])):
            with self.subTest(change=change), self.assertRaises(ValueError):
                export.verify_browser({**receipt, **change})

    def test_requires_real_720p_h264_frames_and_color(self):
        stream = dict(codec_type="video", codec_name="h264", width=1280, height=720,
                      r_frame_rate="30/1", nb_frames="30")
        pixel = [18, 52, 86]
        export.verify_media({"streams": [stream]}, [18, 51, 85])
        for field, wrong in dict(codec_name="vp9", width=1920, height=1080,
                                 r_frame_rate="60/1", nb_frames="29").items():
            with self.subTest(field=field), self.assertRaises(ValueError):
                export.verify_media({"streams": [{**stream, field: wrong}]}, pixel)
        for bad in ([], [18, 52], [24, 52, 86], [18, 46, 86], [18, 52, 80]):
            with self.assertRaises(ValueError):
                export.verify_media({"streams": [stream]}, bad)

    def test_no_implicit_local_engine_or_private_configuration(self):
        with patch.dict(os.environ, {}, clear=True), patch.object(export, "Fixture") as fixture:
            with self.assertRaisesRegex(ValueError, "FPL_TEST_VIDEO_ENGINE"):
                export.main()
            fixture.assert_not_called()

    def test_only_owned_editor_can_stop_and_status_must_agree(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder).resolve()
            control = {"binary": root / "fpl-video", "dataRoot": root / export.APP, "environment": {}}
            fixture = SimpleNamespace(directory=root, env={}, apps={export.APP: {"control": control}})
            stopped = subprocess.CompletedProcess([], 0, json.dumps(dict(running=False, ready=False, pid=0)))
            running = subprocess.CompletedProcess([], 0, json.dumps(dict(running=True, ready=True, pid=1)))
            with patch.object(subprocess, "run", side_effect=[stopped, stopped]) as run:
                self.assertEqual(export.stop_editor(fixture)["application"], export.APP)
                self.assertEqual([c.args[0][1] for c in run.call_args_list], ["stop", "status"])
            with patch.object(subprocess, "run", side_effect=[stopped, running]):
                with self.assertRaisesRegex(RuntimeError, "status"):
                    export.stop_editor(fixture)
            control["dataRoot"] = root.parent
            with patch.object(subprocess, "run") as run:
                with self.assertRaisesRegex(ValueError, "fixture paths"):
                    export.stop_editor(fixture)
                run.assert_not_called()
