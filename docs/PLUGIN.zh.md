# DSH 原生工坊接入

`@dsh-plugin-fpl/dsh-core` 提供 `ctx.dshCore`，本身不运行独立 Core 服务。六工坊各自拥有进程内 Core、账号、数据和端口。

应用通过 `registerApplication`、`registerNativeTools` 注册能力，通过公共 DSH 传输交接文件；业务操作仍由工坊的公开接口鉴权和执行。连接模式需要本机应用 endpoint 与该应用明确签发的 plugin.json，凭据不进入页面或工具输出。

明确托管时使用 `manageService: true`，通过 `nativeGo` 指定 Go executable、既有 dataRoot 和 webRoot，或选择已安装且登记完整的原生 payload。旧 `serviceDirectory`、`installation`、`stateRoot`、`lockPython` 配置会明确报错。

启用只登记应用与探测就绪状态；业务请求前才按需启动。停用和解除注册只解绑，不停止应用。显式停止经工坊保存屏障，遇到未保存编辑或未知任务须处理后再执行。安装只准备程序和引擎，初始化必须显式选择；修复不创建替代账号，不覆盖既有数据。

公共调用示例见 `examples/consumer.ts`，实际六工坊接入见各自 `src/index.mjs`。验证范围见 [全面迁移验证](../.agent-workbench/verification/core-forward-20261210.md)。
