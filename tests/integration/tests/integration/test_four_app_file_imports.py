"""Directory and ZIP imports in each independent native app; no model execution."""

import pytest

from four_app_browser import BrowserCase

CASE = BrowserCase(
    criterion="four-file-imports",
    suite="file-imports",
    title="Import actual directory and ZIP, then inspect text and original downloads",
    description=(
        "Actual Go app/Core contracts, completed owner receipts, Chinese paths, empty ZIP directory "
        "and >1MiB complete binary hashes; 0 model calls."
    ),
    files=(
        "directory-import.png",
        "archive-import.png",
    ),
)
native_file_imports = CASE.native_fixture()


@pytest.mark.parametrize("application", CASE.parameters())
def test_file_imports(native_file_imports, application, twp_evidence):
    CASE.run(native_file_imports, application, twp_evidence)
