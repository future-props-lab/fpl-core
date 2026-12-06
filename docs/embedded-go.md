# Go 工坊嵌入式 Core

新工坊工作空间的默认方向是一个业务后端。公共实现位于
`github.com/future-props-lab/fpl-core/embedded`，接入宿主为公开 `apphost`。
库在工坊进程内打开自己的账号、模型、资源与任务记录；不会启动 Core 子进程或监听
Core 端口。SDK 使用进程内传输复用提供方的鉴权和数据契约，供应商适配保持同一实现。

```go
import (
    "github.com/future-props-lab/fpl-core/apphost"
    "github.com/future-props-lab/fpl-core/embedded"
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
业务仓库无需导入提供方私有实现。嵌入模式默认装配“本地进入”。`DisplayName/HomePath`
也用于历史兼容模式，成功进入后直接到本应用首页，不固定跳到 `/`。

普通 `Open` 不创建缺失库、不升级、不收养来源身份或恢复付费提交。已有外部 Core 根
暂按原归属记录运行；切换原工作空间必须经过显式保全与迁入，不能调用 `init` 覆盖。
共享 Core 仍是历史兼容入口，不应由新工坊的普通启动器拉起。

`client.NewInProcess` 使用流式管道和回压，不创建回环连接；响应关闭会取消该次请求。
错误和断连不自动重试。每个工坊关闭自己的库，不停止其他工坊或共享兼容实例。

公共包与 apphost 已编译；独立库的本地进入、会话归属、配置隔离、重启保持和一个退出
不影响另一个的定向竞态通过。正常应用启动入口、页面及真实来源迁入验收另行补记。

视觉正常 CLI 和浏览器的隔离新根验收已通过
`2026-12-06T05-43-52-334Z-88e0bd70`：本地进入直接到应用首页、UI 创建项目、配置交换、
单后端同根重启与保持；该进程只监听自己的应用端口。未知模型流的定向竞态验证了重启
和同请求重提不再次执行。截图仍待人工审阅；原账号历史交接尚未完成，当前真实根保留。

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


## 已发布原账号的单进程交接

`apphost.Definition` 在装配 `embedded.Provider{}` 后提供同目录交接命令：

```sh
fpl-thought stop --data-root /absolute/application
fpl-thought migrate-embedded --data-root /absolute/application --source-core-root /absolute/published-core --port 9363
fpl-thought start --data-root /absolute/application --port 9363 --web-root /absolute/web --desktop-entry
```

三个工坊使用各自的二进制和端口。`migrate-embedded` 需要原应用正常停止、保存屏障完成：`ready`、有效停止操作、无阻塞，所有保留会话均已对同一操作确认保存且无错误；完整停止快照随交接记录保留，未知、失联、错误操作或保存错误均拒绝迁入；不停止共享 Core。库入口为 `Provider.ImportPublished` / `VerifyPublished` 与 `Definition.MigrateEmbedded`，原来源必须已通过 `CapturePublishedSource` 的原安装、本机账号、冻结发布证明及全部组件核对。现有业务库、当前新内容、应用会话密钥和历史暂存文件保留在原目录；只在其 `core/` 新建独立能力组件。

原账号保留 ID、密码摘要、资料与角色，建立独立的本机安装绑定。模型与集成凭据换入本应用密钥域；旧密钥只在私有审计胶囊中由新密钥封存，普通模型配置导出仍不含凭据。原公共任务保留编号、状态、事件与私有原始计划，仅作 observation，不进入外部调用恢复队列。Skills 当前记录、版本文件、私有凭据和原迁入证据一并保全；当前配置与初始证据分开，启用后可以独立编辑。

原件逐件通过现有本机安装的公开会话和 `SourceOriginal` / `CopySourceOriginal` SDK 复制。完整摘要、格式及原发布范围均核对后，才封存独立索引；运行时仍核验当前账号、应用和完整字节，不读取共享保管库数据库，不伪造投影。账号组件封存并验证成功后，Host 先持久化 `.embedded-source-switch.json`，再更新五份绑定元数据。中断状态阻止正常启动，重复命令检查精确旧／新字节并恢复；第三方冲突不覆盖。

原来源尚未发布的公共历史（例如旧助手与 Code Agent 历史）保持明确的 `source_scope_pending` 边界，不使用空历史表示迁入完成。该边界不影响工坊已经发布的项目、原件、模型和集成范围。缺失必需组件、变更中的来源、错误目标或未知结果都拒绝发布。普通启动不执行交接或初始化替代账号。
