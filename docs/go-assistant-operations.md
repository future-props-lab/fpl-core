# Go 助手业务读取

助手的操作事实由各业务提供方声明。Core `apphost.InstallAssistantOperations` 只负责公共目录投影、有限参数校验、当前会话复核和有界响应；不保存应用项目规则，也不访问应用私有数据库。

四应用分别在 `internal/httpapi/assistant_operations.go` 声明已落地的只读操作：

| 提供方 | 当前声明 |
| --- | --- |
| 视觉 | 项目列表、项目详情、画布 |
| 剪辑 | 项目列表、项目详情、时间线、素材列表 |
| 演示 | 文稿列表/详情、模板列表/详情、示例列表/详情 |
| 思绪 | 知识库列表/详情、目录、笔记列表/详情 |

公开 ID 保留原 automation manifest 的 `visual.*`、`video.*`、`presentation.*`、`thought.*`，路径参数继续使用 `project_id`、`note_id` 等原公开名。提供方启动时核对对应 GET 路由确已登记，避免目录与实际能力脱节；没有实现的业务不登记为空成功。

- `GET /v1/amadeus/operations?resource=...` 返回原目录字段：id、resource、method、path、summary、parameters、request_schema。当前条目全为 GET，无请求正文。
- `POST /v1/amadeus/operations/read` 接受 `{operation, arguments}`。arguments 仅含 path_params、query、body；GET 的 body 只能省略或为 null。参数只可填充登记的路径与查询字段，不能指定方法、网络地址、头、身份或账号。

公共适配器在进程内调用已登记的本提供方 GET 处理器，保留原 Principal、账号映射、私有读取作用域和业务规则；不复制查询，也不通过任意 URL 转发。调用前后重新核验原浏览器会话与授权，结果超过 1 MiB 拒绝；二进制响应未登记。业务返回的问题响应保留原状态与公开错误码。插件 Bearer 和普通内部 peer 不能借此提升成浏览器权限。

未知操作、写操作、其他提供方操作、路径穿越和未声明参数明确失败。每个提供方只执行自己的读取；跨应用仍需以下受限授权，不能把读取端口当作整个助手执行系统已完成。

验证包括参数/权限/错误格式/结果限额/晚撤销回归，以及五个实际 Go 二进制的安装与四应用读取联动：共 36 项，含读取真实持久化演示文稿，0 模型，所有测试服务正常停止。原始报告为联合工作区 `.local/go-native-acceptance/native-setup-report.json`，working-tree 构建 SHA 已记录；另由前端负责聊天使用已提交 HEAD 复测页面。

## Core 自有助手的受限读取

专用 `assistant.operation.read` 只允许 Core 查询提供方实际目录和提交 `{operation,arguments}` 到有限读取端口。授权绑定原浏览器会话摘要、原受众、当前账号/角色、目标提供方、精确方法/内部路径和正文 SHA；不携带原 Cookie、Core 用户 token 或自选头。插件/管理密钥不能签发它，不能派生通用交接授权，也不能指定业务 URL。接收端验证完整正文后，仍进入同一登记 GET 及 owner 映射。

公共与专用入口共用读取函数；结构 Schema 由提供方实际声明的 path_params、query 与必填项生成，GET body 只允许 null，不继续发布空 Schema。Core 只取得目录/结果，并在返回前重查原授权；提供方离线、能力缺失、非 JSON 或错误契约均明确失败，不用空目录代替业务能力。

专项回归使用真实 Core Issuer、真实应用壳与回环 HTTP、合成业务处理器，验证当前 owner、中文参数、未声明参数拒绝、原浏览器/目标授权/正文绑定、不可派生、插件拒绝及读取中撤销。此证据是受限通道联动，未调用模型；完整助手工具装配与四应用模型工作流继续单列。
