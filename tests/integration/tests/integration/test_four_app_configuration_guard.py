"""Native stop must retain an unsaved integration configuration draft."""

import pytest

from four_app_browser import BrowserCase

CASE = BrowserCase(
    criterion="four-configuration-guard",
    suite="configuration-guard",
    title="Refuse native stop with unsaved configuration, explicitly resume, save and stop",
    description=(
        "Actual Go stop/save barrier and browser draft; no configured command, external service or "
        "model execution."
    ),
    files=(
        "configuration-stop-blocked.png",
    ),
)
native_configuration_guard = CASE.native_fixture()


@pytest.mark.parametrize("application", CASE.parameters())
def test_configuration_guard(native_configuration_guard, application, twp_evidence):
    CASE.run(native_configuration_guard, application, twp_evidence)
