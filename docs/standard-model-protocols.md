# 标准模型与智能体接入

Core 使用工坊自己的账号、授权、任务和资源存储。配置服务地址、凭据及模型 ID 即可接入兼容服务；本机回环 HTTP 和远程 HTTPS 使用相同调用端口。独立网关不构成 Core 启动前提。

## 接入契约

| 用途 | 配置协议 | SDK / 上游接口 |
| --- | --- | --- |
| 文本、图片/音频/视频/文件理解、函数调用 | `openai`，兼容别名 `deepseek` | 官方 `openai-go/v4`，`chat/completions` |
| Responses 文本、图像/文件输入、函数调用 | `openai_responses` | 官方 `openai-go/v4`，`responses` |
| 图片生成、图片编辑 | `openai` / `openai_responses` | 官方 SDK，`images/generations` / `images/edits` |
| 音频识别、语音合成 | 同上 | 官方 SDK，`audio/transcriptions` / `audio/speech` |
| 音频生成 | 同上 | 官方 SDK，Chat Completions `modalities` + `audio`，结果转为 Core 资源 |
| 视频生成 | 同上 | LiteLLM 兼容 `videos` 提交、`videos/{id}` 查询、`videos/{id}/content` 下载 |
| 本机智能体 | 本机 ACP 可执行入口 | 官方 `agent-client-protocol` Python SDK，stdio ACP v1 |
| 远程智能体 | `a2a` | 官方 `a2a-go/v2`，Agent Card、JSON-RPC / REST、SSE |
| 工具和工作流 | 现有 MCP 集成 | 保留现有官方 MCP SDK 和工坊工具授权 |

视频提交统一使用 multipart/form-data（没有参考图时也一样）。视频使用 OpenAI SDK 的公开 `Post/Get/WithRequestBody` 扩展，未依赖已从 SDK v4 移除的 VideosService。接入地址必须包含服务自己的 API 根路径，例如 `http://localhost:4000/v1`；不会按厂商品牌偷偷切换协议。

协议兼容并不代表每个模型都支持表内全部能力。管理员应按部署实际能力声明模型用途。视频输入使用 LiteLLM 的 Chat `video_url` 扩展，Responses 音频输入不自动转换；不受支持的布局明确报错。生成/转写使用 `prompt`、`resource_ids`，会话使用 `messages.parts`。图片编辑接受有序的多图 `image[]`。Core 对已收录的 World Line 视频工作流使用 `duration` 传递时长，首尾帧作为同一组 `image[]` 文件依次发送。U06 和 U17 要求明确填写 4–15 的整数秒数。通用 LiteLLM 视频模型沿用 `seconds` 和首帧 `input_reference`。参数扩展放入 `parameters`，不能覆盖凭据、目标地址、模型和受控输入。

目前限制：会话素材总计 20 MiB；视频参考图单个受总输入限制；图片/音视频返回体最多 128 MiB。原始 PCM 使用 `audio/pcm`；其他常用媒体会核对声明类型和文件头。资源还会经过现有长度、SHA-256、账号及应用归属校验。上游文件 URL 使用现有公共下载策略，不转发模型凭据；需要认证或只能从私网读取的 A2A 文件应返回内联文件。

## 公共调用

Go 调用方使用 `client.Submit`、`Task`、`TaskEvents`、`ReconcileTask`、`ContinueAgent`。HTTP 对应 `/v1/tasks`、`/v1/tasks/{id}`、`/events`、`/reconcile`、`/input`；应用 RPC 对应 `task.submit/get/events/reconcile/input`。上传使用现有资源 API。`messages.parts` 支持 text/image/audio/video/file/tool_call/tool_result/data，媒体引用 Core `resource_id`，不接受本机绝对路径。

嵌入式 Go 工坊浏览器使用本应用的 `/v1/core/tasks` 与 `/v1/core/resources` 入口。Host 从当前应用会话确定账号和应用范围，再调用同进程公开 SDK；浏览器不能指定其他应用或注入工具。列表在应用范围内截取历史，上传与下载按分段校验媒体回执，事件与 SSE 沿原任务读取。撤销会话后停止返回任务与媒体内容。

显式历史 Python 兼容入口仍保留自己的执行实现，不是 Go SDK 的回退。其 `/reconcile` 仅允许核对已有远程回执；缺少回执不会重启本地任务。智能体 `/input` 明确返回 `standard_agent_runtime_required`，完整 ACP/A2A 能力需采用内嵌 Go Core 的工坊入口。契约生成同步输出 `contracts/http/openapi.json` 与前端 OpenAPI，再刷新采用的 Python SDK 类型，避免两份契约漂移。

```go
request := protocol.Execution{
    RequestID: "caller-owned-operation-id", Capability: "vision",
    ConnectionID: "configured-service", Model: "deployment-model-id",
    Messages: []protocol.Message{{Role: "user", Content: "描述素材",
        Parts: []protocol.ContentPart{{Type: "image", ResourceID: resource.ID}},
    }},
    Parameters: map[string]any{"temperature": 0.3},
}
task, err := sdk.Submit(ctx, session, request)
```

函数调用结果由调用方通过同一标准内容契约继续提交。Core 不把模型返回的函数名称直接当成工具执行授权；MCP 和工坊任务工具继续各自鉴权。Core 看板不接受调用方伪造的账号、应用身份或工具权限。

本机智能体沿用现有助手会话和 Go SDK `Assistant` 端口，测试页也使用该端口。通用 `acp` 配置填写已安装适配器的绝对路径。Codex 使用 `codex-acp`、Claude 使用 `claude-agent-acp`；OpenCode / DSH 使用原生 ACP。不会在使用过程中自动安装适配器。旧 Pi 私有 RPC 已退出主动执行路径；当前社区 Pi ACP 不支持客户端 MCP 工具，连接会明确不可用，可用后通过通用 ACP 配置替换。模型及选项来自 ACP 会话协商，不添加新模型白名单。

本机执行仍使用原有临时工作区、专用凭据快照、工具中继和进程沙箱。ACP 不授予直接读取个人目录、持久项目写入或任意客户端回调的权限。连接签名包含 `acp-v1`，旧私有协议签名不能作为新会话的续接凭证。原有 Codex 图片保存端口可接收 ACP 内联 image 内容块；适配器只返回其他内容形式时不会猜测个人文件路径。

## 状态、续接与恢复

SDK 自动重试关闭。相同应用、会话、`request_id` 和输入只返回原任务回执。上游错误、断流、凭据撤销和响应丢失保留未知状态，不自动重新生成。

A2A 保存原 Task ID、Context ID、消息 ID 和冻结的 Agent Card。`waiting_input` / `waiting_auth` 不当成生成失败。`ContinueAgent` 的 `request_id` 单独持久化回执；相同标识不重发，输入改变返回冲突。恢复先查询原任务，可重新订阅原任务，不能重新 SendMessage 创建替代任务。SSE artifact 分块保存在私有暂存区，最终文件来自确认完成的完整快照。Card 不能把已配置凭据转发到其他 origin；支持 Bearer 和单一 header API Key，交互式 OAuth / mTLS 等组合明确返回不支持。

取消先停止本地等待。当前账号显式取消 A2A 原任务时，持久化单次取消 intent，再通过官方 SDK 向冻结的原 Task ID 发送一次 CancelTask；仅远端返回 canceled 才确认取消。响应丢失不重发，随后显式 GetTask 核对，可取得晚完成状态及文件。内部停服与权限撤销只停止本地等待。导出按应用保全续发和取消回执，不包含其他应用的任务回执。媒体按 task/slot 生成固定落盘身份，多张图片必须全部确认才能恢复为完整结果。

## 撤下的接入与迁出

原生 Anthropic、火山图片/视频、AutoDL、ZEALMAN 等不兼容主动提交，以及内置 Qwen / Zonos TTS、RelayVSR / FFmpeg 模型路由不再执行。旧图像/视频只读查询和结果交付仍保留。通用 FFmpeg 媒体工具、普通 SSE、WebSocket 和 stdio 继续使用。

退役在队列恢复前拦截，旧目录仍可解码。原配置按原始字节保存在账号私有快照，凭据保留加密存储；历史请求、原回执、已收到的文件、权重、缓存和引擎目录不删除、不卸载、不修复、不加载。Python 旧服务也在恢复前执行退役投影，关闭时保留退役任务暂存。实时通话路由和专用 SDK 会话入口已移除。

本地模型部署和非兼容 API / 工作流后续由独立项目转换成上述协议，再按普通服务地址接回 Core。本次未创建、安装或部署那个项目，也未改动正式工坊或真实模型配置。

## 验证范围

实现通过隔离的协议服务、官方 SDK stdio 对端及真实 Core 账号/任务/资源存储验证；未调用真实付费模型。实际测试命令和当前结果见 [构建验收](../.agent-workbench/requirements/进行中/core-standard-protocol.md)。

## Python 智能体 SDK

`future_props_lab.Client` / `AsyncClient` 提供 `tasks.submit/get/cancel/reconcile/continue_agent`，使用同一份 Execution、ContentPart、AgentInput 与 TaskOut。`pnpm contracts:generate` 同步刷新所采用 SDK 的 Core 协议 DTO；其余工坊历史 DTO 保留。退役的 realtime 与 local-model attach 不再作为 SDK 活动方法导出。
