"""Browser executor contracts without starting a service or browser."""

import json
from pathlib import Path
import re
import runpy
import subprocess
from types import SimpleNamespace
from unittest.mock import Mock, patch
import zipfile

import pytest

import four_app_browser as browser
from acceptance_paths import SUITE


def load(name):
    path = SUITE / "tests/integration" / f"test_four_app_{name}.py"
    return runpy.run_path(str(path))["CASE"]


def test_only_catalog_entries_are_marked(monkeypatch):
    monkeypatch.delenv("FPL_PAGE_APPLICATION", raising=False)
    catalog = (SUITE / ".testwithproof/catalog.yaml").read_text(encoding="utf-8")
    criteria = set()
    for name in ("assistant_pages", "assistant_records", "common_pages", "configuration_guard",
                 "file_imports", "integration_configuration", "skill_reads",
                 "editor_content", "editor_lifecycle", "go_pages"):
        case = load(name)
        editor = name in {"go_pages", "editor_content", "editor_lifecycle"}
        expected = browser.EDITORS if editor else browser.APPS
        assert set(case.applications()) == set(expected)
        for param in case.parameters():
            app, = param.values
            mark, = param.marks
            assert mark.name == "twp"
            assert mark.args == ("four-" + name.replace("_", "-") + "." + app,)
            criteria.add(mark.args[0])
    assert len(criteria) == 54
    families = {key.split(".")[0] for key in criteria}
    declared = set(re.findall(r"^\s*- id: (four-[\w-]+\.[\w-]+)", catalog, re.MULTILINE))
    assert criteria == {key for key in declared if key.split(".")[0] in families}


def test_focused_reruns(monkeypatch):
    case = load("skill_reads")
    monkeypatch.setenv("FPL_PAGE_APPLICATION", "audio-annotation")
    assert case.applications() == ["audio-annotation"]
    assert case.parameters()[0].marks[0].args == ("four-skill-reads.audio-annotation",)
    assert not load("editor_content").applications()
    monkeypatch.setenv("FPL_PAGE_APPLICATION", "unknown")
    with pytest.raises(ValueError, match="FPL_PAGE_APPLICATION"):
        case.applications()


@pytest.mark.parametrize("prebuilt", [True, False])
def test_prepare_failure_closes_own_fixture(monkeypatch, tmp_path, prebuilt):
    monkeypatch.setenv("FPL_PAGE_APPLICATION", "video-editor")
    if prebuilt:
        monkeypatch.setenv("FPL_TEST_WEB_ROOT", str(tmp_path))
    else:
        monkeypatch.delenv("FPL_TEST_WEB_ROOT", raising=False)
    with patch.object(browser, "Fixture") as create:
        create.return_value.prepare.side_effect = RuntimeError("startup failed")
        setup = load("skill_reads").native_fixture()
        with pytest.raises(RuntimeError, match="startup failed"):
            next(setup.__wrapped__())
        create.assert_called_once_with(applications=["video-editor"], seed_common=True, committed_web=not prebuilt)
        create.return_value.close.assert_called_once_with()


@pytest.mark.parametrize("name,mode,script", [
    ("skill_reads", "skill-reads", "verify-go-pages.mjs"),
    ("go_pages", None, "verify-go-pages.mjs"),
    ("common_pages", "common", "verify-go-pages.mjs"),
    ("editor_lifecycle", "content", "verify-go-lifecycle.mjs"),
])
def test_executor_paths_and_evidence(name, mode, script, tmp_path, monkeypatch):
    monkeypatch.setenv("FPL_PAGE_SUITE", "unrelated")
    case = load(name)
    evidence = Mock()
    app = "visual-workshop"
    fixture = SimpleNamespace(directory=tmp_path, apps={app: {"cookies": {"session": "synthetic-secret"}}})

    def invoke(args, **options):
        assert args[:4] == ["node", str(SUITE / "scripts" / script), "private.json", app]
        assert options["cwd"] == browser.ROOT
        assert options["env"].get("FPL_PAGE_SUITE") == mode
        assert options["env"]["FPL_PAGE_APPLICATION"] == app
        output = Path(args[-1])
        output.mkdir()
        with zipfile.ZipFile(output / "trace.zip", "w") as trace:
            trace.writestr("trace.trace", "synthetic receipt")
        for artifact in case.files:
            if artifact.endswith(".zip"):
                with zipfile.ZipFile(output / artifact, "w") as archive:
                    archive.writestr("SKILL.md", "synthetic fixture")
            else:
                (output / artifact).write_bytes(b"sample")
        (output / "browser.json").write_text(json.dumps({
            "application": app, "runtime": "native Go", "steps": ["observed"], "mockedRoutes": False,
        }))
        return subprocess.CompletedProcess(args, 0)

    with patch.object(browser.subprocess, "run", side_effect=invoke):
        case.run((fixture, "private.json"), app, evidence)
    attached = {call.args[0].name for call in evidence.attach.call_args_list}
    expected = {"go-versions.json", "trace.zip", "browser.json", *case.files}
    expected.add("web-versions.json")
    if name == "skill_reads":
        assert {"skill-export.zip", "uploaded-skill-version1.zip"} <= attached
    assert attached == expected


@pytest.mark.parametrize("name", ["browser.json", "result.json", "trace.zip", "skill-export.zip", "uploaded-skill-version1.zip"])
def test_unredacted_evidence_is_refused(name, tmp_path):
    evidence = Mock()
    path = tmp_path / name
    secret = "synthetic-secret"
    if name.endswith(".zip"):
        with zipfile.ZipFile(path, "w") as trace:
            trace.writestr("trace.trace", secret)
    else:
        path.write_text(json.dumps({"value": secret}))
    with pytest.raises(pytest.fail.Exception, match="session field"):
        browser.attach_browser_file(path, evidence, [secret])
    evidence.attach.assert_not_called()


def test_nonzero_exit_keeps_failure_evidence_and_redacts_stderr(tmp_path):
    app = "video-editor"
    secret = "synthetic-only-session"
    fixture = SimpleNamespace(directory=tmp_path, apps={app: {"cookies": {"session": secret}}})
    evidence = Mock()
    output = tmp_path / (app + "-assistant-browser")
    output.mkdir()
    (output / "failure.png").write_bytes(b"sample")
    with patch.object(browser.subprocess, "run", return_value=subprocess.CompletedProcess(
        [], 1, stderr="failed on " + secret,
    )):
        with pytest.raises(pytest.fail.Exception) as failure:
            load("assistant_pages").run((fixture, "private.json"), app, evidence)
    assert str(failure.value) == "failed on [redacted]"
    evidence.attach.assert_any_call(output / "failure.png", mime="image/png")


def test_success_exit_cannot_certify_mocked_routes(tmp_path):
    app = "video-editor"
    fixture = SimpleNamespace(directory=tmp_path, apps={app: {"cookies": {}}})
    output = tmp_path / (app + "-assistant-browser")
    output.mkdir()
    with zipfile.ZipFile(output / "trace.zip", "w") as trace:
        trace.writestr("trace.trace", "sample")
    (output / "browser.json").write_text(json.dumps({
        "application": app, "runtime": "native Go", "steps": ["sample"], "mockedRoutes": True,
    }))
    with patch.object(browser.subprocess, "run", return_value=subprocess.CompletedProcess([], 0)):
        with pytest.raises(AssertionError):
            load("assistant_pages").run((fixture, "private.json"), app, Mock())


def test_file_browser_one_criterion_cannot_silently_select_one_app(monkeypatch):
    path = SUITE / "tests/integration/test_file_browser_redesign.py"
    monkeypatch.setenv("FPL_PAGE_APPLICATION", "audio-annotation")
    monkeypatch.delenv("TWP_EVENTS", raising=False)
    assert runpy.run_path(str(path))["CASE"].applications() == ["audio-annotation"]
    monkeypatch.setenv("TWP_EVENTS", "synthetic-only")
    proof = runpy.run_path(str(path))
    assert set(proof["CASE"].applications()) == set(browser.APPS)
    marks = proof["test_file_browser_rebuild"].pytestmark
    assert set(next(m.args[1] for m in marks if m.name == "parametrize")) == set(browser.APPS)
