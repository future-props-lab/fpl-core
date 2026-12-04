# Go Code Agent 连接目录

Core Go 进程持有本机部署配置、浏览器身份验证和启用权限。各独立应用通过公开 SDK 读取同一连接目录，不保存另一份 CLI 设置。

## 配置与接口

显式 `init` 创建私有 `agent-runtime/config.json` 和 `agent-runtime/profiles/`；既有 Go 根目录须先离线 `upgrade`。已登记配置缺失、损坏、实例不匹配或升级目录归属不明时失败，不创建默认空配置。首次初始化的五种连接均禁用；原部署的启用状态、兼容路径和专用登录仍须由显式数据迁移保留，此批不执行旧库切换。

公开 HTTP 接口：

- `GET /v1/code-agents?harness_model=...`：读取实际连接状态和模型目录。
- `POST /v1/code-agents/detect`：管理员可探测尚未启用的连接。
- `POST /v1/code-agents/{id}/enable`：管理员重新验证当前浏览器密码后，探测成功才启用。

应用壳同时提供 `/v1/core/code-agents` 前缀。`client.CodeAgents`、`client.EnableCodeAgent` 保留原应用浏览器会话，通过有限的 `code-agents.catalog/detect/enable` RPC 调用；配对插件、应用服务凭据、管理密钥不能冒充浏览器身份。普通账号不获得本机可执行文件路径。探测后重新检查会话、应用授权和当前角色；配置写入使用修订 CAS，旧探测不能覆盖并发修改。

## 隔离适配器

显式设置以下环境变量后启用原生 CLI 探测：

- `FPL_AGENT_ENGINE_PYTHON`：独立 Python 3.13 环境的绝对解释器路径。
- `FPL_AGENT_ENGINE_SCRIPT`：本仓库 `engines/agent/engine.py` 的绝对路径。

使用 `uv sync --locked --project engines/agent` 准备独立环境；这不是对既有 Python 服务环境的替换。适配器缺失时返回五种连接的 `runtime_unavailable` 状态，不伪造可用目录。初次打开页面不会启动尚未启用的个人 CLI。探测复用 Core 维护的版本、登录与模型目录协议；不发送模型生成请求。

适配器只接收已声明的 CLI 设置和私有运行目录，不接收 Core 会话、数据库路径或后端凭据。每次调用有输入、输出和时间上限，子进程环境只保留所需终端、代理和 CLI 配置变量。独立监督进程通过继承管道检测父进程退出，清理自己创建的 CLI 进程组，不根据用户提供的 PID 停进程。

`source-manifest.json` 记录纯协议与 CLI 文件来源及 SHA。`scripts/extract-go-agent-engine.py --source <冻结源码根>` 仅解析或复制源码，不导入旧服务、不读取旧数据库；SQL、HTTP 服务依赖被拒绝。业务授权、任务记录和幂等状态继续归 Go。

## 本批验证范围

Go 回归覆盖配置丢失、实例归属、旧 null/路径保留、并发 CAS、探测期间撤销、管理员密码证明和公开 SDK 的插件隔离。独立假 CLI 验证真实适配器的版本/登录/模型目录控制命令，以及取消后子进程回收；真实模型调用为零。

此批交付连接目录和启用设置，不代表助手执行、工具回调、模型生成、正式服务载荷或旧账号配置迁移已完成。旧未知任务不会由目录探测重新提交。
