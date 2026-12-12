"""Offline checks for the embedded acceptance harness itself."""

from contextlib import redirect_stdout
from io import BytesIO, StringIO
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import Mock, call, patch
from urllib.error import HTTPError

SUITE = Path(__file__).resolve().parents[1]
with patch.object(sys, "path", [str(SUITE / "scripts"), *sys.path]):
    from go_environment import go_environment
    import verify_embedded_workshops as embedded


class LocalTools(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve()
        (self.root / "go.work").write_text("go 1.42.3\n")
        self.tools = self.root / "tools"

    def executable(self, name):
        tool = self.tools / name
        tool.parent.mkdir(parents=True, exist_ok=True)
        tool.touch(mode=0o700)
        return str(tool)

    def test_declared_fallback_explicit_selection_and_offline_environment(self):
        bundled = self.executable("../.runtime/toolchains/go1.42.3/go/bin/go")
        with patch.dict(os.environ, {
            "PATH": "", "GOPROXY": "direct", "GONOPROXY": "*", "GOTOOLCHAIN": "auto",
            "GOMODCACHE": "/test/modules", "GOCACHE": "/test/build", "GOWORK": "off",
        }, clear=True):
            go, env = go_environment(self.root)
            self.assertEqual(go, str(Path(bundled).resolve()))
            self.assertEqual(env["GOWORK"], str(self.root / "go.work"))
            self.assertEqual(env["GOPROXY"], "off")
            self.assertEqual(env["GONOPROXY"], "none")
            self.assertEqual(env["GOSUMDB"], "off")
            self.assertEqual(env["GOTOOLCHAIN"], "local")
            self.assertEqual(env["GOMODCACHE"], "/test/modules")
            self.assertEqual(env["GOCACHE"], "/test/build")
            os.environ["PATH"] = str(self.tools)
            installed = self.executable("go")
            self.assertEqual(go_environment(self.root)[0], installed)
            os.environ["FPL_GO"] = self.executable("custom")
            self.assertEqual(go_environment(self.root)[0], os.environ["FPL_GO"])
            os.environ["FPL_GO"] = "missing"
            with self.assertRaisesRegex(ValueError, "FPL_GO"):
                go_environment(self.root)

    def test_visual_requires_explicit_media_and_both_executables(self):
        with self.assertRaisesRegex(ValueError, "FPL_TEST_MEDIA_ENGINE_PYTHON"):
            embedded.visual_media(self.root, {})
        source = self.root / "repos/fpl-core/engines/media/engine.py"
        source.parent.mkdir(parents=True)
        source.touch()
        env = {
            "FPL_TEST_MEDIA_ENGINE_PYTHON": self.executable("python"),
            "FPL_MEDIA_ENGINE_PYTHON": "/wrong",
            "FPL_MEDIA_ENGINE_TOOL_DIRECTORY": str(self.tools),
        }
        self.executable("ffmpeg")
        with self.assertRaisesRegex(ValueError, "ffprobe"):
            embedded.visual_media(self.root, env)
        self.executable("ffprobe")
        media = embedded.visual_media(self.root, env)
        self.assertEqual(media["FPL_MEDIA_ENGINE_SCRIPT"], str(source))
        self.assertEqual(media["FPL_MEDIA_ENGINE_PYTHON"], env["FPL_TEST_MEDIA_ENGINE_PYTHON"])

    def test_other_workshops_do_not_borrow_visual_runtime_or_reuse_data(self):
        app = "thought-workshop"
        web = self.root / "repos" / app / ".runtime/web"
        web.mkdir(parents=True)
        (web / "index.html").touch()
        with (patch.dict(os.environ, {"FPL_GO": self.executable("go")}, clear=True),
              patch.object(subprocess, "run", return_value=Mock(returncode=0)),
              patch.object(embedded, "exercise") as exercise, redirect_stdout(StringIO())):
            first = embedded.verify([app, app], self.root)
            second = embedded.verify([app], self.root)
        self.assertNotEqual(first.parent, second.parent)
        self.assertEqual(exercise.call_count, 2)
        self.assertEqual(exercise.call_args.args[2], second.parent / app)
        self.assertNotIn("FPL_MEDIA_ENGINE_PYTHON", exercise.call_args.args[-1])
        report = json.loads(second.read_text())
        self.assertEqual([entry["application"] for entry in report["applications"]], [app])


class PrivateFileChecks(unittest.TestCase):
    def test_numeric_status_only_and_no_error_body_in_diagnostics(self):
        session = embedded.Session("http://127.0.0.1")
        for status in (401, 403):
            failure = HTTPError("url", status, "sensitive", {}, BytesIO(b"401 sensitive"))
            with patch.object(session.opener, "open", side_effect=failure):
                if status == 401:
                    session.request("/private", expected=401)
                else:
                    with self.assertRaisesRegex(RuntimeError, "403") as caught:
                        session.request("/private", expected=401)
                    self.assertNotIn("sensitive", str(caught.exception))
        with patch.object(session.opener, "open") as opened:
            opened.return_value.status = 200
            with self.assertRaisesRegex(RuntimeError, "200"):
                session.request("/private", expected=401)

    def test_split_character_truncation_and_fresh_anonymous_session(self):
        prefix = "汉".encode().ljust(65535, b"x")
        content = prefix + "字".encode()
        correct = dict(kind="text", text=prefix.decode(), truncated=True)
        session = Mock()
        with patch.object(embedded, "Session") as anonymous:
            session.request.side_effect = [content, correct]
            embedded.check_file(session, "id", content, prefix)
            self.assertEqual(anonymous.return_value.request.call_args_list, [
                call("/v1/files/id/preview", expected=401),
                call("/v1/files/id/content", expected=401),
            ])
            for bad in ({"kind": "unsupported"}, {"text": prefix.decode() + "�"}, {"truncated": 1}):
                session.request.side_effect = [content, {**correct, **bad}]
                with self.assertRaisesRegex(RuntimeError, "UTF-8"):
                    embedded.check_file(session, "id", content, prefix)
            session.request.side_effect = [prefix]
            with self.assertRaisesRegex(RuntimeError, "原件"):
                embedded.check_file(session, "id", content, prefix)

    def test_stop_on_start_failure_and_failed_check(self):
        for startup_error in (None, RuntimeError("start")):
            cli = Mock(side_effect=[startup_error, None])
            with self.assertRaises(RuntimeError):
                with embedded.running(cli, "12345", Path("/web")):
                    raise RuntimeError("exercise")
            self.assertEqual(cli.call_args_list, [
                call("start", "--port", "12345", "--web-root", "/web"), call("stop"),
            ])

    def test_cli_failure_does_not_dump_logs_or_credentials(self):
        failure = subprocess.CalledProcessError(1, ["init"], stderr=b"private-cli-error")
        with tempfile.TemporaryDirectory() as data:
            (Path(data) / "go-service.log").write_text("private-account")
            with (patch.object(subprocess, "run", side_effect=failure),
                  patch.object(embedded.socket, "socket"),
                  self.assertRaises(RuntimeError) as caught):
                embedded.exercise("app", "binary", Path(data), Path("/web"), {})
            self.assertNotIn("private-account", str(caught.exception))
            self.assertNotIn("private-cli-error", str(caught.exception))


if __name__ == "__main__":
    unittest.main()
