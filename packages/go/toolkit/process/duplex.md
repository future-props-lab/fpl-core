# 双向协议进程

`StartDuplex(ctx, DuplexOptions)` 返回私有 `DuplexSession`，以 `Stdin()` / `Stdout()` 提供原始协议流，`Wait()` 返回退出结果，`Close()` 等待本次进程组清理。创建后必须 `defer Close()`。读取协议结果后再等待；自然退出时不会提前关闭仍含最后一条消息的 stdout。stdout 不聚合成内存结果，协议调用方负责帧/总量上限。

执行路径与工作目录（指定时）必须为绝对路径。参数直接传给可执行文件，库不插入 shell；环境变量显式传入，nil 仅生成最小 PATH/LANG，空列表保持空环境。stderr 丢弃。该端口没有业务、账号、授权或 PID 输入，也不读宿主的凭据环境。业务端应先完成当前授权、快照与 attempt 领取，使用后台 attempt 的 ctx，不能把浏览器连接关闭直接当作任务取消。

自然退出、显式关闭和取消共享一次清理：先关 stdin、有界等待，向仍被私有子进程身份固定的组发送 TERM/KILL，最后才回收 leader。macOS 在启动返回前登记 kqueue NOTE_EXIT；Linux 使用 pidfd + waitid WNOWAIT（需要内核提供 pidfd）。父进程先退出也继续清理同组后代；不扫描全机 PID、不接管其他组或已脱离组的 daemon。

macOS 的纯僵尸组会使 killpg 返回 EPERM，参见 [Apple XNU 的 killpg1](https://github.com/apple-oss-distributions/xnu/blob/main/bsd/kern/kern_sig.c)。实现不忽略一般 EPERM，只在精确查询这一个仍固定的组并确认无非僵尸成员后视为空。查询失败、仍有活成员、发信失败或 leader 未按期回收均保留 `ErrDuplexCleanup`。`Close()` 仅报告未确认清理；`Wait()` 另保留退出码或 ctx 取消原因。

当前 macOS 实测覆盖协议 EOF、最终消息、阻塞写、输出背压、8 并发重复 Close、父进程先退出及普通子孙回收、两个会话互不干扰、最小/空环境和无效启动。Linux 分支另做交叉编译，不据此宣称 Linux 实际回收验收。既有一次性 `Run` 行为不变。

退出过渡期间 TERM 的错误不能覆盖随后对同一仍固定组的 ESRCH 空组确认；仅最终
空组证据能够消解之前的发信错误，KILL 成功本身不会消解一般权限错误。回收截止时若
实际 Wait 结果已经同时就绪，保留该完成证据；没有 Wait 结果仍返回未确认。结果矩阵、
同时就绪的截止事件及 100 次并发自然退出分别回归，不接管其他进程组。
