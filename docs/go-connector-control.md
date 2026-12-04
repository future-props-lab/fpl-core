# DSH 消费原生 Go 生命周期

Core 与本期四个独立应用连接器可显式选择已安装的 Go 可执行文件和已初始化的数据根：

- `goExecutable`：提供方可执行文件的正式绝对路径。
- `goDataRoot`：该提供方已明确 `init`／配对的 Go 数据根。
- `goWebRoot`：可选的已构建页面目录，仅传给 `start`。

这组参数和旧 `serviceDirectory`／Python 状态配置互斥。连接器不会从旧库猜 Go 根，不运行 `init`／`upgrade`，也不在失败时切回 Python。四应用仍各自构建、固定自己的应用 ID；它们调用 Core 的公共 `manageLocalService`，实际控制代码仅一份。旧 Core 句柄缺少原生控制能力时明确拒绝此配置。

启用插件只登记；第一个业务调用执行提供方 `start --data-root … --port … [--web-root …]`。提供方负责复用运行实例。JS 校验唯一 JSON 回执的 schema、service、runtime、规范化根摘要、稳定 instance、运行地址及活动状态；`running:true/ready:false` 保留原实例并报告未就绪。调用 `status`／`stop`／`resume` 只传数据根。JS 不读取控制秘密，不使用 PID 发信号，不按 HTTP 探测结果替代提供方的进程回执。

应用令牌仍从该根的公开配对文件 `plugin.json` 读取，也可显式给 `credentialFile`；它不能代替 Core 的独立桥凭据。插件停用只解绑，五个进程继续运行。安装设置中的明确停止通过原生 CLI 等待页面保存/任务屏障；拒绝停止时应用保留，用户可明确选择“恢复运行”（`setup.resume`），不会自动抹掉保存失败或未知任务。

公开 `DshCore` 类可以单独连接既有服务；没有登记生命周期句柄的调用方只等待已有连接，不要求虚构安装记录。

验证范围：14 项生命周期/管理回归，连接器全量 71 项回归；两代实际 DSH `0.2.2-rc.1`／`0.2.2-rc.5` 中，五服务开始均停止，Core 与四应用按首次请求逐一启动，停用单个/全部插件后进程仍就绪。使用隔离初始化根与实际连接器 tarball，0 模型调用。四应用真实浏览器另验 IME 拒绝停止、显式恢复、脏编辑保存及同根重启保留。

正式 Go 服务载荷、首次安装授权与旧数据迁入仍分别验收；上述结果不代表它们已通过。提供方原生合同见 [go-service-lifecycle.md](go-service-lifecycle.md)。
