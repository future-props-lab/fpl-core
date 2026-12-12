"""Native Go browser checks. Each executor gets an independent fixture and receipts."""

from dataclasses import dataclass
import json
import os
import subprocess

import pytest

from acceptance_paths import ROOT, SUITE
from browser_evidence import MIME, attach_browser_file, check_browser_result
from go_page_fixture import APPS, Fixture

# Only these editors have a create-button mapping and exercise* scenario in
# verify-go-pages / verify-go-lifecycle. Shared pages cover all six products.
EDITORS = ("visual-workshop", "video-editor", "presentation-workshop", "thought-workshop")
EDITOR_FILES = ("saved-editor.png", "narrow-projects.png")
PROJECT_FILES = ("home.png", "projects.png", "dark-projects.png", *EDITOR_FILES, "plugin-pairing.png")


@dataclass(frozen=True)
class BrowserCase:
    criterion: str
    suite: str
    title: str
    description: str
    files: tuple[str, ...]
    timeout: int | None = 180
    require_media: bool = False
    seed_common: bool = False
    committed_web: bool = False
    script: str = "verify-go-pages.mjs"

    def applications(self):
        # The file browser maps all six independent cases to one aggregate criterion.
        # A local CLI selector must never narrow that proof.
        if self.suite == "file-browser" and os.environ.get("TWP_EVENTS"):
            return list(APPS)
        selected = os.environ.get("FPL_PAGE_APPLICATION")
        if selected and selected not in APPS:
            raise ValueError("Unknown FPL_PAGE_APPLICATION")
        supported = EDITORS if self.suite in ("", "content") else APPS
        return [app for app in supported if not selected or app == selected]

    def parameters(self):
        return [
            pytest.param(app, marks=pytest.mark.twp(f"{self.criterion}.{app}"))
            for app in self.applications()
        ]

    def native_fixture(self):
        @pytest.fixture(scope="session")
        def native_pages():
            if self.require_media and not os.environ.get("FPL_TEST_MEDIA_ENGINE_PYTHON"):
                pytest.fail("请显式配置 FPL_TEST_MEDIA_ENGINE_PYTHON 及 Core 媒体工具目录。")
            fixture = Fixture(applications=self.applications(), seed_common=self.seed_common,
                              committed_web=self.committed_web)
            try:
                yield fixture, fixture.prepare()
            finally:
                fixture.close()

        return native_pages

    def run(self, prepared, application, evidence):
        fixture, manifest = prepared
        evidence.attach(fixture.directory / "go-versions.json", mime=MIME[".json"])
        evidence.attach(fixture.directory / "web-versions.json", mime=MIME[".json"])
        evidence.step(self.title, self.description)
        suffix = f"-{self.suite}" if self.suite else ""
        output = fixture.directory / f"{application}{suffix}-browser"
        secrets = [s for s in fixture.apps[application]["cookies"].values() if len(s) >= 8]
        env = {**os.environ, "FPL_PAGE_APPLICATION": application}
        # An inherited selector must never silently change a homepage proof.
        if self.suite:
            env["FPL_PAGE_SUITE"] = self.suite
        else:
            env.pop("FPL_PAGE_SUITE", None)
        try:
            result = subprocess.run(
                ["node", str(SUITE / "scripts" / self.script), str(manifest), application, str(output)],
                cwd=ROOT, env=env, capture_output=True, text=True, timeout=self.timeout,
            )
        finally:
            for name in (*self.files, "failure.png", "trace.zip", "browser.json"):
                path = output / name
                if path.is_file():
                    attach_browser_file(path, evidence, secrets)
        check_browser_result(result, secrets)
        assert (output / "trace.zip").is_file()
        report = json.loads((output / "browser.json").read_text(encoding="utf-8"))
        assert report["application"] == application
        assert report["runtime"] == "native Go" and report["mockedRoutes"] is False
        assert report["steps"] and not report.get("failures") and not report.get("errors")
        for name in self.files:
            assert (output / name).stat().st_size > 0, name
        return report
