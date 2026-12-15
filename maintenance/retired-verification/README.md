# 退役 Python 业务服务的历史验收入口

此目录原样保留三个旧验收脚本，供追溯独立 Python Core 的历史验证使用，不是当前产品的构建、安装或测试入口。脚本依赖已经退役的 `dsh_core_worker`、`worker-venv`、旧服务夹具或旧目录结构，不能在当前 Go 组合中执行。保留源码不表示恢复旧服务。

| 历史路径 | 保留文件 |
| --- | --- |
| `scripts/verify-agent.py` | [verify-agent.py](verify-agent.py) |
| `scripts/verify-service.py` | [verify-service.py](verify-service.py) |
| `scripts/verify-harness.mjs` | [verify-harness.mjs](verify-harness.mjs) |

历史验收记录中的原命令和运行结果保持不变，适用于当时的版本。当前隔离 DSH 验收使用 `pnpm test:harness`，入口为 `tests/integration/scripts/verify-embedded-dsh.mjs`；完整输入和组合范围见[当前联动验收说明](../../tests/integration/README.md)。Go 单测使用 `pnpm test:go`，不借用旧 Python 业务环境。
