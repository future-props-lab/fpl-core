# 独立应用公共壳 Go 接口验证

本次补齐独立应用公共首页使用的身份与模型目录接口，不代表旧 Core 全部页面或设置接口迁移完成。

`apphost` 提供 `/v1/core/identity/me`、`/v1/automation/runtime` 与 `/v1/core/automation/runtime`。身份来自应用 audience 会话的 Core 核验，返回 canonical account 与公开权限；业务 owner 别名和会话凭据不返回浏览器。运行能力沿用旧网关的 `local_browser` 合同，不作为模型或自动化引擎就绪声明。

模型目录、分类、供应商、提供方、模型及默认模型配置通过公开 `client` SDK 和 Core 应用 RPC 接入。应用不读取 Core 私库；目标账号由原应用会话确定。浏览器写入仍要求本应用 CSRF，Core 校验应用凭据、会话 audience、账号与应用授权；固定接口映射与严格嵌套字段校验不允许请求指定 owner 或任意配置键。目录版本冲突与凭据脱敏复用 Core 原实现。

验证：`apphost`、`internal/httpapi`、`internal/catalog` 与 `client` 的 Go race 测试通过。新增检查覆盖匿名拒绝、CSRF、Core audience 误用、跨账号目录隔离、撤销、嵌套越权字段、CAS 和密钥脱敏。隔离的真实 Go Core/演示进程完成 68 项流程，其中新增 7 项公共壳身份、运行能力、模型目录及配置检查；不调用模型，正常停机。维护脚本和清单在工作区忽略目录 `.local/go-native-acceptance/`，使用生成数据，不读取冻结来源。

真实浏览器页面与完整旧接口验收由组合验证继续推进。已运行旧二进制必须重建并重启隔离服务，才能取得新接口。
