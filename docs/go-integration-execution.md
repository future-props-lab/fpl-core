# 原生集成执行边界

目前完成请求/传输、账号绑定快照、任务领取、检查历史 CAS、受控后台 manager、公开 validate/call 和集成专用任务 SDK/HTTP。Core 生命周期由提供方装配；组件与真实 HTTP 测试不代替四应用执行页面及新原生载荷验收。

## 分层与事实归属

| 组件 | 职责与限制 |
| --- | --- |
| integrations.ExecutionRepository / storage | 只读当前账号配置、原始模板/Schema、加密凭据和修订；网络、解密、进程不在 SQL 事务内运行。ExecutionSnapshot 不能序列化。 |
| toolapi / mcpclient | 可替换的有限调用端口，返回真实确认/不明/部分观察；不持有账号、审批或任务权。HTTP 连接和凭据遮蔽各维护一份。 |
| taskstore.OwnedIntegration | 本次新准入的私有句柄；同请求只一次领取/issue，绑定原请求、连接、凭据标识和私有 nonce。不能用任务 ID 或 marker 重建。 |
| integrations.ValidationRepository / storage | 按冻结修订写状态、MCP 工具与检查历史；失败保留原工具，成功的空目录才清空。原 schema/迁移账本不变；已确认 check 幂等，晚到旧事实不回滚较新状态。 |
| integrationrun.Manager | 组合当前浏览器/grant/修订授权、准备、单次调用、历史写入与结算；拥有取消/回收 ctx，浏览器断连不取消已提交工作。Close 先取消准备，再等准入与执行器回收；提供方父门不能持锁等待子 manager。 |

任务保持 ApplicationID=core、Core 账号全局归属。独立应用关闭不取消共享 Core 工作。应用访问将使用集成专用有限端口，不放宽通用 task.get/events/cancel；普通账号原浏览器权限保留，应用/桥凭据不能当作用户授权。

## 私有领取账本

复用原 Core configs 表保留命名空间 `.go-integration-attempt-v1:<task UUID>`，原 SQL schema 不变，正常 Open 不创建记录。没有公开的任意 config-key RPC。未知版本/结构不接管、不重写。

| 阶段 | 持久事实 |
| --- | --- |
| prepared | 新 task 与领取凭据/状态事件同事务，只有 created=true 才返回 live handle；已有/导入记录只返回原事实。 |
| issued | 私有阶段与 running→processing 同事务，第二次 issue 拒绝；调用前必须再组合 Check、当前用户和配置检查。 |
| observed | 脱敏回执先保存，禁止继续 I/O；冲突回执拒绝。实际结果不因浏览器撤销或取消而消失。 |
| unissued | 显式核对本服务 prepared 且未 issued 的精确私有账本，先同事务栅栏禁止 Issue，再交付未发出的失败回执；与 Observe 文件串行。结算故障可重启后继续，不能把 issued/unknown/import 归入此状态。 |
| settled | 共用 outcome 日志已确认交付，再清私有预览；SQLite 失败仍可通过原私有文件回执保留实际结果。 |
| 结果不明 | 保留 interrupted/cancelled、已有输出和 nil 最终 Outcome，阻止安全停止；不会自动重提或用取消请求证明远端完成。 |

Read-only IntegrationReport 不返回 nonce、不能序列化或产生执行句柄。AcknowledgeIntegration 只在既有 Outcome 明确 completed/failed 时清理私有证据；不能完成未知任务或启动驱动。已取消的请求仍独立保存后到的真实结果。

观察还先保留为原私有任务目录中的 `.integration-observation-v1-<task UUID>.json`（0600），绑定精确请求摘要，不含领取 nonce。SQL 暂时不可用时，完整脱敏观察和部分输出保留为私有观察文件，`Outcome` 仍未确认；显式核对可补安全的部分投影，不取得执行权。未知版本、绑定不符或冲突文件保留并拒绝采用；明确 completed/failed 结算后才清观察文件。不明观察禁止进入共用不可变 outcome 日志，避免锁死后到的真正回执。普通 Open 不扫文件或重新提交。

已确认的远端结果若在本地历史写入失败后遇到配置修改或删除，显式核对交付原任务的失败回执，说明未更新当前历史；不覆盖新配置，也不让已知结果永久保持 unknown。真正未确认的观察仍保留原件、部分输出与停止阻塞。

## 有限公开端口

原 `POST /v1/integrations/tool-apis/{id}/validate`、`mcp/{id}/validate`、两类 `/call` 与 `validation-attempts/{id}/reconcile` 保留来源 DTO/路径。Core 账号浏览器需要 Cookie+精确 Origin+CSRF；应用 SDK 使用服务凭据+同受众原浏览器会话，拒绝插件/unclassified 来源。后台仅保留 digest/账号/受众做当前授权复核；等待结果后、应用返回前再次核验，撤销不抹已收到事实，也不允许向撤销会话返回预览。

集成专用 `GET /v1/integrations/tasks/{id}`、`/{id}/events?after=N` 和 `POST /{id}/cancel` 固定 Core 全局事实；应用经相应 `/v1/applications/{application}/integrations/...` SDK 和自己的 apphost 别名访问，不放宽通用 Task RPC。取消还必须命中当前 manager 的私有 live attempt。SDK 精确解码数字，执行等待有界且不修改共用 HTTP timeout；执行回执允许脱敏展开后的有界大结果，原配置响应限额不变。

## 验证与未覆盖

`go test -race ./internal/taskstore ./internal/execution` 覆盖 8 并发同请求单领取/单 issue、导入 marker 无执行权、未知账本不接管、静默 SQLite IGNORE 不产生假状态/事件、取消部分结果、停止栅栏、重启不恢复执行权和真实关闭 SQLite 后的文件回执恢复。返回 task 的可变参数不能污染私有快照。配置/快照、真实 HTTP JSON/SSE 和 stdio 的相关集成包 race 另通过。

通用 Task JSON 精度与旧 outcome 兼容已由共享任务组件修复；组合回归验证集成任务从准入、issue、观察、结算到同请求重提均保留 `9007199254740993` 和 `1.0`，未复制解析规则。检查历史的真实 SQLite 回归覆盖并发幂等、修订冲突、账号隔离、失败/空发现、较晚恢复、200 条保留、敏感摘要、工具 Schema 精度、SQLite IGNORE 回滚与重启。以上为组件验收，未运行真实模型、用户 CLI 凭据或外部服务。尚不代表公开路由、正式载荷或迁入真实业务数据完成。
