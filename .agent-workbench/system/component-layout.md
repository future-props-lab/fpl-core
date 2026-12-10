# 模块与构建入口

Core 是随工坊运行的公共库。六个工坊各自运行一个 Go 业务进程，进程内装配自己的 Core；账号、密钥、模型配置、任务与素材属于该工坊的数据根。正常启动只打开已有库，初始化、升级、来源迁入均为显式维护操作。

| 路径 | 职责 |
| --- | --- |
| `packages/go/apphost` | HTTP 宿主、应用会话、文件浏览、编辑保存屏障、进程生命周期、显式离线维护 |
| `packages/go/core-client` | 公共 Go SDK；嵌入时使用进程内传输 |
| `packages/go/embedded` | 初始化、打开和关闭当前工坊自己的 Core |
| `packages/go/protocol`、`packages/go/modelconfig` | 协议类型、无凭据的模型配置交换 |
| `packages/go/toolkit` | 独立 Go module；文件、锁、JSON、数据库与通用基础设施 |
| `internal` | 身份、加密凭据、模型、任务、资源、集成和 Agent 的实际 Go 实现 |
| `packages/js/core-ui`、`web/src` | React 19 公共页面的发布入口与实现；按库构建，由工坊装配 |
| `packages/js/design` | 布局、主题、文件选择、编辑会话组件 |
| `packages/js/sdk` | JS 客户端和 HTTP 错误契约 |
| `packages/js/runtime` | 工坊 Electron 壳、源码启动与 DSH 生命周期运行库 |
| `src` | DSH 连接器，负责注册、工具传输、安装状态和显式生命周期 |
| `engines` | 独立、明确声明的 Agent、媒体和本地模型执行环境；不承载 Python 业务 HTTP 服务 |
| `contracts` | 维护中的 OpenAPI、生成类型与协议样例 |
| `cmd/fpl-core-maintenance`、`maintenance` | 停止状态下的数据保全、来源验证和显式迁入；冻结 Python/UI 仅作来源证据与纯函数对照 |

Go 包的真实实现就在上述路径。已移除根目录旧包、`fpl-kit` 转发模块、`apps` 符号链接以及旧 JS 包别名。使用方必须同步迁移，不按版本探测或回退到旧接口。

DSH 不运行统一 Core 服务，不代替工坊初始化账号。插件启用仅注册应用；明确托管时在业务请求前启动该应用。停用插件只解绑，显式停止才经过保存屏障终止应用。六工坊共享代码，不共享运行状态。

Agent 正常读取只接受当前配置字段；旧字段在显式 `upgrade` 中转换，先保全来源，再原子发布新配置。冲突和不完整数据报错。普通启动不自动改数据、不重放未知付费任务。

最新验收见 [全面迁移验证](../verification/core-forward-20261210.md)。

构建：`pnpm build:connector`、`pnpm build:ui`；Go 与 Node 验证分别见仓库 scripts 和 tests。React 18 的 DSH 连接器与 React 19 的公共产品 UI 分别编译，消费示例位于 `examples/consumer.ts` 和 `examples/core-ui-consumer/`。
