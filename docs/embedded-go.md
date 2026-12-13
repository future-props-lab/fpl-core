# Go 工坊嵌入式 Core

六工坊统一使用一个业务后端。公共实现位于
`github.com/future-props-lab/fpl-core/packages/go/embedded`，接入宿主为公开 `apphost`。
库在工坊进程内打开自己的账号、模型、资源与任务记录；不会启动 Core 子进程或监听
Core 端口。SDK 使用进程内传输复用提供方的鉴权和数据契约，供应商适配保持同一实现。

```go
import (
    "github.com/future-props-lab/fpl-core/packages/go/apphost"
    "github.com/future-props-lab/fpl-core/packages/go/embedded"
)

definition := apphost.Definition{
    ApplicationID: "dsh-visual-workshop",
    DisplayName: "视觉创作工坊",
    HomePath: "/apps/visual-workshop",
    Port: 9361,
    Editors: true,
    Embedded: embedded.Provider{},
    Initialize: initializeBusiness,
    Open: openBusiness,
}
// apphost.Run(ctx, os.Args[1:], definition)
```

`init --data-root <新目录> [--port <应用端口>]` 在应用根的 `core/` 明确初始化本机工作空间，不需要配对文件。
`serve/start` 根据该根的 `embedded_core` 归属记录装配；`Runtime.Core` 仍是公开 SDK，
业务仓库无需导入提供方私有实现。嵌入模式默认装配“本地进入”。`DisplayName/HomePath` 用于应用本地进入，成功后直接到本应用首页。

普通 `Open` 不创建缺失库、不升级、不收养来源身份或恢复付费提交。已有外部 Core 根拒绝普通启动；必须经过显式停止、保全与迁入，不能调用 `init` 覆盖。独立 Core 常规服务入口已移除。

`client.NewInProcess` 使用流式管道和回压，不创建回环连接；响应关闭会取消该次请求。
错误和断连不自动重试。每个工坊关闭自己的库，不停止其他工坊。

公共包与 apphost 已编译；独立库的本地进入、会话归属、配置隔离、重启保持和一个退出
不影响另一个的定向竞态通过。正常应用启动入口、页面及真实来源迁入验收另行补记。

视觉正常 CLI 和浏览器的隔离新根验收已通过
`2026-12-06T05-43-52-334Z-88e0bd70`：本地进入直接到应用首页、UI 创建项目、配置交换、
单后端同根重启与保持；该进程只监听自己的应用端口。未知模型流的定向竞态验证了重启
和同请求重提不再次执行。该轮截图仍待人工审阅，原账号历史交接随后完成，见[增量历史验收](../.agent-workbench/verification/public-history-acceptance-2026-12-06.md)。

模型交换格式由公开模块 `modelconfig` 提供：`format="fpl-model-config"`、`version=1`、
`credentials_included=false`，包含 `suppliers/providers/default_model_ids`。文件最大 2 MiB，
拒绝未知字段、重复成员、带凭据或查询参数的供应商地址；不导出 Key、凭据引用、机器
路径、未知私有扩展或本机管理模型。配置的协议与能力沿用 Core 的统一模型校验。

SDK：`ExportModelConfig(ctx, session)` 和
`ImportModelConfig(ctx, session, modelconfig.ImportRequest{Expected: &revision, Mode: "merge", Document: bundle})`。
导入必须选 `merge` 或 `replace`，以目标目录修订号执行一次事务；所有导入 ID 重映射，
不因同名或相同 ID 沿用目标的旧 Key。返回 `mapping` 和目标 `catalog`；目标仍独立保存。
普通文件仅标记 `requires_credentials`，接收方显式填写自己的 Key。

应用 HTTP 入口为 `GET /v1/core/model-config/export`、
`POST /v1/core/model-config/imports`。原账号会话和 CSRF 仍由 apphost 验证，内部 SDK 调用
在工坊进程中完成。没有实时同步、共享钥匙串或外部执行副作用。


## 装配与关闭工坊

六个应用的 `Definition.Open` 都调用 `apphost/workshop.Open`，传入应用自己的 `schema.Open` 和业务装配函数。宿主按业务、素材、渲染的顺序打开已有库。业务库使用应用独占的单个 SQLite 连接，先配置内存临时表，再恢复待交付记录。思绪和演示在交付已提交的归档时也会准备当前连接，沿用原有操作编号。连接更换后不会借此复活上次会话已失效的结果。

业务装配函数通过 `Services.OnClose` 登记拥有的额外资源，通过 `AddWorkers` 登记后台任务。引用恢复在取得应用独占锁后执行，`retention.Source.RecoverBeforeServing` 先处理前一进程的准备项，再补交待定结果。业务恢复顺序、编辑器保存检查和各工坊使用的引擎由调用方决定。

- 装配失败或上下文在装配完成前取消时，已登记的后台任务不会启动。已取得的资源按相反顺序释放，保留装配与释放错误。
- 服务正常关闭时先执行工坊提供的 `Drain`。排空失败会返回错误并保留仍在使用的资源。调用方仍持有关闭函数时可重试。排空成功后取消任务，依次执行清理并等待相应任务组退出，最后关闭底层数据库。
- 视觉、剪辑、演示与思绪使用 `workshop.OpenLibrary`，传入固定的应用原件绑定和各自的引用策略。普通素材库无需迁入缓存。有迁入记录时只使用预先创建的私有缓存，每次读取重新取得当前用户。视觉继续使用原有的回执命名空间和时间格式。

### 迁移关停检查

将 `apphost.LedgerCheck` 和 `apphost.LifecycleBlockers` 的调用迁到 `apphost/stopcheck` 的 `Ledger` 和 `Ledgers`。工坊继续声明自己拥有的连接、表、列和终态。`WithReferences` 先补交引用，`WithDispatch` 还会先检查调度任务。查询错误会中止检查，空状态按 `unknown` 阻止关停。应用自有的历史记录和额外恢复规则保留在对应仓库。

### 打开本机项目文件夹

视觉与剪辑使用 `projecthttp.OpenLocalFolder`，Galgame 通过 `projecthttp.OpenFolder` 提供自己的系统打开函数。工坊根据登录账号和项目编号解析实际目录。公共流程只接受本机浏览器会话，复核授权后再检查私有目录和文件身份。目录被替换时返回 409。检查和系统实际打开是两个步骤，文件系统仍可能在其间变化。

## 核对单行写入

`packages/go/toolkit/sqlite.RequireOne(result, err, mismatch)` 用于必须新增、修改或删除一行的语句。执行失败或驱动无法读取影响行数时，原样返回错误。没有结果或行数偏离预期时，调用方提供的错误决定如何向用户说明原因。允许忽略重复、允许零行、按批次数量核对的语句单独处理。

工坊负责定义版本冲突和回执不完整的处理方式。在事务中返回错误可阻止部分写入提交。这个检查只覆盖单条语句，事务提交结果不明时仍要查询原请求的回执。Galgame 原件接收端用它核对暂存登记、原件、批次回执及暂存状态变更。独占启动时，如果暂存记录无法推进，会返回错误并保留待查状态。

## 已发布原账号的单进程交接

`apphost.Definition` 在装配 `embedded.Provider{}` 后提供同目录交接命令：

```sh
fpl-thought stop --data-root /absolute/application
fpl-thought migrate-embedded --data-root /absolute/application --source-core-root /absolute/published-core --port 9363
fpl-thought start --data-root /absolute/application --port 9363 --web-root /absolute/web --desktop-entry
```

六个工坊使用各自的二进制和端口。`migrate-embedded` 需要原应用正常停止、保存屏障完成：`ready`、有效停止操作、无阻塞，所有保留会话均已对同一操作确认保存且无错误；完整停止快照随交接记录保留，未知、失联、错误操作或保存错误均拒绝迁入；不停止共享 Core。库入口为 `Provider.ImportPublished` / `VerifyPublished` 与 `Definition.MigrateEmbedded`，原来源必须已通过 `CapturePublishedSource` 的原安装、本机账号、冻结发布证明及全部组件核对。现有业务库、当前新内容、应用会话密钥和历史暂存文件保留在原目录；只在其 `core/` 新建独立能力组件。

原账号保留 ID、密码摘要、资料与角色，建立独立的本机安装绑定。模型与集成凭据换入本应用密钥域；旧密钥只在私有审计胶囊中由新密钥封存，普通模型配置导出仍不含凭据。原公共任务保留编号、状态、事件与私有原始计划，仅作 observation，不进入外部调用恢复队列。Skills 当前记录、版本文件、私有凭据和原迁入证据一并保全；当前配置与初始证据分开，启用后可以独立编辑。

原件逐件通过现有本机安装的公开会话和 `SourceOriginal` / `CopySourceOriginal` SDK 复制。完整摘要、格式及原发布范围均核对后，才封存独立索引；运行时仍核验当前账号、应用和完整字节，不读取共享保管库数据库，不伪造投影。账号组件封存并验证成功后，Host 先持久化 `.embedded-source-switch.json`，再更新五份绑定元数据。中断状态阻止正常启动，重复命令检查精确旧／新字节并恢复；第三方冲突不覆盖。

原来源尚未发布的公共历史（例如旧助手与 Code Agent 历史）保持明确的 `source_scope_pending` 边界，不使用空历史表示迁入完成。该边界不影响工坊已经发布的项目、原件、模型和集成范围。缺失必需组件、变更中的来源、错误目标或未知结果都拒绝发布。普通启动不执行交接或初始化替代账号。

## 为既有嵌入账号增量迁入助手与代码代理历史

已完成 `migrate-embedded` 的原目录使用独立的显式命令补齐公共历史，不能重新初始化或覆盖原交接：

```sh
fpl-thought stop --data-root /absolute/application
fpl-thought migrate-history --data-root /absolute/application --source-core-root /absolute/published-core --port 9363
fpl-thought start --data-root /absolute/application --port 9363 --web-root /absolute/web --desktop-entry
```

四个工坊均使用自己的二进制、端口、完整媒体环境和正常保存停止协议。公开库入口是
`Definition.MigratePublicHistory` 与 `EmbeddedHistoryProvider.MigrateHistory`。来源仅做只读捕获，
不取得共享 Core 的独占锁，也不启停来源。冻结原库经完整发布树校验后复制到私有只读 SQLite
暂存进行读取；原封存数据库不会被 SQLite 打开、修复或创建 WAL/SHM。

原账号 Amadeus 的助手及代码代理对话、消息、运行、工具动作、事件、导入回执与附件按原类型
迁入。原始行、私有运行计划及未确认结果另存于私有计划；运行状态不改写，旧执行租约和动作
结果日志不放入活动恢复扫描器。旧会话以 `observation_only=true` 公开，写入、继续运行、批准
动作及覆盖附件均拒绝；用户可以显式新建独立对话。`GET /v1/amadeus/source-history` 返回已迁入
行数、文件数及未知任务数。模型调试服务的私有测试对话不冒充 Amadeus 会话。

代码代理原运行配置与登录 profile 只保存在独立私有证据目录，状态为
`preserved_not_activated`；不覆盖工坊当前的独立代理配置，不自动恢复旧登录或启动代理。

导入只追加缺失历史，保留目标已有新对话、项目、模型与集成配置；来源变化、同 ID 冲突、
文件变化或无保存证明均拒绝。同一计划可重试，SQL 与文件逐项验证完成后才封存账号密钥域
内的 `published-public-history.json` 激活证明。未取得完整证明的旧根仍返回
`source_scope_pending`；普通 `Open` 不迁入、不增加旧库最低 schema 要求。正常重开验证迁入
行、全部历史附件与封存证明，不依赖原 Core 继续在线；证明变化时历史入口立即拒绝访问。
