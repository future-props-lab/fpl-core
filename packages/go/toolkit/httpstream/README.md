# HTTP 事件帧

`Writer` 只提供 SSE 的 JSON 事件编码、无游标数据帧、keep-alive、写期限与刷新。调用方继续决定 HTTP headers、事件游标、分页终态、轮询间隔、心跳策略、鉴权和取消；本包不持有任务、存储或服务生命周期。

Core 内部任务和 AppHost 公开任务分别选择自己的读取与授权端口，共用相同帧编码。不同路由的轮询及心跳策略保持，不通过传输工具推断业务语义。

在 toolkit 模块运行 `go test ./httpstream`。Core 根目录的两路 HTTP 回归入口分别是 `TestTaskHTTPHidesConnectionAndRejectsOtherAccount` 与 `TestStudioHTTPUsesEmbeddedSDKForTasksAndChunkedMedia`。
