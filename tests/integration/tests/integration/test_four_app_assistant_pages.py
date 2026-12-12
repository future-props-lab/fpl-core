"""Shared assistant view against each native Go application."""

import pytest

from four_app_browser import BrowserCase

CASE = BrowserCase(
    criterion="four-assistant-pages",
    suite="assistant",
    title="Open the shared assistant without executing a model",
    description="Actual Go HTTP APIs; no substituted provider routes.",
    files=(
        "assistant.png",
        "assistant-narrow.png",
    ),
    timeout=150,
)
native_assistant = CASE.native_fixture()


@pytest.mark.parametrize("application", CASE.parameters())
def test_assistant_pages(native_assistant, application, twp_evidence):
    CASE.run(native_assistant, application, twp_evidence)
