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

## TestWithProof

在包含 `go.work` 和 `repos/` 的组合根目录运行。工作区的配置导入这里的执行器，独立组合由 `prepare.py` 从固定提交复制同一份套件。pytest 使用单独的环境。已有可用环境时可把解释器的绝对路径放进 `FPL_TEST_PYTHON`。

```sh
uv venv --python 3.13 .runtime/acceptance
uv pip install --python .runtime/acceptance/bin/python 'pytest==9.2.0'
twp --project "$PWD" --json doctor
twp --project "$PWD" --json run --feature current-go-boundaries
```

从输出取得运行编号后，分别执行 `twp --project "$PWD" --json verify "$run_id"` 和 `twp --project "$PWD" --json export "$run_id"`。浏览器截图、请求轨迹和导出文件按场景核对。执行成功、附件完整、版本仍匹配以及人工已审核是四个不同的状态。修改代码或重新固定版本后应对新组合复验。

| 场景 | 运行输入与覆盖范围 |
| --- | --- |
| `current-go-boundaries`、`local-authorization` | 用本地测试身份核对事务、授权和各工坊独立会话。前者运行选定 Go 用例，后者还需工坊 Web 构建和媒体环境。 |
| `packed-embedded-go` | 设置 `FPL_DSH_BIN` 指向本机 DSH 0.2.2-rc.5，`FPL_DSH_RECEIPTS` 指向七包 `native-connectors.json`。提供与 Go 提交一致的包、Core 的 Node 依赖、六端 Web 产物（可设 `FPL_TEST_WEB_ROOT`）及 `FPL_TEST_MEDIA_ENGINE_PYTHON`、`FPL_TEST_MEDIA_TOOL_DIRECTORY`。系统临时根路径不能含 `.local`。用临时授权核对视觉拒绝与批准、六方创建及重读。解绑后通过各自本地会话再次核对编号。仅覆盖外部进程模式，正式安装和按需启动需分别验证。 |
| `project-create-recovery` | 通过 `FPL_TEST_WEB_ROOT` 指定六个工坊的前端产物，提供媒体引擎、Chrome 和演示工坊的 Playwright。用当前 Go 工作树、临时账号和合成数据走六个首页、六个列表、演示的文稿复制、模板、示例和冲突另存，以及录音的项目 JSON 和识别 JSON 导入。Chrome 丢弃第一次成功创建的响应，核对手动重试同号同内容且仅新增一次。录音使用一秒合成 WAV，重试不重复上传，确认后进入编辑器再读取详情。识别导入仅提交 JSON 约定的片段字段，不发起识别。其他工坊的非首页入口另丢弃第一次详情响应，确认只重读，并检查演示来源删除或更新后副本仍然独立。 |
| `protocol-regression` | 七个提供方的 Go 存储与 Node 插件测试、工坊本地 Git 选库、Core 公开消费示例的严格类型检查。先在 Core 和工坊安装冻结依赖，并在当前组合的 `repos/fpl-core` 和 `repos/visual-workshop` 分别执行 `pnpm build:connector`。部分宿主和传输为合成输入。 |
| `file-browser` | 以当前组合已提交的 Go 源码启动六个工坊，准备配套的 Web、媒体引擎和 Chrome。演示和思绪须包含 `GET /v1/app/file-projects/{project}/references`。检查从引用到解除引用的编号清单、原件保留和匿名拒绝，并验证文件页没有下载文稿或笔记全文。`FPL_TEST_WEB_ROOT` 只选择前端，不能用它切换后端版本。 |
| `four-*` 中的页面与编辑器、`six-editor-shutdown` | 安装 Node、演示工坊 Web 内的 Playwright、Core 依赖及本机 Chrome。页面默认取当前组合已提交的 Go 源码，六端关停使用当前工作树。页面证据含所选源码及 Web 文件摘要。 |
| `independent-workflows`、`native-video-export` | 提供实际的 FFmpeg、ffprobe、媒体和剪辑引擎。业务回归用可控的外部依赖。导出页用 Chrome 保存时间线并下载 MP4，核对原片摘要、编码、帧数和像素。 |
| `distribution`、`unified-hub` | 先用选定提交构建七份原生连接器。默认回执在 `.runtime/plugin-builds/native-connectors.json`，可用 `FPL_DSH_RECEIPTS` 指向实际文件。分发校验读取同目录另外两份回执并比对当前提交。`unified-hub` 还要在本组合 `repos/fpl-core` 执行 `pnpm build:connector`，归档构建不会在源码目录留下产物。生命周期还需真实 DSH CLI，可指定 `FPL_DSH_BIN`。它使用回环合成 HTTP，截图为调用结果报告。 |

浏览器验收可显式设置 `FPL_TEST_WEB_ROOT`，其下应有 `<工坊>/.runtime/web/index.html`。预构建页面复制到本次验收的私有目录，核对逐文件摘要后启动服务。工作树模式记录 Go 源码及内嵌目录的摘要，并对本次实际编译的程序单独计算 SHA-256。Skill 与剪辑导出在未指定页面根时从固定版本构建。显式使用测试输入后，浏览器夹具不会回读个人启动配置。按场景提供以下绝对路径，避免混用其他工坊的引擎。

- 公共图片与视频封面使用上文的三项 `FPL_TEST_MEDIA_*` 设置。
- 剪辑使用 `FPL_TEST_VIDEO_ENGINE_PYTHON`、`FPL_TEST_VIDEO_ENGINE_SCRIPT`、`FPL_TEST_VIDEO_ENGINE_TOOL_DIRECTORY`、`FPL_TEST_VIDEO_MEDIA_ENGINE_SCRIPT` 和 `FPL_TEST_VIDEO_EXPORT_ENGINE_SCRIPT`。
- 演示使用 `FPL_TEST_PRESENTATION_ENGINE_PYTHON` 和 `FPL_TEST_PRESENTATION_ENGINE_SCRIPT`。Galgame 使用 `FPL_TEST_GALGAME_ENGINE_PYTHON` 和 `FPL_TEST_GALGAME_ENGINE_SCRIPT`。

按需选择场景。独立 Core 的首次授权、旧账号交接、旧浏览器批准和真实迁入等六项只保留原验收标准与历史运行编号，等待人工复核。其脚本可从本仓库 `0eae154:tests/integration` 追溯。其余历史桌面、托管、迁移和真实目录专项仍需各自的输入与操作授权。当前 Go 的隔离验证不代表曾访问原账号、安装桌面包或迁入业务数据。

## 构建与验证范围

`scripts/build_go_payloads.py` 使用精确版本的 Core 和工坊源码、已构建的 Web 输入及显式 `--media-tool-directory`。组合检出、源码快照与原生包共用 Core 的 `scripts/workshop_modules.py` 生成 Go 工作区，从各自的 `go.mod` 读取 Go、Core 和 toolkit 版本。各方声明的同一依赖版本不一致时，构建会中止。

`scripts/build_native_connectors.py` 使用同一套输入制作离线候选，要求准备本机第三方依赖。工坊的 UI 来自选定提交的 `packages/js`，同时核对工坊的 Core 锁。仅联动锁等元数据变化允许与提供方提交分开。开发工作树的 `node_modules/@fpl` 不能替换已选源码。两个打包入口均支持 `--workspace`，都不会安装或发布候选。

`check_core_pins.py` 还按每个工坊的锁核对离线工具生成器。升级时按[构建工具说明](../../packages/js/runtime/workshop-build/README.md)同步，再在工坊根目录用 `python3 scripts/generate-native-tools.py --check` 验证清单。

## 需要额外输入的专项场景

三工坊单进程场景由 `three-go-embedded` 条目维护，执行脚本在 `tests/integration/three-go-embedded.spec.mjs`。在组合目录提供私有 `.runtime/go-migration/2026-12-03/three-app-embedded-acceptance/{video,presentation,thought}.json`，使用各提供方公开源码启动器 version 2 配置，并准备明确的应用二进制、已构建前端、Chrome 与既有 Electron 依赖。每次运行建立唯一新测试目录；不指向真实来源根，不启动或停止共享 Core。此场景验证真实文件导入导出配置、并行窗口和退出隔离，不证明原账号迁入完成。

原账号交接单独由 `three-go-source-embedded` 条目维护。此场景只使用已通过公开 `migrate-embedded` 完成切换的三个原应用目录和各仓库私有 `.runtime/local-source.json`，要求 version 2；不会自动迁入或初始化账号。切换前先私有保存三个 `*-pre-embedded-baseline.json`（原账号摘要、模型目录、原项目列表），置于组合目录 `.runtime/go-migration/2026-12-03/three-app-runtime/reports/`。联动场景核对原身份、模型与项目连续、抽样完整原件、全部43个Skills/1018文件闭包、各自端口及三个原生窗口独立退出。与各提供方 `local-source.usable` / `local-source.desktop` 的历史读取、编辑导出及正常重启报告共同审阅；六个结果未知上传不重放。私有配置、原账号数据及凭据不得提交到组合仓库。

`public-source-history` 只沿四工坊当前私有 `local-source.json` 和已经显式激活的 `published-public-history.json` 验收，不自动迁入、初始化或启停来源 Core。用 `FPL_HISTORY_APPS` 明确限制应用；未运行的应用不算通过。逐个核对原执行器类型、全部消息、运行状态、事件与九份附件完整摘要；实际打开历史界面与文件对话框，PNG在文件预览区完成解码并确认关闭后blob URL回收，旧写入与运行请求被拒绝。剪辑、演示和思绪还显式新建独立对话／附件并正常同根重启；视觉重启由其持有者另行协调并保存独立证据。本场景不调用模型，不恢复旧代理登录，不重放未知任务。

更新提供方与工坊的提交后，运行 `python3 tests/integration/scripts/check_core_pins.py --repos ../`，核对六个 `fpl-core.lock.json` 的版本、包路径与公开依赖。校验读取 Git 提交中的元数据，不改动本地开发链接，也不验证远端是否已经推送。


## 仅用原生媒体工具的验收

录音元数据和切分检查可仅显式设置 `FPL_TEST_MEDIA_TOOL_DIRECTORY=/absolute/tools`，该目录必须同时包含可执行的 `ffmpeg` 和 `ffprobe`。非视觉工坊只选择这个变量时，夹具不再要求视觉 Python 引擎，也不读取本机私有启动配置补齐依赖。视觉工坊仍需完整媒体引擎；如果显式选择 Python/脚本，则按完整媒体配置校验。

`six-editor-shutdown` 会创建合成录音任务，不能把其他工坊文本场景所需的环境当作录音工具环境。未配置工具时保留明确 HTTP 错误，准备工具后关联原运行重测。选择完整六端时仍准备视觉媒体引擎，逐端核对即时停服、双窗口独立保存、同文档冲突、解决后重开和单窗口放弃。执行通过不自动完成人工审阅。


## 刷新证据时固定输入与临时目录

页面套件通常从已提交提供方生成 Go 源码快照，六端关停套件明确读取当前工作树；Web 使用本次选定的构建文件快照。比较报告时分别核对 Go 提交或工作树摘要、Web 文件清单和运行编号，不把一种输入的结果直接扩大到另一种输入。创建恢复需要明确提供 `FPL_TEST_WEB_ROOT`；缺项时先补输入，再关联原失败运行重测。

隔离夹具创建目录后先取规范绝对路径，再生成 Go 工作区。macOS 系统临时目录可能经 `/var` 别名访问，未规范化会让 Go 把当前模块与工作区路径识别为不同位置。这里只改变新建测试目录的记录方式，不迁移业务目录。

构建候选包时使用独立检出和与之匹配的回执根。提供方目录的符号链接不等于只读构建输入，一些产物会写入该检出的 `.runtime`；不要把现有开发目录当作独立候选的输出目录。DSH 运行使用系统临时 profile，候选包验证与正式应用安装分别记录；默认回执不是本轮输入时，显式指定回执而不覆盖现有配置。

执行通过、证据完整、版本来源和人工认可各自核对。旧失败、预检拒绝及测试注入保留；不会因为重跑通过就覆盖原记录，也不由 Agent 自动认可人工项目。
