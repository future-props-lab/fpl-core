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

## 原生对话适配器

`ProcessProbe.RunDialogue` 现在支持一次受限对话进程。输入只有连接、提示词、选项、私有 CLI 运行目录及一次性 callback socket，不含 Core 身份、数据库或 Go 运行租约。Go 随机 256-bit token 绑定单次私有 0600 socket；16 个有界并发、2 MiB 消息、50 MiB 图片和明确期限约束通信。回调只有事件、工具、心跳、指令 claim/receipt 和图片 save/receipt，未知方法或缺少端口拒绝，内部异常不输出原文。进程结束或取消关闭连接、等待回调收尾并删除 socket 根；CLI 子进程仍通过 EOF 监督器回收。

纯 CLI `run_dialogue` 和公开 Python task SDK 从已核对源码提取，SQL/HTTP 服务模块不进入引擎。SDK 是协议客户端，不是旧服务；隔离脚本只取得本轮 task relay，CLI 不挂载持久会话目录。SDK 与依赖写入 `engines/agent/uv.lock`，使用独立 Agent venv；运行时准备的 SDK 目录对沙箱只读，并由内容指纹标识。Model CLI 的文件系统访问由 macOS 内核策略限制，仅向其开放显式程序依赖、私有副本、临时工作区和声明的工具 socket。

文本增量按 150ms 合并，每批发送后等待 Go 确认；调用工具与结束前先提交积累文本。审批/提问回调返回 paused 后停止本轮 CLI，指令按原生确认回执投递。生图保存若结果不明只查原 item_id 的保存回执，不自动生图或重传写入。适配器对已确认的 CLI 失败与未确认传输结果分别返回 failed/unknown；不能把未知结果重发当作恢复。

真实适配器搭配合成 Claude CLI 的测试已跑通内核沙箱、私有文件工具→Go 自有运行事件→回复持久化；未声明的合成文件读取被拒绝，取消后自有合成 CLI 被回收。目录/版本/登录控制命令回归保留，均不调用真实模型、不读取真实 CLI 凭据。生产助手 HTTP/SDK 入口、连接/原浏览器权限、补充指令、工作文件/Skill pin 与批准后的文件保存已装配，见 `go-assistant-records.md`。脚本运行已接入下述审批与流式端口；外部集成执行、其余业务写入和四应用完整模型工作流仍单列验收；合成 CLI 协议通过不等于真实模型或正式载荷已完成。

## 执行连接解析

`Runtime.ResolveDialogue` 从实际部署快照及当前适配器探测取得连接，调用方只提供 Agent、模型和选项，不提供程序或运行目录。解析结果为不可序列化的内部句柄；连接指纹保持旧 `execution_signature` 的 Python 排序、空格与 ASCII 转义语义，原请求和数据库不需要保存程序路径。

推理强度、OpenCode 模型变体、DSH 对应模型的强度和 Codex fast 档位均核对当前连接返回的模型元数据，不静默降级。Claude 的 `[1m]` 模型后缀沿用原能力规则。选择的指针值在解析时复制，之后修改请求对象不能换掉已核验选项。

探测不持配置锁，完成后、启动前及运行心跳都重新检查当前身份和所选连接的配置。其他 Agent 的独立配置变化不取消本轮；当前连接被改动或权限被撤销时停止续租，不自动重新解析并重发。新回归含原 Python 指纹、晚撤销、并发设置变化、选择冻结与真实适配器控制探测，0 模型。这是执行前置组件，完整助手运行创建及工具效果仍须装配。

`ProcessProbe` 的图片字节端口使用同一独立 Pillow 环境和 `engines/agent/images.py`，只解码/缩略已给定的字节，不调用模型。输入最多 50 MiB、4000 万像素，预览最多 1 MiB，进程 15 秒期限；内部错误不输出原始输入或 traceback。图片处理不接收账号存储路径，生成原件、事件与幂等回执仍由 Go 持有。


## 工作区脚本引擎组件

私有 `script` 操作复用同一隔离 Agent Python 环境、callback 传输与 EOF 子进程监督器。Go `OwnedAction.PrepareScript` 从原 ScriptScope 纯声明生成的本地 Schema 验证批准参数，核对当前脚本 SHA，固定实际字节；工作区与 tmp 由账号提供方选择并拒绝链接。独立引擎只获得一个会话工作区、批准内容与私有回调，没有 Core 会话、SQL 路径、Go 租约或 CLI 登录凭据。

Python 运行器保留原 100000 字节脚本上限，Shell 命令保留 20000 字符和完整 SHA。实际进程在 macOS sandbox-exec 内运行：禁止网络、会话外用户数据读取、会话外写入、Skill pin 修改和未声明进程；解释器仅开放专用环境及精确符号链接目标，不开放整个用户目录。原件由自身工作区产生，stdout/stderr 合并为最多 1 MiB，120 秒上限；私有状态管道保留实际子进程退出码，溢出/取消回收自己的子进程组，不凭导入 PID 查杀进程。

可选媒体目录仅取提供方 `FPL_AGENT_ENGINE_TOOL_DIRECTORY`；脚本参数不能扩大该部署权限，也不借宿主 PATH 发现其他工具。未显式声明时仍可运行 Python/内置 Shell，但不假装 ffmpeg 已安装。回调流与最终结果保持部分输出，未知结果不自动重试。

专项真实引擎验证已通过：专用 Pillow 导入、Python/Shell、显式 ffmpeg、外部文件/网络/未声明 exec/Skill 写拒绝、固定内容/哈希错误、输出上限和实际子进程 SIGKILL、取消后部分输出/进程消失；CodeAgent 全包 race 通过，0 模型。公开审批 execute 与 execute/stream 已装配，详见 `go-assistant-records.md`。正常退出也会在回收主进程前清理剩余自有进程组，防止后台子进程占住输出；Darwin 空组 EPERM 只有通过非回收式 waitid 与精确 libproc 组成员检查确认后才兼容，活组或查询不明仍拒绝确认。真实普通账号 HTTP/SDK 测试覆盖增量输出、后台持久结果、取消保留部分输出与重复执行拒绝；不据此宣告外部模型或完整 Skill 工作流通过。
