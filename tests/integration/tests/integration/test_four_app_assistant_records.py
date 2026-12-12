"""Assistant records and file operations in each independent native app; no model execution."""

import pytest

from four_app_browser import BrowserCase

CASE = BrowserCase(
    criterion="four-assistant-records",
    suite="assistant-records",
    title="Import, preview and download real attachments, then fork and delete assistant records",
    description=(
        "Actual browser/app/Core contracts, >1MiB binary hash, source-file retention and native "
        "cleanup; message seed is explicit public API, 0 model calls."
    ),
    files=(
        "assistant-files.png",
        "assistant-preview.png",
        "assistant-fork.png",
        "assistant-deleted.png",
    ),
)
native_assistant_records = CASE.native_fixture()


@pytest.mark.parametrize("application", CASE.parameters())
def test_assistant_records(native_assistant_records, application, twp_evidence):
    CASE.run(native_assistant_records, application, twp_evidence)
