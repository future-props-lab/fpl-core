<!-- Original operational documentation retained during the README showcase refresh. -->

[← 返回项目首页](../README.md)

# FPL Core

独立运行的模型、编程智能体、本地模型、任务和资源服务。看板复用现有 FPL 的页面、主题与组件；DeepSeek Harness 通过可选连接层接入。

产品内嵌公共包和桌面迁移见 [产品内嵌 Core](embedded.md)。独立服务入口继续用于迁移期间兼容。

## 启动看板

需要 Node.js 22+、pnpm、uv。Python 依赖安装到本仓库 `.runtime/worker-venv/`。

```sh
pnpm install --frozen-lockfile
pnpm setup:service
pnpm build
pnpm start
```

默认地址为 `http://127.0.0.1:9310`。直接打开即可免密使用本机所有者。启动器的一次性票据入口继续兼容；刷新页面沿用有效会话。

```sh
pnpm start:with-dsh   # 启动 Core、打开看板并唤起 DSH
pnpm dashboard        # 为现有 Core 打开新的已认证看板
pnpm status
pnpm stop
```

`start` 和 `start:with-dsh` 重复运行会复用现有实例。关闭浏览器不停止 Core；插件托管模式随开关及 Harness 退出正常停止，manageService=false 时使用 stop 显式停止。没有开机自启动登记。端口可通过 `--port 9312` 指定，后续命令使用相同参数。

服务、配置、加密密钥、资源与状态位于 `.runtime/core/`。首次使用从空目录开始，不导入已有 FPL 或 Harness profile 数据。日常操作通过看板与 `/v1` API 完成。

## 看板

首页保留 AI 应用的四个文件夹，侧栏「应用」可搜索已安装应用。应用通过 DSH 插件安装并启用，由 `registerApplication({dashboard})` 自动登记；停用或卸载注销入口，重连同步最新目录。可安装示例见 [插件应用示例](../examples/dashboard-app/README.md)。现有 FPL 的具体工坊随各自应用插件迁入，当前公共服务包提供应用目录与安装接入能力。

- 模型与智能体：供应商分组、连接、模型、默认模型用途，五种 CLI 检测与连接。
- 模型测试：持久对话和附件、图像与视频生成、语音合成与识别、实时语音、本地视频增强。
- 调用日志：来源、模型、状态、耗时、真实用量和请求结果详情。
- 智能体测试：在编程智能体页面提交测试，直接查看本次进度与输出、停止测试或恢复结果查询。
- 文件管理：沿用原版列表与网格、类型筛选和排序；支持目录层级、新建、重命名、移动、移除、分块上传、图片/SVG/音频/视频/PDF/文本预览与下载，以及 ZIP 和本地文件夹导入、ZIP 导出。Office 等其他格式下载后查看。
- 外部连接：创建与撤销 DSH 配对，查看连接状态。

模型协议与本地模型范围见 [能力盘点](scope.md)。本地 MLX / Metal 模型需要 Apple Silicon、macOS 15+；FFmpeg 使用本机可执行文件。RelayVSR 单次最多 300 帧、1080p 输入。

角色素材沿用本机交付包，放在 `.runtime/assets/brand/`，构建时物化到被忽略的 `web/public/brand/`。来源和使用范围见 [界面迁移记录](../.agent-workbench/maintenance/extraction/ui-extraction.json)。插件图标与看板标签页统一使用品牌包的 `icon.webp`（项目 logo 的 256px 版本）；连接层构建将其复制到 `lib/icon.webp`，通过 manifest 和 `./icon` 导出，打包时随 `lib/` 分发。公开源码不携带个人角色资源。 已安装本机品牌资源时，使用 `pnpm build:local` 构建本机运行页面；它保留原 logo 和首页红莉栖图片/动画，并在资源不完整时停止。`pnpm build` 仍生成通用分发界面。VAD 模型和 WASM 由锁定的 npm 依赖准备。

## 连接 DeepSeek Harness

1. 在独立看板的「外部连接」创建配对凭据。
2. 构建并打包连接层：

   ```sh
   pnpm build:connector
   pnpm pack --pack-destination .runtime/packages
   ```

3. 在 Harness 插件管理中安装生成的 tarball；插件包只包含连接代码和公共类型。
4. 打开 Harness「设置 → FPL Core 连接」，保存配对凭据。插件默认连接本机 9310 端口；其他地址通过插件 `endpoint` 参数指定。

连接层继续提供 `ctx.dshCore`。应用登记后可提交任务、交接资源和提供任务工具。Core 可通过连接层调用 DSH 已配置的原生模型；连接层也向 DSH 注册提交、查询和停止 Core 任务的工具。供应商密钥由 Core 管理，DSH Credentials 仅保存配对凭据。

DSH 断开后，独立供应商和本地任务继续执行；依赖 DSH 的在途调用保留输出并显示中断。重连不自动重放已中断的模型调用。

## 开发与验证

```sh
pnpm build
pnpm test
pnpm contracts:generate
pnpm test:consumer
pnpm test:harness  # 先生成连接器 tarball；仅使用隔离 profile
pnpm --dir web exec playwright install chromium
pnpm --dir web test:e2e
```

已有 Chrome 时可使用 `CORE_TEST_BROWSER_CHANNEL=chrome pnpm --dir web test:e2e`。所有自动测试使用 `.local/` 下的隔离状态。接口与恢复语义见 [API 契约](api.md)，迁移原因见 [架构决策](../.agent-workbench/verification/legacy-decisions.md)，证据见 [验收记录](../.agent-workbench/verification/README.md)。

## 独立运行包

运行 `pnpm release:service` 在 `.runtime/releases/` 生成可搬移运行目录，并在 `.runtime/packages/` 生成压缩包。运行包包含 Python 代码、锁定依赖、已构建看板和启动器；在其目录执行 `pnpm setup:service` 后即可 `pnpm start:with-dsh`。配置和业务状态初始为空，与开发目录相互独立。

DSH 连接层单独使用 `pnpm build:connector` 和 `pnpm pack --pack-destination .runtime/packages` 打包。更新桌面现有插件时，在插件管理中安装新包并重新配对。

## 集成中心

打开看板「集成」管理工具 API、MCP、Skill 和外部连接。DSH 配对已放入「外部连接」，每个连接独立显示状态与操作。「从 DSH 导入 / 导入到 DSH」复制选定配置及鉴权，默认停用，确认后可在目标端启用。此功能要求新版 0.3.0 DSH 连接器；仅更新独立服务不会替换桌面插件。接口、插件适配器和恢复规则见 [集成中心](integrations.md)。


## Core 0.4 统一账号

看板名称为「未来道具研究所」，技术包与应用 ID 保持兼容。打开右上角账号进入 `/account`，管理员可创建/禁用账号、设置密码和撤销应用授权。初始本机账号沿用原 Core 状态；新账号拥有独立配置、资源和任务。日常使用无需设置 Core 密码；已有 Core 账号仍可通过 `/login?core=1` 登录。首次可以用 `pnpm dashboard --no-open --output .runtime/core-launch.json` 生成仅本机可读的一次性入口，然后在账号页设置密码。不要发送该文件或提交到 Git。

工坊在自己的仓库运行 `pnpm setup`，再用其文档的 `connect-core --launch-file` 入口登记统一身份；9360–9365 对应视觉、剪辑、演示、思绪、Galgame、录音标注。应用直接登录和独立桥接也会出现在 Core 目录中。DSH 插件默认通过所属启动器管理服务，工坊插件要求 Core 0.5.0，老的 DSH Core 连接器与原任务、资源协议仍兼容。


统一数据位置与旧 FPL 交接见 [存储与迁移](storage.md)。本机所有者可从看板顶部“存储”进入设置，未来工坊初始化自动使用该根目录的自有子目录。


## 插件开关与本机服务（0.5）

按用户选择，启用插件会调用所属应用公开启动器，等待就绪后登记；关闭、卸载或退出 Harness 会正常停止该服务，保留项目、账号、配对与任务回执，不自动重提结果未知的付费调用。Core 关闭时先等待依赖工坊停止，再停止自身。

本机安装包保存路径型服务安装描述，不包含解释器、账号或密钥。其他机器请先安装并 setup 独立服务，在插件参数 serviceDirectory 指定正式服务目录。manageService 默认 true；显式设为 false 可保留只连接、服务常驻模式。统一存储下自动定位本应用 plugin.json，原 credentialFile 仍兼容。启动失败会报告原因与安装目录 .runtime/plugin-lifecycle 私有日志；迁移停写期间拒绝从插件启动。

## DSH 托管安装与原生工具（候选）

当前源码候选面向 macOS，兼容 DSH `0.2.2-rc.1` 与 `0.2.2-rc.5`。在 DSH 插件管理中启用 Core 和需要的工坊，再打开设置 → **FPL 安装与连接**：先安装 Core，再安装工坊，打开 Core 看板确认账号，选择工坊并授权，最后回到向导完成连接。首次安装会联网准备 uv（本机缺失时）、固定 Python 3.13.15 和锁定的生产依赖；FFmpeg / ffprobe 由用户另行安装。

每个 npm 候选包自带自己的 Python 服务与已编译界面；不依赖开发仓库或安装机路径。代码和环境默认保存在 `~/Library/Application Support/DSH-FPL-Runtime/.runtime`，业务数据仍由各自独立服务管理。已有 `serviceDirectory`、外部常驻服务和手动配对入口继续有效。

详见 [安装、修复与兼容约定](managed-setup.md)。`pnpm pack:plugin` 会重建并打包 `.runtime/packages/` 中的候选 tarball；不会发布。候选源码保留现有版本号，正式发布前须统一确定新版本和最小 Core 依赖，并重新验收对应包摘要。

## GitHub 资源库与创意工坊

左侧“创意”直接浏览公开 GitHub 资源，无需 FPL 网站账号。默认来源为 [FPL Resources](https://github.com/EmiyaredA/fpl-resources)。在“来源管理”可添加兼容资源仓库、普通 Skill 目录或 SKILL.md 链接；支持默认分支、指定分支或固定提交。含 `/` 的分支需填写完整分支名。首轮不支持私有仓库。

Skills、工具 API 和 MCP 配方可一键导入到当前应用、当前账号的集成中心，副本默认停用；模板、工作流、预设及素材可浏览，暂不写入工坊业务数据。远程命令和脚本不会在导入时运行，真实凭据在本机集成中心配置。重复导入复用已有回执，新版以独立副本安装，不覆盖已有配置；名称冲突时修改导入名称。

来源目录、文件与导入绑定完整 Git 提交并校验 Git blob 摘要。缓存允许网络故障时继续浏览；详情只读取资源声明的文件，过期预览不展示。来源更新不会自动修改本地能力，移除来源不会删除已导入副本。原网站账号与创作数据保留在存储中，但界面不再提供网站登录、发布或撤回入口。

正式接口与配方格式见 [GitHub 资源库协议](resource-library.md)。

## 本机原版加载动画

`pnpm build:local` 使用 `.runtime/assets/brand/loading/` 中完整的 12 个原 FPL 加载素材，显示红莉栖跑步与八件悬浮道具。素材缺失时构建停止；安装原品牌包后再构建。整页连接、打开工坊使用 page 加载状态，页面内部跳转使用 region；延迟显示、后台暂停和减少动态效果沿用原版组件。

素材只用于本机，来源与 SHA256 记录在 `.runtime/assets/brand/loading-source.json`。运行与构建不依赖原 FPL 目录；通用分发继续使用 `pnpm build`，不包含个人角色素材。

浏览器刷新也使用原 FPL 的 HTML 首屏加载动画：在 React 与工坊代码下载前即可展示，加载完成后自然交给应用；快速刷新不人为延长等待。
