"""Native Go + real browser evidence, never substitute old Python or mocked APIs."""

import pytest

from four_app_browser import BrowserCase, PROJECT_FILES

CASE = BrowserCase(
    criterion="four-editor-content",
    suite="content",
    title="Open independent homepage and projects using a native Go service",
    description="No API routes mocked; synthetic identity only.",
    files=PROJECT_FILES,
    timeout=150,
)
native_pages = CASE.native_fixture()


@pytest.mark.parametrize("application", CASE.parameters())
def test_native_editor_content(native_pages, application, twp_evidence):
    CASE.run(native_pages, application, twp_evidence)
