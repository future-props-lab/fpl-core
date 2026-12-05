# Core 与连接边界

- Python 服务拥有业务执行、身份、任务与资源；看板调用 Core API；内嵌产品由产品启动器管理同进程 Core 生命周期；DSH 连接层仅负责公开类型、工具、配对和宿主集成。
- 应用通过公开 Python 包 `fpl_core`、HTTP API 或 `ctx.dshCore` 登记与调用，不导入其他应用私有实现。身份取自已认证会话或配对连接，应用 ID 受连接范围限定。
- 供应商协议闭包随本仓库维护，不依赖外部 FPL 源码或账号服务；公共契约与生成入口由 Core 维护。

- 公共 UI 实现集中于 `web/src`，`packages/core-ui` 提供公开出口与构建产物；公共 `packages/dsh-runtime` 不导入根插件 `src` 或工坊私有源码，宿主能力以小接口注入。

共享布局、主题与编辑会话归 packages/js/design，跨工坊约定见[维护规则](cross-workshop.md)。
