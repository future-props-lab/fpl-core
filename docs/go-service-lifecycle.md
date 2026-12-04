# Go 提供方生命周期 CLI

Core 与四个独立应用公开自己的原生 CLI，进程权威留在提供方。DSH/桌面运行库调用 CLI，复用公共 `fpl-kit/daemon` 机制，不再建立第二套 PID/强杀协议。插件停用仍只解绑；这些停止命令仅供明确退出服务的入口。

Core：`fpl-core init|upgrade|serve|start|status|stop|resume --data-root <明确的 Go 数据根>`。

应用：`fpl-visual`、`fpl-video`、`fpl-presentation`、`fpl-thought` 使用同样的命令。应用 `init` 另需 `--identity-file <Core 应用配对文件>`；`serve/start` 可带 `--port`、`--web-root`。初始化与旧数据导入不同，启动不执行任何初始化或旧 Python 数据迁入。服务载荷/桌面配置必须明确选择 Go 数据根与可执行文件，不能按旧目录猜测或改用新空库。

`start/status/stop/resume` 成功时 stdout 仅输出一条 JSON，包含：

| 字段 | 含义 |
| --- | --- |
| `schema_version` | 控制合同版本，当前 1 |
| `service` | Core 为 `fpl-core`；应用为各自 `dsh-…` ID |
| `runtime` | `go` |
| `instance` | 已初始化数据根的稳定实例标识 |
| `boot_id` | 每次实际启动的新标识 |
| `data_root_sha256` | 已规范化数据根摘要 |
| `version` | 实际运行提供方版本 |
| `pid` | 状态展示，禁止据此结束进程 |
| `origin` | 实际回环 HTTP 地址 |
| `running` / `ready` | 实例已核实运行 / 可以接收业务 |

停止后的 `pid` 为 0、`origin/boot_id` 为空；`running` 为 false。已有实例运行但未就绪时，`start` 返回同一实例及 `ready:false`，不启动第二份。读状态不创建文件；数据根缺失、归属错误、损坏控制记录、服务持锁但控制通道不可核实时均失败。调用方不能把这些错误当成未安装或空数据。

控制秘密留在提供方私有数据根的 0600 文件内，CLI 完成握手。JS 仅消费无秘密的 stdout，无须读取控制文件。控制请求核对服务、数据根、稳定实例、启动标识与实际响应；不按保存 PID 发信号，不跟随重定向或任意远端地址。启动日志位于本 Go 数据根 `go-service.log`。

四应用宣告 `editor-save-barrier`。显式 `stop` 先发布保存请求；浏览器使用已有 `/v1/app/editor-session` 合同，并以 `X-FPL-Editor-Session` 标记提供方允许的文档保存请求。新建、导入、删除和启动任务仍被栅栏拦住。提供方收齐保存回执、等待写入结束、核对 Core 与自身任务/引用/交接账本后才正常退出。断联窗口不能当作已保存，未知任务不能当作已完成。失败返回非零退出码，stderr 含公开错误码与说明，进程保留运行。

`resume` 是显式恢复停止失败的入口。失败/进行中的保存保留窗口身份；只有成功停止并重启才清掉已经完成的旧窗口租约。Core 的停止检查与任务准入共用锁，拒绝停止后重新放开准入，不取消既有 worker。未知付费结果和待审批内容不自动重放。

旧 Go 应用首次接入保存屏障需停服后显式 `upgrade`。升级只增加公共控制文件，保留原控制密钥与编辑会话；以持久意向回执恢复首次升级中断。已登记屏障的文件缺失时拒绝造空替代。它不迁移业务 schema 或源数据。

验证：公共工具全量 race；Core 保存/任务栅栏与升级回归；三应用当前 schema/账本声明检查；五个实际原生二进制的 44 项隔离闭环，含四种真实文档保存、重启读取、独立停止、未保存拒绝与显式恢复，0 模型调用。当前证明的是公开 CLI 与原生进程；正式载荷打包、JS 按需消费、真实 DSH 自动启动及默认数据切换分别验收。
