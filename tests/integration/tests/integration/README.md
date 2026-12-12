# 联动验收与历史记录

当前六个工坊分别在 Go 进程内运行 Core。执行入口、媒体路径、隔离数据和 TestWithProof 范围见[联动验收说明](../../README.md#testwithproof)。pytest 入口通过 `acceptance_paths.py` 定位套件和组合，避免依赖工作区上级路径或已退役的 Python 服务环境。

## 旧版组合

下文记录当时的独立服务、原版本与历史证据。旧命令仅用于追溯，当前验证以本目录对应的 Go 用例和页面回执为准。

当前基础能力验收由 [dsh-core 验证记录](../../repos/fpl-core/.agent-workbench/verification/README.md)维护，包含独立看板配置和任务、HTTP/WS 权限与恢复、DSH 连接层隔离安装、公开调用方示例与资源交接。

当前组合为独立 Core 服务 + FPL 看板 + 可选 DSH 连接器。默认托管模式需要验证开关启停、Core 关闭时等待工坊退出、快速重启及失败恢复。显式 manageService=false 的常驻模式继续验证关闭 DSH 后服务保持就绪。两种模式均检查宿主回调中断、资源恢复，以及独立运行包不依赖 FPL 源码或临时目录。

新增应用时，在这里登记“应用输入 → 公共能力任务 → 输出资源 → 应用接收”的场景。场景记录应用和 core 的版本、运行命令、结果及证据位置。提供方测试归各自仓库，联合场景验证真实交接。

临时报告与截图放总仓库 `.local/<任务>/`，正式场景说明与确定性用例纳入版本管理。


## 2026-11-23：Core 0.3.1 + 两工坊 0.1.0

组合命令：`repos/fpl-core/.runtime/worker-venv/bin/python scripts/verify_workshops.py`。执行前构建三个 tarball，安装各工坊自身环境、DSH CLI、FFmpeg、Chrome。脚本属于联合工作区，使用提供方的公开 CLI/API 与提供方维护的开发夹具，不导入其私有业务模块。

通过场景：真实进程创建项目；FFmpeg 导入和处理 MP4；剪辑片段交接至视觉画布；读取目标自己的媒体原件；真实 Core WS 生成任务与资源分块发布图片；专用 Harness profile 安装三份 tarball；两应用中文目录与入口、图标可读；停止 Harness 后服务仍运行；Chrome 创建项目、项目列表明暗主题、1440 与 768 编辑页面，无页面异常或 HTTP 失败。

证据 `.local/workshops-integration/1795430801637205000/result.json` 全部为 true，`ui-result.json` 两应用 errors/failed 均为空，截图同目录。供应商执行采用确定性夹具，不涉及付费请求。旧 FPL 数据、桌面 profile 和真实凭据不进入测试。各应用自身回归分别 18 / 9 项 Python 与各 3 项 Node；Core 205 项 Python 与 8 项连接层测试。

两个服务归档在开发目录外解包并全新安装，空配置启动、通用素材回退、图标与项目创建通过，归档无持久状态与秘密。正式桌面安装由同期安装任务单独验收；本组合脚本不修改桌面 profile。


最终部署核对：正式 Core 9310 通过认证 API 确认无在途任务后，以正常启动器加载 0.3.1，原配置与数据保留；源码恢复点位于 Core 自身 `.runtime/workshop-transition/source-0.3.0/`。两个工坊通过自身 API 确认空项目后重载最终代码，9360 / 9361 均 ready，Core 配对和双向片段连接均保留。正式 Core 认证应用目录中的两个工坊均为 ready。

启动器新增隔离延迟退出进程回归，验证 stop 等待原 PID 真正退出，连续 start 不会误认旧进程。最新服务归档逐文件核对启动器、归档脚本、插件清单、locale 与验证文档，内容与已推送源码一致。同期桌面安装任务对头像及插件说明的工作树改动予以保留，不并入本次提交。

三维延迟加载补测通过：在独立视觉服务中新建项目、切换白模预演、创建场景并载入真实 Vue/Three 编辑器，canvas 可见，两个应用均无 pageerror 或 HTTP 失败。证据 `.local/workshops-integration/1795432149747640000/`，含 `dsh-visual-workshop-previs-editor.png`；对应步骤已纳入正式浏览器组合脚本。第三方模型格式与复杂场景负载仍不由此单一场景替代。


## 2026-11-23：Core 0.4 与六工坊

新入口 `scripts/verify_workshops_accounts.py` 通过七个真实进程和提供方文档化的 Core fixture 验收统一账号、私人隔离、原生导出、思绪知识/社区逐篇授权/官方导入/写作/飞书闭环、Galgame 剧情、录音 WAV/ASR、Core 跨应用授权及真实 FFmpeg 片段交接。模型和飞书仅替换网络响应，任务、资源、WebSocket、状态和恢复代码实际运行。

设置 WORKSHOPS_UI_SCRIPT 和 WORKSHOPS_HARNESS_SCRIPT 为 README 中的两个脚本可加入 Chrome 与真实 tarball 安装验收。七份 tarball 在专用 profile 安装后六应用 ready；退出 Harness 后各独立服务仍就绪。证据 `.local/workshops-accounts/1795443042516017000/`，不含正式账号和旧业务数据。真实供应商/飞书账号付费执行及公网部署未测试。

各仓库 Python 回归：演示 56、思绪 88、Galgame 67、录音 5、视觉 18、剪辑 9；各应用 3 项 Node；Core 211 项 Python、8 项连接测试，原 2 个 Chrome 完整场景通过。界面额外检查六工坊与账号管理的明暗、宽窄屏与独立头像。

最终页面复核 `.local/workshops-accounts/1795443391996778000/` 等待真实富文本编辑器和剪辑时间线加载，Core `/account` 账号管理可见；七个页面 errors/failed 均为空。

六份服务归档均在开发目录外全新解包并安装自己的锁定 Python 环境，独立启动、界面与图标回退通过，证据 `.local/four-workshops-releases/1795443533491971000/`。正式 Core 已通过正常启动器升级到 0.4；六工坊使用正常 init/connect-core/start 部署在 9360–9365。更新前确认 Core 无在途任务，按影响范围保留配置、凭据及元数据库恢复点；更新后公开 SSO 核对原视觉 1 个项目保留、剪辑 0 项目保留、新四工坊为空，六个头像与 Core ready 目录通过。正式结果在 Core `.runtime/four-workshops-transition/formal-result.json`。Core 原有另一项未提交界面调整保留在 main 工作树及 stash，不并入本次迁移提交。


最终交付复核：从 GitHub 全新递归克隆检查七个固定版本可达；四个新应用各自锁定安装、TypeScript/Vite、Python 和 Node 测试通过，视觉/剪辑全新安装亦通过。编译器构建脚本限定锁定版本，原生 watcher 保持禁用。桌面 Core 0.4 与六工坊已安装启用，中文名称和应用头像正确，公开 ConfigEditor 完成各自 endpoint/credentialFile 配置，临时助手已卸载；关闭 DSH 时 9310 和 9360–9365 均继续 ready。

最终 Core 212 项 Python、9 项连接/目录投影；思绪 89 项 Python，其余工坊计数不变。新增无浏览器 cookie 的实际插件凭据读取进入公开七进程验收，全部通过，证据 `.local/workshops-accounts/1795446055115708000/`。服务和 DSH 双重登记统一投影为一张 ready 应用卡片，保留旧详情路径。

Galgame 最终 68 项 Python 通过；完整 WAV → 实时模型设置 → Core 持久 ASR → 文本/分段回执已加入正式组合脚本，最终七进程全部通过，证据 `.local/workshops-accounts/1795446672061005000/`。


写作流最终复核：思绪 93 项 Python 与 3 项 Node 通过。七进程验收在 Core 确定性夹具中显式设置 1 秒分块间隔，首段 SSE 到达时真实 Core 任务仍运行；关闭消费者后持久任务变为 cancelled。完整知识库、社区授权、官方导入、飞书、Galgame/录音 ASR 和 FFmpeg 交接再次全部通过，证据 `.local/workshops-accounts/1795447307265892000/`。


最终远端复核：Core 全新克隆的锁定安装、完整连接器/看板构建、9 项 Node（空 Python 字节码缓存）、公开调用方独立编译通过；思绪 93 与 Galgame 68 项 Python 在最终远端组合再次通过。正式 Chrome `/apps` 实测恰有六张唯一 ready 应用卡片，六个头像完整加载、页面标题为“未来道具研究所”、无页面错误；证据 Core `.runtime/four-workshops-transition/final-cards-result.json` 与 `final-six-cards.png`。


## 2026-11-24：插件托管生命周期与存储页面

执行 `node scripts/verify_plugin_lifecycle.mjs`，使用当前七份 tarball、真实 Cordis 生命周期、提供方公开 CLI/API、隔离账号与动态端口。验证七服务启用就绪、工坊关闭退出、再次启用产生新进程、Core 关闭先停依赖、重新启用恢复六工坊、最终全部退出。六项结果通过，证据 `.local/plugin-lifecycle/1795491953367/report.json`。不使用真实业务数据或付费模型调用。旧 Harness 业务夹具显式使用 manageService=false，由外层测试拥有服务。

Core 13 项 Node、227 项 Python、公开调用方编译通过；六工坊 Node 各 4 项及 Python 60/97/72/9/22/13 项通过。存储页完成卡片与内部任务标识不再展示，失败与恢复仍可见；明暗主题及 1440、800、390 宽度浏览器验收通过。
# 托管安装候选验收

新增入口为根目录 `testwithproof.config.ts` 和 `.testwithproof/catalog.yaml`。先暂存并构建七份候选 tarball，再运行 `python3 scripts/prepare_managed_harness.py`；它只安装到 `.runtime/plugin-managed-setup/`，不升级用户的 DSH。每次 Host 验收创建新的数据和环境目录，避免复用开发状态造成假通过。

自动验收覆盖包内载荷/锁文件/界面、缺失可选 peer、两个固定 Host、首次安装和授权、原生工具读写/导出、CAS 和重复回执、取消/损坏环境修复、正常启停及浏览器布局。业务组合仍使用原有公开 CLI/HTTP/WS 和提供方测试夹具，外部模型与账号响应被模拟；真实供应商计费、Intel 实机与其他平台不计入通过范围。

`twp --project "$PWD" --json run` 运行目录中的验收；`verify RUN_ID` 标记证据和人工审阅缺口，`export RUN_ID` 输出只读报告。运行产物通过忽略目录下的链接保存到 `.local/plugin-managed-setup/`，不要提交浏览器会话、安装回执、运行配置或私有日志。

## 2026-11-24：托管安装候选的本地固定组合

用户授权后在各插件 `main` 分别提交以下组合，随后更新总仓库 gitlink；未推送、发布或部署。候选保持既有包版本，正式发布仍需分配新版本并按最终包摘要重验。

| 插件 | 固定提交 |
| --- | --- |
| dsh-core | `bd49f06c8a708b93eaed08815b5a4f679970b6f2` |
| dsh-visual-workshop | `d959a7edc933515482724dcdcddd57688e816e3d` |
| dsh-video-editor | `aab1240ac78f9d08978bb87004006d7d4b763af6` |
| dsh-presentation-workshop | `1df4159b52eb1b85db5fc11b735410d090a3468b` |
| dsh-thought-workshop | `531e7e98e97f9b1b928eb0f08267e41eb55758a9` |
| dsh-galgame-workshop | `dec2a14b36561c5250c0f84013a8ca675ffc4c62` |
| dsh-audio-annotation | `60637c6f1293a1567fba412413a63c2f05605a28` |

最终自动运行 `2026-11-24T09-43-41-325Z-b59b5256` 的五项验收均通过：七份服务载荷与锁文件、桌面内置 DSH 0.2.2-rc.1 / Node 24.21.0、npm DSH 0.2.2-rc.5、七插件回归与七服务业务/界面联动。包括全新安装、浏览器批准授权、56 个原生工具注册与六工坊读写/导出、取消、虚拟环境解释器缺失后的修复，以及正常停服和重启后数据保留。Python 527 项、Node 46 项、工作区管理 12 项、Core 既有浏览器端到端 4 项通过。提交前仅清理 Core 公共供应商模块末尾多余空行，无行为变化。

证据位于忽略的 `.local/plugin-managed-setup/`，运行记录、安装包和服务载荷均有摘要。真实 HTTP/WS、Chrome 与 FFmpeg 实际执行；模型供应商和外部账号响应采用公开测试夹具。未验证真实付费供应商或 Intel 实机。TestWithProof 步骤与文件/截图证据完整，但人工审阅尚未完成；运行期间总仓库规则文档更新导致版本指纹 current=false，不将自动通过表述为人工认可。七插件受验源码与所提交源码一致，除上述末尾空行清理外未改变实现。

## 本机默认身份与网站创意工坊

Core 的 `web/e2e/creative.spec.ts` 覆盖默认本机免密与右上角网站账号连接。设置 `FPL_SOURCE_REPOSITORY` 后，以原站自有隔离夹具启动真实 HTTP 服务，验收发布方案包及下载安装到本机。四类能力保持禁用，stdio 需要显式配置。结果与既有检查差异见 [验收记录](../../docs/local-login-creative-verification.md)。

## 统一 Core 入口构建试点

`node scripts/verify_core_hub_lifecycle.mjs` 使用当前桌面版本的 Apple Silicon Core 测试包和思绪 service-package，启动隔离回环下载源。来源为真实公开桌面运行时，在独立测试数据中建立知识库、笔记历史、模板、多维表格与附件，然后通过公开备份导出。目标在没有开发工具的 PATH 下启动包内运行环境，按需安装并授权、迁入备份、重复提交后验证目标修改保留，再验证两个编辑窗口自动保存、卸载保留数据和重装读回文档／附件摘要。

`twp --project "$PWD" --json run --feature unified-hub` 执行完整桌面旅程和安全回归。安全回归另核对配对应用隔离、排队任务取消、准入持久化、远端未知结果阻止移除、失联／失败保存回执、删除阶段中断恢复及载荷验证。真实远端任务未知状态由夹具模拟，没有付费调用。`verify` 保留截图人工审阅项，`export` 交付只读报告。旧 verify_core_hub.mjs 仅为初始安装登录冒烟，不代表完整验收。

测试通过提供方公开停止命令回收自己创建的实例，不操作用户正式桌面，也不迁移真实个人数据。证据在 .local/unified-hub-lifecycle，正式测试环境在 Core 自身 .runtime/hub-lifecycle-tests。包内 build-manifest.json 固定入口、Core wheel、网页和目录摘要。安装包为本地签名候选，未公证；回环源不是公开下载地址。
