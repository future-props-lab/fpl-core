# 原生服务控制

`daemon` 供 Core 和独立提供方复用进程机制，不持有业务事实。提供方先检查自己的 Go owner/配置/完整数据库，持有 `lifecycle.Acquire` 后绑定本机端口，再调用 `Publish` 和 `Handler`；正常退出清理本次 boot 的记录。控制路由必须放在提供方自己的回环 Host/Origin 边界内。

`Start` 通过启动锁串行化并发请求，复用已核实的运行实例，后台启动已配置可执行文件；不初始化数据，也不自动启动依赖服务。`Status` 核验私有控制凭据、服务/存储实例、每次启动标识、数据根摘要和实际进程响应。PID 本身不充当授权，普通控制不会据此结束进程。

`Stop` 调用提供方的保存/任务屏障，通过后正常退出并等待服务锁释放。拒绝或超时保留运行状态，不强制发信号。`Resume` 是显式恢复失败停止屏障的入口，不重放付费结果未知的任务。停止和启动结果未确认时，调用者先查状态。

`go-service.json` 含控制密钥，权限为 0600；对外只序列化无密钥的 `State`。停止准备中和准备完成后的 `ready` 为 false。`go-service.log` 仅在受控数据根写入，不跟随符号链接。锁和多余日志描述符设为 close-on-exec，避免后台子进程继承启动锁。

测试使用生成数据、隔离测试可执行文件与回环端口：并发复用、重启、错误实例/凭据、浏览器拒绝、保存屏障失败保留进程、显式恢复、缺失/损坏/未受控状态、正常停止；不调用模型。

## Explicit development force recovery

Ordinary `Stop` remains barrier protected and never sends an OS signal.
The separate development runtime force operation records authenticated
operator intent in `go-force-stop.json` before signalling the verified process.
`PendingForcedStop` and `CompleteForcedStop` let a new provider holding its
exclusive data lock consume that intent once. The application adapter restores
its old editor admission while keeping task ledgers and unknown results.
Foreign service, instance or directory receipts are rejected. No task is marked
completed and no paid request is repeated by this recovery protocol.
