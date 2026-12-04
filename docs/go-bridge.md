# Go DSH 桥接

独立应用的 `plugin.json` 是本应用令牌；Core 连接插件使用另一类账号配对凭据。两者和管理密钥不互换。桥连接不拥有 Core 或工坊服务的生命周期。

## 配对和撤销

Core 登录后，带 `core_session` Cookie、准确 Origin 和 `X-Core-CSRF` 调用 `POST /v1/bridges`，请求 `{"name":"本机 DSH"}`。返回 `{id,name,token}`；明文仅在签发时返回，数据库只存 SHA-256。签发在同一身份事务中复核原会话仍有效。

`GET /v1/bridges` 只列当前账号的连接及在线状态，不含 token 或摘要。`DELETE /v1/bridges/{id}` 同样要求浏览器 CSRF，撤销当前账号凭据并断开其在线连接。普通浏览器退出不影响独立配对凭据。每次 socket 消息与 RPC 执行均重新核对账号状态、凭据和绑定授权。

新增身份迁移 `identity-bridges-v8`；既有 Go 数据须显式 CLI `upgrade`，普通启动不能自动迁移或建立替代空库。旧 Python `bridges.enc` 的正式迁入还需在完整迁移阶段显式实现与验证，本接口不会自动扫描或导入旧凭据。导入的应用绑定必须保存在凭据自身，不能因删除关联应用而变成无限制连接。

## 连接与范围

连接 `ws://127.0.0.1:<Core端口>/v1/bridge`，提供 `Authorization: Bearer <桥token>`，使用 JSON-RPC 2.0。拒绝 Cookie、错误 Origin/Host、跨站请求、浏览器会话 token 和同一桥的第二条在线连接。

`hello {protocol:1}` 返回实际支持的 feature。当前包含账号身份、应用目录、应用模型选项和转写参数；不宣告集成传输、文章同步和生成目录。协议版本不匹配明确拒绝。

已支持：

- `applications.sync`、`application.register/unregister`：连接内登记工具和入口，独立账号目录使用 CAS 保存；只更新本连接条目。应用入口限本机 HTTP(S)，登记不授予文件系统权限。
- `models.publish`、`capabilities`：读取账号已配置模型和当前账号在线宿主的模型目录；移除供应商密钥、基础地址与凭据引用。宿主模型执行仍须接入执行适配器，目录出现不等于执行验收通过。
- `model.options`、`model.transcription-parameters`、`task.find/submit/get/events/cancel`、`application.lifecycle`：复用 Go 公共业务实现；不支持的执行类型在入队前明确失败。
- `resource.put/read/chunk/find`、`resource.upload.begin/append/status/finish/abort`：使用账号自身资源和上传回执，桥范围为 `b-<bridgeID>-<原应用ID>`。读取仅限同桥或 Core 公共资源，续传先核对原上传范围。

提交和查找要求先登记应用，提交工具取自连接登记而非请求自报。任务、资源和上传不可跨其他桥或账号；桥不开放模型目录管理、账号管理或任意 RPC 代理。插件断连不取消已提交的持久任务；显式撤销后，执行器再次检查授权，不能用已撤销身份启动工作。

传输上限 32 MiB，每连接最多 64 个同时请求；`$/cancelRequest` 只取消对应请求上下文。宿主回调传输提供独立请求编号、最长一小时上限、`host.cancel` 和断连错误，不自动重试未知结果。宿主执行与工具回调的完整业务接入仍须单独验证，不能以传输单测代替。

## 验证

`go test -race ./...` 覆盖真实 HTTP/WebSocket 配对、原会话撤销后拒绝签发、协议版本、应用登记、模型目录、资源与续传、跨账号/桥限制、撤销断开、重复连接、请求取消和宿主回调传输。另需在实际 DSH 宿主使用正式构建包做连接验收；合成回环测试不等于正式服务安装或完整功能迁移。
