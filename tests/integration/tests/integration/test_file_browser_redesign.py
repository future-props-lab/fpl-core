"""Real file management and editor selection on six isolated Go accounts."""

import pytest

from four_app_browser import BrowserCase

CASE = BrowserCase(
    criterion="file-browser.rebuild",
    suite="file-browser",
    title="核对真实文件、项目引用和原件权限",
    description="在本工坊建立合成素材，操作文件夹，从编辑器选取素材并重载，再解除项目引用。",
    files=("files-light.png", "folder.png", "files-dark.png", "files-860.png",
           "native-picker.png", "native-result.png", "project-files.png"),
    timeout=300,
    script="file-browser-page.mjs",
    require_media=True,
)
file_pages = CASE.native_fixture()


class ConsoleEvidence:
    """Keep direct pytest runs usable without the TestWithProof plugin."""

    def attach(self, path, *, mime):
        print(mime, path)

    def step(self, title, description):
        print(title, description)


@pytest.mark.twp(CASE.criterion)
@pytest.mark.parametrize("product", CASE.applications())
def test_file_browser_rebuild(product, request, file_pages):
    try:
        evidence = request.getfixturevalue("twp_evidence")
    except pytest.FixtureLookupError:
        evidence = ConsoleEvidence()

    report = CASE.run(file_pages, product, evidence)
    for step in report["steps"]:
        evidence.step(step["title"], product)
