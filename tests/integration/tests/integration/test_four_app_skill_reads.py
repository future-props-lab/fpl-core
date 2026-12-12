"""Read actual owned Skill versions, text and image files in each native app."""

import os

import pytest

from four_app_browser import BrowserCase

CASE = BrowserCase(
    criterion="four-skill-reads",
    suite="skill-reads",
    title="Read, upload, version, configure and delete owned Skills",
    description=(
        "Actual version files, Chinese text, exact preview/export image pixel [12,34,56,255], a "
        "downloaded three-file ZIP, persisted enabled/tag settings, actual v1/v2 uploads, default v2 "
        "after reload, and unchanged v1 ZIP; malformed ZIP rejected; confirmed deletion reloads "
        "absent and old archive is 404 while the original sample remains; no execution or model "
        "calls."
    ),
    files=(
        "skill-text.png",
        "skill-image.png",
        "skill-versions.png",
        "skill-configuration.png",
        "skill-uploaded-versions.png",
        "skill-uploaded-default.png",
        "skill-deleted.png",
        "skill-export.zip",
        "uploaded-skill-version1.zip",
    ),
    seed_common=True,
    committed_web="FPL_TEST_WEB_ROOT" not in os.environ,
)
native_skill_reads = CASE.native_fixture()


@pytest.mark.parametrize("application", CASE.parameters())
def test_skill_reads(native_skill_reads, application, twp_evidence):
    CASE.run(native_skill_reads, application, twp_evidence)
