# API 与运行契约

Core 作为公开 Go/Python 库嵌入各工坊，账号、供应商配置、任务与资源由所属工坊持有。普通运行不启动独立 Core 端口。本文中 Core HTTP 能力由应用装配并按其公开前缀提供；实际路由以提供方 OpenAPI、Go 接口及契约测试为准。

## 本机访问

使用目标工坊的桌面或源码入口。Go 工坊通过受控 `/__desktop/entry` 和本地登录 state 恢复原账号；Python 工坊由桌面启动密钥建立产品会话。普通写入继续验证 Host、Origin、会话与 CSRF。存储不可用时明确失败，不以空库代替。

## 看板页面协议

迁入 FPL 页面使用 Core 拥有的目录、默认模型、智能体、本地模型、测试会话、生成、转录、语音、视频增强和日志接口。采用的页面协议定义保存在 `maintenance/reference-python/dsh_core_worker/fpl_page_contract.json`，新服务在此基础上发布自己的 OpenAPI；不依赖 FPL 网站、账号服务和私有存储。

目录统一使用 catalog revision CAS。冲突返回 409、`revision_conflict` 和当前目录，页面保留输入。密钥响应仅返回是否配置，不返回明文。会话保存消息、参数和附件，执行使用结构化历史，失败或取消的 assistant 消息不进入下一轮上下文。

SenseAudio 适配器已退役。账号运行时在任务恢复前，以同一事务移除其目录、连接、默认模型引用及专属密钥；其他连接共用的凭据保留。历史任务和资源仍可读取，未完成任务标记 `interrupted` / `provider_removed`，不再允许恢复。旧数据导入跳过这些连接和密钥，在回执中记录 `skipped_retired_providers` 数量。历史任务的 `provider_kind` 是不参与路由的字符串，当前模型选项与配置仍使用受限枚举。

实时语音的兼容选项接口返回 `{"models":[]}`；已认证的旧 WebSocket 客户端收到 `capability_unavailable` 后正常关闭。通用 `voice` / `audio_generation` 能力标识保留，当前没有对应远程供应商实现。

`/v1/tasks` 提交与查询持久任务，`/v1/resources` 管理资源；资源通过内容入口鉴权读取。图片、视频、音频可预览，其他类型以附件下载。文件内容保存 SHA-256，分块读写沿用现有校验与恢复协议。

## DSH 公共调用接口

`@dsh-plugin-fpl/dsh-core` 保留 `ctx.dshCore` 名称，作为 DSH 进程内适配器，不接收旧 Core endpoint 或全局配对配置。

- `registerApplication({id,name,tools,dashboard?})` 登记本进程应用，返回注销函数。
- `registerNativeTools` 按提供方完整 schema 校验工具请求与响应；业务请求发往对应工坊。
- `localServiceConfiguration(id)` 返回该工坊 Library 凭据位置，或明确选择的既有数据根；不读取旧共享 Core 安装登记，不初始化业务数据。
- `importResourceStream`、`importResource`、`putResource`、`resource`、`resourceChunk` 在 DSH 自有传输目录交接附件，验证长度及 SHA-256。流式传输最大256 MiB，单块最多1 MiB，小文件读取最多8 MiB。

模型调用、任务提交、查询和取消使用目标工坊公开接口。适配器不再提供全局 `submit/task/events/cancel` 或共享账号服务。

## 任务与恢复

状态为 `queued → running / processing → completed / failed / cancelled`，另外保留 `recoverable` 和 `interrupted`。同一应用和会话内，相同 request_id、相同输入返回原回执；变更输入返回 409 `idempotency_conflict`。默认模型与连接在入队时冻结。

任务事件按递增序号保存，含状态转换、文本、进度和用量。`/v1/tasks/{id}/stream` 支持 `after` 游标；终态另返回当前持久快照。关闭页面不重提任务，停止按钮发送显式取消命令。

有供应商任务编号或结果 URL 的任务从原回执恢复查询；未知提交结果显示中断，不自动重提。显式恢复本地视频任务可以重新处理原件，不进行付费供应商重提。DSH 断开时，独立供应商/本地任务继续执行，依赖 DSH 的调用保留已有输出并显示中断。

## 持久路径

应用业务数据位于 `~/Library/Application Support/FPL/dsh-<应用名>/`。Go 应用的内嵌 Core 状态位于自己的 `core/`；现有 Python 桌面位于自己的 `embedded-core/`。账号密钥、任务回执和原件随所属应用保存。源码与正常 App 使用同一数据根。

DSH 自身只保存宿主集成与文件传输数据；程序、解释器、网页构建保留在提供方 `.runtime/`。历史独立 Core 及唯一恢复材料离线保存在 Library，不作为正常启动入口。见[存储与迁移](storage.md)。

## 插件应用目录

应用通过 `ctx.dshCore.registerApplication` 登记稳定 ID、工具和可选 dashboard。`invoke({method:'state',params:{}})` 返回 `mode: embedded-applications` 和本进程应用列表；不存在独立 Core 的应用目录同步或配对 WebSocket。URL 不包含凭据。停用插件注销能力，应用和已提交任务继续运行。

## 集成配置

MCP、Skill、工具 API 与外部连接的配置、凭据和回执由所属工坊持有。通过其公开配置接口和显式导出/导入交换，普通导出不含明文密钥。导入配置不自动启用或执行。旧独立 Core 的全局 DSH 配对及 Host 安装授权路径已退役。

## 工坊模型参数目录

工坊通过内嵌 Core 的公开模型目录取得供应商、模型及参数选项，并在任务入队时重新校验和冻结。目录响应不包含密钥。DSH 调用提供方公开工具，不通过独立 Core WebSocket 查询目录。

## 内嵌账号与跨工坊授权

工坊独立保存账号及供应商配置。历史迁移保持原账号 ID、项目归属、凭据和任务，不使用新账号覆盖原身份。各应用中的授权和密钥访问由自己的内嵌 Core 验证。

跨工坊交接使用提供方签发的短期、精确请求授权，绑定当前账号、来源/目标应用、方法、路径及内容摘要。目标保存自己的原件；不共享数据库，不读取另一工坊私有路径。签名 HTTP 交接和未知任务不重放由联动验收覆盖。

飞书等远端写入由持有凭据和步骤回执的应用执行；结果未知时保留待核对状态，不盲目再次写入。

## 本机服务生命周期

`manageService` 默认 false，只连接已运行工坊。显式启停须提供本应用的 `nativeGo` 程序和既有数据，或明确的服务目录；不从旧共享 Core 的托管记录自动选择安装。

`ctx.dshCore.manageLocalService` 返回 start/stop/resume 控制，调用提供方公开 CLI。`invoke` 仅提供 state、setup.status 及明确登记的本应用启停。未选择控制的应用拒绝 setup.start/stop/resume。`id: core` 始终拒绝。

保存、未知结果和在途任务检查归应用；失败保留原实例。停用/卸载插件只解除注册，不停止应用或取消任务。

## 文件管理（原版浏览器适配）

`GET /v1/file-library` 继续返回当前账号的 `items`、`folders`、`breadcrumbs` 和 `next_cursor`，增加匹配范围的 `file_count`、`folder_count`。查询支持 `folder_id`、`search`（全库文件及文件夹名称）、`kind=all|image|video|audio|pdf|text|file`、`sort=updated|name|size`、`limit`（1–200）和 `after`。同一次分页保持查询和排序；失效游标返回 409，请从第一页重新读取。历史时间缺失时返回 null，不伪造更新时间。

- `GET/POST /v1/file-library/folders`：读取账号内目录或新建目录（`name`、可空 `parent_id`）。
- `PATCH/DELETE /v1/file-library/folders/{id}`：重命名、移动或删除空文件夹。PATCH 显式传 `parent_id: null` 表示移到根目录；省略则保留。拒绝同级同名、循环目录和非空删除。
- `PATCH/DELETE /v1/file-library/entries/{id}`：修改文件显示名（`name`）、位置（可空 `folder_id`），或从文件管理移除。PATCH 使用 `expected_revision`，DELETE 使用同名查询参数，旧版本返回 409。原始资源保持不可变，移除只隐藏文件管理条目，工坊已有引用继续有效。
- `GET /v1/file-library/entries/{id}/content?download=true`：经过账号和库条目校验的内容与下载入口，下载采用当前显示名。移除后此入口返回 404；公共 `/v1/resources/{id}/content` 继续服务原有工坊引用。非安全媒体仍强制附件，SVG 和 PDF 由看板通过受认证 Blob 预览；文本预览最多读取 200 KiB。PDF/SVG 大于 32 MiB 时下载查看。
- `POST /v1/file-library/archive-imports`：multipart `request_id`（UUID）、可空 `parent_id`、`archive`（ZIP）。
- `POST /v1/file-library/directory-imports`：multipart `request_id`、可空 `parent_id`、顺序对应的 `paths` 和 `files`。
- `GET /v1/file-library/imports/{request_id}`：读取当前账号的导入状态与完成回执。相同请求及内容返回原结果，内容或目标变化返回 409；中断后可用同一回执继续，已完成原件与条目不会重复生成。浏览器仅查询未知结果，须用户重新选择相同输入后显式继续。
- `GET /v1/file-library/folder-export?folder_id=...`：导出当前文件夹及其子目录，不指定则导出文件库。ZIP 在账号运行目录内生成短生命周期临时文件，逐原件校验摘要后传输，关闭响应时释放。

导入预检拒绝绝对路径、上级路径、重复/冲突路径、符号链接和加密归档。单次含隐式父目录最多 5000 项，ZIP 压缩输入和解压后的文件合计均最多 256 MiB。逐文件提交允许保留部分成功；发生中断时保留回执并提示核对或继续，不自动重复导入。以上所有操作复用账号会话、Origin 和 CSRF 验证；管理员也不能操作其他账号的条目，不改变既有迁移账本或 schema。

## 旧 FPL 网站连接与公开能力副本（兼容接口）

`GET /v1/fpl-connection` 返回网站地址、公开账号资料与网站权限；`POST /login|logout|change-password` 使用该前缀管理独立网站会话。网站密码不持久化，Cookie/CSRF 只在 Core 后端加密保存，按本地账号隔离。远程认证错误返回 424 与 `X-FPL-Auth-Required`，不会使本机 Core 退出。网络错误返回 502；不会自动重放写请求。

`/v1/creative-workshop/items`、`/releases/{id}` 及封面、上传、发布、撤回路由适配原站的固定公开业务接口；没有任意 URL 转发入口。`POST /items/from-integration` 从当前本机集成创建远程草稿，使用允许公开字段，排除凭据与本机命令。

`POST /installations/preview` 输入 release_id 和可选 names，取得预览 id、依赖、目标名称、冲突与安装状态；`POST /installations` 带 preview_id、release_id 和 names，确认时使用已保存的预览名称并重新核验来源版本。预览绑定网站账号，有效期一小时。回执通过 `GET /installations/{id}` 读取；`POST /installations/{id}/stdio` 配置本机命令。副本默认停用，方案同一事务登记，附件失败补偿；重复请求读取既有回执。

版本下载协议由原站 `/v1/creative-workshop/releases/{id}/package` 提供并拥有：schema_version=1、根 release_id、parts 中的公开 release、archive_base64 与 archive_sha256。Skill 归档经有界 ZIP 校验，名称调整同时更新 SKILL.md。新连接文件 schema_version=1 沿用 Access 加密私有文件协议，安装回执复用已登记 integration_transfer_receipts 表，无既有账本改写或数据迁移。


## GitHub 资源库

创意界面使用独立于网站账号的 Core 资源源与导入接口：`/v1/resource-sources`、`/v1/resource-library/imports`。内嵌产品经 `/v1/core` 适配，沿用产品的本地会话、权限与 CSRF 边界。接口及配方格式见 [GitHub 资源库协议](resource-library.md)。旧网站接口仅保留兼容，不再由创意页面调用。

### 产品首页扩展（Core UI）

`@fpl/core-ui` 导出 `CoreWorkspaceProps` 与 `CoreHomeProps`。产品可传入 React 组件：

```tsx
const ProductHome = lazy(() => import('./ProductHome'));
createRoot(root).render(<CoreWorkspace home={ProductHome} />);
```

Core 在已认证的外框、查询 Provider 和页面 Suspense 内挂载首页，传入：

- `navigateCore(path)`：使用 Core 相对路由（如 `/files`）；产品业务页面使用自身公开路由，不经过 Core 的项目列表重定向。
- `account.id`、只读的 `account.permissions`：本次会话身份与权限。产品应桥接自己的账号上下文并按权限显示写入操作，服务端仍负责授权。
- `mascot`：Core 管理的首页角色节点。每个定制首页放置一次，在自身作用域内安排 `.home-hero-pet` 的位置与尺寸；图片、动画、品牌资源路径、减少动态效果与失败回退继续由 Core 管理。

未传入 `home` 时沿用应用选择的默认首页。首页布局、品牌拼贴与项目查询归产品仓库；Core 不导入产品私有业务组件。该扩展不改变 HTTP 契约。公共声明由 `pnpm test:consumer` 的首页消费者示例检查。

可选的 `WorkshopHomeFrame` 提供标题、工具链接、文案、操作区、插画与角色叠放，以及任意最近内容插槽。它只负责展示；产品仍可完全自定义首页，不要求采用此布局。`className` 可调整本工坊的构图，例如录音标注使用分行列表，演示将角色安放在画架台面上。

## 嵌入产品登录入口

`fpl_core.desktop.install_routes` 在产品边界内安装 `/__desktop/login`，以 `application_id` 选择产品品牌和主题插画。HTML/CSS/JS 与六张透明 WebP 随公开 Python 包打包，登录时不要求 React 构建或外部站点在线。`/__desktop/login-art/{filename}` 只读取已登记的六张公开插画，文件名白名单阻止读取其他包内文件；页面按文件内容摘要更新缓存 URL。

产品原 `/v1/app/login` 签发短期登录 state cookie。`POST /v1/app/password-session` 接收 `{username,password,state}`；桌面实例另支持 `POST /v1/app/local-session`，仅接收 `{state}`，恢复原本机所有者产品会话，返回 `{signed_in:true}`。本地入口要求安装时提供 launch_secret、产品为 loopback 桌面实例、Host／Origin 验证及有效登录 state；非桌面实例返回 404。成功均设置产品 session／CSRF cookie，并删除 login-state cookie。

本地进入与一次性桌面启动签发的产品会话固定有效期为 30 天，session／CSRF cookie 同步设置 `Max-Age=2592000`；退出或撤销仍立即生效。密码登录保持原 24 小时有效期。期限从签发时计算，不自动续期；旧会话需重新登录后取得新期限。

调用方 middleware 只对明确的 password-session／local-session 路由豁免既有 session 与 CSRF 验证，继续验证 Host、Origin 和跨站请求；提供方验证登录 state。`/__desktop/session` 的一次性启动密钥要求不变；普通 `/v1/core/session/local` 仍不可经产品代理调用。浏览器 state 过期后通过产品原 login 入口重取，提示用户再次点击。

## 标准模型与智能体

模型和智能体协议、SDK、参数扩展、回执续接及退役迁移见 [标准模型与智能体接入](standard-model-protocols.md)。远程智能体新增 `waiting_input` / `waiting_auth` 状态及 `task.input` 续接端口。
