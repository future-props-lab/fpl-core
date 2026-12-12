# 跨工坊联动验收

本目录维护原工作区的验收脚本、测试、TestWithProof 配置与目录。Core 使用当前检出的已提交版本，其他应用使用 workshops.lock.json 中的提交。当前运行只接受六工坊各自的 Go 与进程内 Core，不提供旧运行时兼容。

在 Core 根目录运行以下命令准备一个新目录。可选的 `--providers /path/to/repos` 从已有仓库离线检出同一组固定提交。提供方版本、组合锁和验收入口均来自 Core 已提交版本。准备过程只复制版本化源代码和验收入口，运行依赖按所选测试安装，测试数据放在新目录。

```sh
python3 tests/integration/prepare.py ../fpl-acceptance
cd ../fpl-acceptance
python3 -B -m unittest discover -s tests -p 'test_*.py'
python3 scripts/check_go.py --list
```

## Go 与内嵌工坊

在准备好的目录执行以下命令。检查工具本身的单测不需要启动工坊。

```sh
python3 -BO -m unittest discover -s tests -p test_embedded_workshops.py
python3 scripts/check_go.py
python3 scripts/verify_embedded_workshops.py --application thought-workshop
```

两个 Python 入口都接受 `--workspace` 指定含 `go.work` 和 `repos/` 的组合根目录。个人联合工作区的同名脚本将此目录传给 Core，原有命令保持可用。Go 工具按 `FPL_GO`、系统 `go`、组合目录中与 `go.work` 声明版本匹配的 `.runtime/toolchains/go<版本>/go/bin/go` 选择。若指定了不可用的 `FPL_GO`，命令直接报错。验收禁用工具链和模块下载，请先准备本机依赖。缓存优先采用 `GOMODCACHE` 和 `GOCACHE`，其次是已存在的 `.runtime/go-mod-cache` 和 `.runtime/go-build-cache`，其余使用 Go 默认缓存。

运行 `verify_embedded_workshops.py` 前，按各工坊的构建说明生成各自的 `.runtime/web/index.html`。可重复传入 `--application` 选择工坊，省略时验收全部六方。视觉工坊启动时还会核对媒体预览引擎。请按 Core 的 [媒体引擎说明](../../engines/media/README.md) 准备独立环境，使用绝对路径。

- `FPL_TEST_MEDIA_ENGINE_PYTHON` 指定解释器，默认采用组合内 `repos/fpl-core/engines/media/.venv/bin/python`。
- `FPL_TEST_MEDIA_ENGINE_SCRIPT` 可覆盖组合内 `repos/fpl-core/engines/media/engine.py`。
- `FPL_TEST_MEDIA_TOOL_DIRECTORY` 指向已准备好可执行文件 `ffmpeg` 和 `ffprobe` 的目录。工具目录需要明确提供。

若未设置上述测试变量，也可分别提供 `FPL_MEDIA_ENGINE_PYTHON`、`FPL_MEDIA_ENGINE_SCRIPT` 和 `FPL_MEDIA_ENGINE_TOOL_DIRECTORY`。只测其他五方的文本预览时无需准备视觉引擎。

每次在 `.local/embedded-workshops/<唯一标识>/` 构建各应用，使用隔离根与本地会话，检查项目文件入口与上传。重启前后均核对账号、完整原件及 `GET /v1/files/{id}/preview` 的 64 KiB UTF-8 截断边界，并确认无会话请求原件和预览都收到 HTTP 401。脚本会停止测试进程。所有选中应用通过后才写 `report.json`，其中不包含凭据、原件内容或账号资料。隔离目录中的数据与服务日志仅供本地排查。此检查不调用付费模型，也不证明图片和视频渲染正常。

## 其他场景

执行实际联动场景时，从准备好的目录运行原有 TestWithProof 条目。全局 Core 配对和 Python 业务服务场景已退役。

## 构建与验证范围

`scripts/build_go_payloads.py` 使用精确版本的 Core 和工坊源码、已构建的 Web 输入及显式 `--media-tool-directory`。组合检出、源码快照与原生包共用 Core 的 `scripts/workshop_modules.py` 生成 Go 工作区，从各自的 `go.mod` 读取 Go、Core 和 toolkit 版本。各方声明的同一依赖版本不一致时，构建会中止。

`scripts/build_native_connectors.py` 使用同一套输入制作离线候选，要求准备本机第三方依赖。工坊的 UI 来自选定提交的 `packages/js`，同时核对工坊的 Core 锁。仅联动锁等元数据变化允许与提供方提交分开。开发工作树的 `node_modules/@fpl` 不能替换已选源码。两个打包入口均支持 `--workspace`，都不会安装或发布候选。

`check_core_pins.py` 还按每个工坊的锁核对离线工具生成器。升级时按[构建工具说明](../../packages/js/runtime/workshop-build/README.md)同步，再在工坊根目录用 `python3 scripts/generate-native-tools.py --check` 验证清单。

## 需要额外输入的专项场景

三工坊单进程场景由 `three-go-embedded` 条目维护，执行脚本在 `tests/integration/three-go-embedded.spec.mjs`。在组合目录提供私有 `.runtime/go-migration/2026-12-03/three-app-embedded-acceptance/{video,presentation,thought}.json`，使用各提供方公开源码启动器 version 2 配置，并准备明确的应用二进制、已构建前端、Chrome 与既有 Electron 依赖。每次运行建立唯一新测试目录；不指向真实来源根，不启动或停止共享 Core。此场景验证真实文件导入导出配置、并行窗口和退出隔离，不证明原账号迁入完成。

原账号交接单独由 `three-go-source-embedded` 条目维护。此场景只使用已通过公开 `migrate-embedded` 完成切换的三个原应用目录和各仓库私有 `.runtime/local-source.json`，要求 version 2；不会自动迁入或初始化账号。切换前先私有保存三个 `*-pre-embedded-baseline.json`（原账号摘要、模型目录、原项目列表），置于组合目录 `.runtime/go-migration/2026-12-03/three-app-runtime/reports/`。联动场景核对原身份、模型与项目连续、抽样完整原件、全部43个Skills/1018文件闭包、各自端口及三个原生窗口独立退出。与各提供方 `local-source.usable` / `local-source.desktop` 的历史读取、编辑导出及正常重启报告共同审阅；六个结果未知上传不重放。私有配置、原账号数据及凭据不得提交到组合仓库。

`public-source-history` 只沿四工坊当前私有 `local-source.json` 和已经显式激活的 `published-public-history.json` 验收，不自动迁入、初始化或启停来源 Core。用 `FPL_HISTORY_APPS` 明确限制应用；未运行的应用不算通过。逐个核对原执行器类型、全部消息、运行状态、事件与九份附件完整摘要；实际打开历史界面与文件对话框，PNG在文件预览区完成解码并确认关闭后blob URL回收，旧写入与运行请求被拒绝。剪辑、演示和思绪还显式新建独立对话／附件并正常同根重启；视觉重启由其持有者另行协调并保存独立证据。本场景不调用模型，不恢复旧代理登录，不重放未知任务。

更新提供方与工坊的提交后，运行 `python3 tests/integration/scripts/check_core_pins.py --repos ../`，核对六个 `fpl-core.lock.json` 的版本、包路径与公开依赖。校验读取 Git 提交中的元数据，不改动本地开发链接，也不验证远端是否已经推送。
