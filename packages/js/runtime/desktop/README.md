# 工坊源码运行控制

## 公开存储与交接入口

`@fpl/desktop-runtime/state` 和 `@fpl/desktop-runtime/lifecycle` 仍作为独立子入口导出并随包分发。`desktopStateRoot` 只校验应用 ID 并计算目录；`existingDesktopState` 检查 Go 归属标记、应用身份及身份数据库路径是否存在，不打开数据库验证内容，不创建缺失状态，也不代替账号授权。它验证的是 Go 进程内归属，不是旧 Python 桌面身份。

`claimDesktopState` 提供私有 `.desktop-runtime.json` 租约和经令牌认证的本机交接请求。使用方提供 `onSwitch` 保存、等待与释放策略，提供方的进程锁仍为最终运行所有权依据。该入口不自行启动或停止工坊，也不自动迁移数据。

当前组合的六工坊源码入口没有直接使用这两个子入口，实际启动和关闭由 `native-source`、`local-source` 及工坊专用适配器核对公开 CLI 回执和运行身份。现有公开入口及交接测试继续保留；仓内未找到生产调用，不能证明包外没有消费者。退役前须核对实际分发包、固定组合及外部使用范围，明确破坏性版本边界，并在同批调整公开导出、消费者、文档与测试；不能只删除测试或增加无实际调用的兼容转发层。

相关回归：工作区的 `tests/workshops_shared_state.test.mjs` 和本仓的 `tests/desktop-public-handoff.test.mjs`。它们使用隔离目录与本机 HTTP，不代表实际 Electron 窗口、账号或用户数据已验收。

## 源码运行控制器

`workshop-development.mjs` 提供 `runWorkshopDevelopment({workspace, products, startProduct}, argv)`。入口声明自己的工作区、产品目录及启动适配器，公共模块维护私有租约、令牌 HTTP 控制、追加启动、退出与孤儿服务恢复。它不导入调用方工作区的私有脚本，不启动独立 Core 服务。

工作区及 Core 独立联动组合的 `scripts/dev-workshops.mjs` 都采用这个机制。视觉入口继续装配自己的源码快照、编译与保存后切换，其余工坊继续使用 `startNativeSource`。控制器不替换提供方的账号、任务回执或关闭屏障。

```sh
node scripts/dev-workshops.mjs --all --desktop
node scripts/dev-workshops.mjs status
node scripts/dev-workshops.mjs stop
node scripts/dev-workshops.mjs stop --discard
node scripts/dev-workshops.mjs stop --force
```

控制记录位于工作区 `.runtime/hot-dev/controller.json`，仅本机拥有者读取。HTTP 控制同时核对令牌、本机 Host、浏览器 Origin 与跨站来源。无控制器时，状态及停止仍只使用每个提供方的公开 CLI，不能把没有启动器当成服务已停止。

启动回调或追加启动请求尚在途时，`status` 对已知产品返回 `starting: true`；没有返回运行句柄的产品以 `state: "starting"`、`backendRunning: null` 表示结果未确认。此时普通与强制停止均返回 409，列出已知在途产品并保留租约，要求核对后重试；不会保证进程已经停止。新启动请求同样不能绕过正在启动或停止的操作。

正常关闭遭拒绝时保留控制器和原实例，用户保存后可以重试。强制关闭是显式操作，未保存内容可能丢失；多个并发强制请求只执行一轮。强制请求接管后，较早的普通关闭不能再发布停止成功或释放租约。强制失败时，仍在途的普通关闭继续阻止新启动，待实际结果明确后重试；任务的未知远端结果仍需核对。释放租约期间不接纳新的启动或强制扫描；释放失败后可显式重试。释放成功进入关闭终态，即使 HTTP 连接或服务器关闭回调尚未结束，也不再接纳启动或强制扫描。

首次 Ctrl+C 尝试正常关闭，第二次明确升级为强制关闭。启动结果未确认时的 409 规则同样适用，不以操作系统信号绕过提供方身份、保存或任务状态。初始启动失败且清理完成后以非零状态退出。

回归使用独立临时目录、合成工坊回调及 Node 子进程：`node --test tests/workshop-development.test.mjs`。它们不操作现有工坊进程或真实业务数据。

强制关闭过程的隔离状态查询使用自建进程组。POSIX 下，查询超时或输出超限时只回收本次查询的父进程和仍在同组的后代，不使用应用配置或服务回执里的 PID。正常回执与应用强停身份检查保持独立；不能保证回收自行另建进程组的任意后代。Windows 仅终止直接查询进程。相关回归见 `tests/isolated-control.test.mjs`。

## 源码桌面启动日志

`runLocalSource` 的 `open` 在验证运行配置和服务身份后启动桌面窗口。日志打开后，无论进程创建同步抛错、异步启动失败或正常启动，都会关闭父进程持有的日志文件句柄；失败仍向调用方报告，不输出就绪成功。正常窗口继续使用子进程继承的日志描述符，沿用 detached 启动与原环境、地址及身份检查。相关真实文件句柄和子进程回归见 `tests/local-source-log.test.mjs`；测试使用隔离 CLI 回执，不代替实际 Electron 窗口或用户数据验收。
