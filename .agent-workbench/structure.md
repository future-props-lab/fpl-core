# 目录导航

当前源码布局、职责与依赖方向见 [模块与构建入口](system/component-layout.md)。

- `packages/go/`：真实公共 Go 库；`internal/`：提供方内部实现。
- `packages/js/`：公共 UI、设计组件、SDK 与宿主运行库；`web/`：公共 UI 的源码与库构建配置。
- `src/`：DSH 连接器；`engines/`：隔离执行引擎。
- `cmd/fpl-core-maintenance/`、`maintenance/`：显式维护与冻结来源事实。
- `contracts/`：维护中的 HTTP 契约；`scripts/`、`tests/`：构建与验收。
- `examples/`：公共接口消费示例与设计预览；`lib/`：可再生成连接器输出。
- `.agent-workbench/`：规则、实现说明、维护事实和验证证据。

身份与显式迁入见 [Go 身份](../docs/go-identity.md)，任务恢复见 [任务回执](../docs/go-task-recovery.md)。目录迁移验收见 [全面迁移验证](verification/core-forward-20261210.md)。
