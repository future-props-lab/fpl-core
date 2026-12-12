"""Exercise authenticated Go APIs and shared pages in all six workshops."""

import pytest

from four_app_browser import BrowserCase

ENDPOINTS = (
    "/v1/auth/me", "/v1/core/identity/me", "/v1/core/model-providers",
    "/v1/app/file-projects", "/v1/files", "/v1/file-folders",
)
SCREENSHOTS = (
    "native-preview", "file-preview", "file-changes", "archive-export", "file-removal",
    "files", "models", "integrations", "integrations-工具-API", "integrations-MCP", "integrations-Skill",
)
CASE = BrowserCase(
    criterion="four-common-pages",
    suite="common",
    title="预览应用与公共文件",
    description="核对原生预览、文件内容、项目范围及文件夹操作，分块上传并校验下载归档。",
    files=tuple(name + ".png" for name in SCREENSHOTS),
    timeout=150,
)

native_common = CASE.native_fixture()


@pytest.mark.parametrize("application", CASE.parameters())
def test_common_capabilities(application, twp_evidence, native_common):
    fixture, _ = native_common
    app = fixture.apps[application]
    for path in ENDPOINTS:
        result, _ = fixture.request(app["origin"], app["cookies"], "GET", path)
        assert isinstance(result, (dict, list))
    twp_evidence.step("核对六个已认证接口", "当前应用会话可读取账号、身份、模型、项目、文件和文件夹。")
    report = CASE.run(native_common, application, twp_evidence)
    assert report["failures"] == []
    assert [s["path"] for s in report["steps"] if "path" in s] == [
        "/core/files", "/core/model-service", "/core/integrations",
    ]
    twp_evidence.step("查看模型服务", "空账号的模型目录已加载，没有执行生成任务。")
    twp_evidence.step("切换集成页签", "工具 API、MCP 和 Skill 均显示已创建的禁用样例。")
