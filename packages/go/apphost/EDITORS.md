# 编辑窗口保存屏障

提供方在 `Definition.Editors` 显式启用。初始化创建私有 `hub-control.json` 和持久 `hub-lifecycle.json`；启动缺失或损坏时拒绝，不创建空状态覆盖既有窗口。

浏览器通过 `POST /v1/app/editor-session` 登记 `{id}`，并轮询 `phase/operation/blocked`。身份和 CSRF 沿用应用会话；窗口 ID 固定绑定 canonical account，关闭仅在未暂停时移除。没有心跳超时自动删除：断连、崩溃或服务重启都不能证明草稿已保存。

私有 `POST /__hub/lifecycle` 需要 `X-FPL-Hub-Control`、无 Origin/Cookie，命令为 `{action,operation}`。`begin` 持久进入 saving，阻止新窗口和普通写入；提供方仅允许已登记同账号窗口保存已存在文档。所有请求跟踪至响应结束，已有写入未结束时不能 ready。

窗口必须用准确 operation 上报 `{id,operation,saved:true}`；未确认、失败或旧 operation 均阻止完成。`finish` 在所有窗口保存且无业务写入后调用 Core 本应用生命周期 API，再调用提供方登记的本地账本检查；缺少实现、外部错误或未知结果一律保持 blocked。`resume` 只有匹配的 operation 才能开放写入，成功停止后的旧窗口登记随恢复清理。

Core 通过应用服务凭据限定 application，遍历其自己管理的账号任务库，复用原有事务 admission fence 和未发出任务证明；不检查工坊数据库。正在运行、结果未确认及未完成本地退出的工作阻止 ready。停本机执行不会冒充远程任务取消。非活跃账号的任务边界暂要求维护审阅，不能自动视为安全删除。

思绪提供方在自己的业务、素材、渲染与调用账本声明检查和保存路径。保存屏障是显式停止/卸载操作，插件停用不触发它；常驻服务和已提交任务继续遵循独立生命周期。
