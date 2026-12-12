"""Native Go + real browser evidence, never substitute old Python or mocked APIs."""

import pytest

from four_app_browser import BrowserCase, EDITOR_FILES

CASE = BrowserCase(
    criterion="four-editor-lifecycle",
    suite="content",
    title="Edit a saved project, block shutdown during composition and recover after restart",
    description="Native CLI stop + actual browser persistence; IME refusal, explicit resume and restart.",
    files=EDITOR_FILES + ("blocked.png", "dirty-editor.png", "restarted-editor.png"),
    script="verify-go-lifecycle.mjs",
)
native_pages = CASE.native_fixture()


@pytest.mark.parametrize("application", CASE.parameters())
def test_native_editor_lifecycle(native_pages, application, twp_evidence):
    CASE.run(native_pages, application, twp_evidence)
