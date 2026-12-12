"""Tool API and MCP configuration in each native app; no external execution."""

import pytest

from four_app_browser import BrowserCase

CASE = BrowserCase(
    criterion="four-integration-configuration",
    suite="integration-configuration",
    title="Create, edit and delete Tool API/MCP settings, inspect retained discovery facts",
    description=(
        "Actual Go app/Core settings, encrypted credential retain/clear and CAS; no validation, "
        "command execution or model calls."
    ),
    files=(
        "tool-api-configuration.png",
        "mcp-retained-tools.png",
        "mcp-configuration.png",
    ),
    seed_common=True,
)
native_integration_configuration = CASE.native_fixture()


@pytest.mark.parametrize("application", CASE.parameters())
def test_integration_configuration(native_integration_configuration, application, twp_evidence):
    CASE.run(native_integration_configuration, application, twp_evidence)
