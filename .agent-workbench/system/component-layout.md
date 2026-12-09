# 模块与构建入口

| 路径 | 用途 |
| --- | --- |
| `apps/core-server/cmd/fpl-core`、`apps/core-console` | Go 服务与前端入口。过渡期与原 `cmd/fpl-core`、`web` 共享源码目录。 |
| `contracts/http`、`contracts/fixtures` | 兼容 HTTP API 的 OpenAPI、对应 TS 类型和跨语言测试样例。原生服务各路由的覆盖范围由提供方验收。 |
| `packages/go/toolkit` | 独立 Go module，按包导入。 |
| `packages/go/core-client`、`packages/go/apphost` | Core module 内的 Go SDK 与宿主入口。类型别名保持与原 `client`、`apphost` 调用方的类型标识一致。 |
| `packages/js/design` | 布局、主题、文件选择和编辑会话分别作为 npm 包构建。文件选择器复用现有资源视图，通过适配器读取数据。 |
| `packages/js/sdk/core-client` | 基于公开 HTTP 契约的 JS 客户端，可由应用传入 fetch 与端点。 |
| `packages/js/runtime` | Electron 与 DSH 运行库；原 packages 下的宿主入口保留兼容路径。 |
| `compat/go/fpl-kit` | 原 Go 导入路径的转发模块。联调工作区将旧路径解析到此处。 |
| `tests/integration` | 按精确提交准备独立工坊、运行原工作区的验收。 |
| [工坊目录与组件展示](../../examples/design-preview/README.md) | 试用公共侧栏、文件选择器，以及目录使用的工坊卡片。 |

身份模块的会话读取和撤销依赖 sessionRepository。当前 SQLite 适配器位于 `internal/identity/sqlite`，多表授权和颁发事务仍由原身份服务维护。增加存储类型时按业务接口逐步替换并复验事务语义。

在仓库根目录运行 `pnpm install --frozen-lockfile`。使用 `pnpm --filter '@fpl/design-preview^...' --if-present run build` 构建预览所需的包，`pnpm --filter @fpl/design-preview dev` 启动示例。旧工坊可继续使用固定的 Core 提交及 `@fpl/core-ui` 子入口。仅需设计包的应用可使用各自的打包产物，前端预览无需 Core 账号或业务数据库。
