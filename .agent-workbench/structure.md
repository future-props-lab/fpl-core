# 目录导航

| 目录 | 用途 |
| --- | --- |
| `apphost/` | 应用宿主公共能力 |
| `client/` | 公开 Go 客户端 |
| `cmd/` | Go 命令入口 |
| `internal/` | Go 内部实现与测试 |
| `protocol/` | 公开协议类型 |
| `python/` | 公共 Python 包及其测试 |
| `packages/` | 公共 UI、桌面运行库等版本化包 |
| `web/` | Core 看板 |
| `desktop/` | Core 桌面入口 |
| `src/` | DSH 连接层 |
| `locale/` | 本地化文案 |
| `scripts/` | 构建、打包与验证脚本 |
| `tests/` | 连接层及集成测试 |
| `examples/` | 公开调用示例 |
| `.agent-workbench/maintenance/extraction/` | 历史来源和提取清单 |
| `lib/` | 已有的连接层构建输出 |

根目录保留工具配置、锁文件、README 与 AGENTS；协作规则按本仓库 AGENTS 指定的入口读取。依赖、运行环境及可再生成缓存在编辑器中默认隐藏，不改变实际存储位置。

Go 身份事实与显式迁入说明见 [docs/go-identity.md](../docs/go-identity.md)，验证见 [verification/go-identity.md](verification/go-identity.md)。

任务回执与分块校验见 [docs/go-task-recovery.md](../docs/go-task-recovery.md)，验证见 [verification/go-task-recovery.md](verification/go-task-recovery.md)。
