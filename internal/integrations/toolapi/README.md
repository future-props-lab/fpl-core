# Tool API 原生调用组件

本包只负责冻结请求和一次 HTTP 观察，不持有账号、数据库、队列或进程生命周期。它尚未装配公开的验证、调用和审批执行入口，不能据此标记集成页面执行通过。

- `Definition` 是账号绑定存储端口提供的快照，模板用原始 JSON 保留键顺序。解密凭据单独传入；不得把 `HTTPRequest` 写进公开任务历史。
- `Prepare` 按定义校验输入、展开模板、冻结完整 URL/请求体/请求头。JSON Schema 不读取远程引用。输入、模板和 Schema 各不超过 1 MiB、深度 128；展开后的查询不超过 1 MiB、请求体不超过 8 MiB。
- `HTTPInvoker` 是可替换的小接口。生产 `HTTP` 每次使用独立连接池，关闭环境代理、跳转和连接复用，不自动重放。调用前后必须执行注入的当前授权检查；普通配置保存不调用此接口。
- `Observation.Complete` 只说明完整收到响应，不表示业务成功。HTTP 非 2xx 仍是已确认的远程响应；发出请求后超时、断连、截断或解压后超过 1 MiB 都是结果不明。保留状态码及脱敏的部分预览，由拥有 attempt 的控制器持久结算；不能据此重发。
- 预览按 32 KiB 字节边界截取，UTF-8 替换规则与来源一致；先遮蔽凭据再截取，敏感结果只显示占位文本。网络错误不带出私有 URL 或底层错误文本。演示工具未装配时明确拒绝，不访问占位域名。

`scripts/extract-tool-api-contracts.py` 只提取仓库自身的 `_render`、`_invoke` 函数；后者通过 `httpx.MockTransport` 记录实际请求，不启动旧服务、数据库或访问网络。当前固定 41 组模板与 12 组请求结果，包括 Unicode 空白、Python 标量表示、对象查询的插入顺序、重复参数、原 URL 查询替换、正文及认证头。保留来源允许的显式 Proxy-Authorization 自定义认证头，关闭环境代理不应删掉用户明确配置的请求字段。

运行 `go test -race ./internal/integrations/... ./internal/taskstore ./internal/execution` 验证组件、原配置存储及任务归属边界。仍待接通独立 attempt、检查历史与配置 CAS、取消/重启核对、MCP 适配和公开浏览器/SDK 路由；既有不明结果不能由本包自动接管。
