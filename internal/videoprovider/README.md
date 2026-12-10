# 视频供应商纯协议适配

本包实现当前仍有效的 `autodl_video`、`zealman_video` 工作流请求、一次有限 HTTP 观察及提供方私有结果下载。它没有任务存储、调度循环、付费重试、公开资源发布、远端取消或费用推算。它不借用 IntegrationOwner，也不能激活旧任务。

## 接线边界

1. 任务提供方将公开 Execution 转成原视频参数形状，先核对账号、应用、模型及全部资源归属，再调用 `Prepare(kind, modelSlug, payload, Defaults)`。参数包括 `prompt`、`mode`、`duration`、`workflow_parameters`、`reference_asset_ids` / `audio_asset_ids` / `video_asset_ids`、首尾帧 ID。原请求中未声明的额外字段按原 schema 丢弃，不冻结任意元数据或凭据别名。
2. 缺省种子和 ZEALMAN `fpl-...` client ID 必须由提供方一次生成并持久化。包内不产生随机值。`Prepared.Snapshot()` 是 version 1 私有归一化输入；`RestorePrepared` 重验该输入，不授予执行权限。提供方仍须校验它与真实任务、连接、请求幂等键和凭据授权的绑定。
3. `Prepared.References()` 返回稳定顺序的 ID、类型、首尾帧角色。资源提供方根据归属授权和真实元数据构造 `NewReferenceValue`。它必须校验原内容和 MIME；这里的大小/类型检查不能取代资源所有权或文件内容证明。
4. ZEALMAN 用 `Upload` 发送提供方已授权打开的流，收到的名称只在 `Observation.PrivateJSON()` 内。`ReferenceStream.Name` 是提供方生成的 `fpl-...` 不透明上传名，必须有匹配 MIME 的扩展名；不得传真实源文件名。AutoDL 普通工作流由提供方准备 data URI，TITI/TITIM 必须先经显式配置的临时上传服务提供 HTTPS URL。临时上传服务不是本包所有者。
5. 在 `Submit` **之前**，任务提供方必须持久化“已开始发出”事实，且禁止对未知提交自动重发。提交只 POST 一次。已返回任务号后先私有持久化，再开始 `Poll`。
6. `Poll` 只做一次观察：AutoDL 一次 GET；ZEALMAN 结果、history、任务账本、queue 最多四次 GET。每跳重新检查授权并临时解析凭据。结果/history 的暂时 HTTP 或传输失败只能通过正向账本/队列事实恢复观察；没有证据就返回 unknown。telemetry 的 100%/completed 只代表 finalizing，不能作为视频成功证据。
7. 任务号、上传名、结果 URL 仅由 `Observation.PrivateJSON()` 返回。普通 JSON 拒绝，所有 fmt 格式脱敏。真实正向观察可能与 late authorization / 断流错误同时返回；调用方必须先私有保存已确认事实，不能用 error 抹掉它们，也不能把它们放 TaskOutcome/publicfields。撤权后不得下载或公开结果。
8. 结果物化由任务/资源提供方承担：逐跳 HTTPS/DNS/重定向控制、大小和格式验证、私有暂存、再次授权、原子发布及真实资源回执。状态仍归现有 ModelOwner/TaskStore；包内不会创建第二份任务事实。

## 私有结果下载端口

`DownloadResult(ctx, privateURL, destinationWriter, DownloadOptions{MaxBytes, ExpectedKind, Authorize, Transport: NewResultTransport()})` 只 GET 结果，绝不调用 Submit/Poll 或重试。`ExpectedKind` 可为空以保留原通用媒体合同，视频调用方应明确传 `video`。调用方传入尚未发布的私有 EXCL 文件 FD／writer，并负责权限、fsync、故障恢复和原子发布；这里不会打开路径、修改 journal 或制造最终 Outcome。

返回 `DownloadReceipt` 和错误可以同时存在。回执的 `PrivateJSON()` 包含最终私有 URL、HTTP 状态、跳转次数、实际读取／写入字节数及分别计算的 SHA256、是否完整读到 EOF、magic/MIME 结果、最终授权检查结果和 `transfer_verified`。非完整时 SHA256 只覆盖实际观察／写入的前缀。普通 JSON 拒绝、fmt 脱敏。`Successful()` 只表示本次流式传输、关闭、媒体检查及最终授权均成功，不代表文件持久化、已公开或任务成功；任何错误都不能据此重新生成视频。

下载专用 `ResultRoundTripper` 是由 `NewResultTransport` 产生的封闭能力接口，不接受裸 `http.DefaultTransport` 冒充受控连接。每跳先核验无 userinfo 的 HTTPS URL 和全部 DNS 答案，随后把所选公网 IP 固定到 TCP 连接；Host、TLS SNI 和证书校验仍使用原域名。IPv6、IDNA 域名保留。无环境代理、无连接重用，最多 4 次跳转／5 次结果 GET；没有模型凭据解析器，也不发送 Authorization/Cookie/Referer。源合同的合成 DNS 段仅在非本地域名、未混入其他私有地址时允许固定 `https://1.1.1.1/dns-query` 的 A/AAAA 复核，每个 DNS 外发也检查授权；DNS 响应最多 64 KiB，不跟随跳转，所有答案仍须公网。

结果连接／TLS 限时 15 秒，每次读写 120 秒，整体生命周期由调用方 context 控制，保留大文件持续传输超过 120 秒的能力。1 MiB 块流式处理、512 字节格式头；声明 Content-Length 超限提前拒绝，实际解码字节上限再次核验。支持源依赖现有 gzip、zlib/raw-deflate 解码；哈希针对实际解码并写入的媒体字节。输出 magic 和 Content-Type 须匹配原 PNG/JPEG/WebP/GIF、WAV/MP3/MP4音频/OGG、MP4/QuickTime/WebM 规则，文件名或 URL 不作为类型证明。任何部分写入、断流、取消、晚撤权、错误 MIME 或关闭失败都会保留真实字节事实而拒绝传输完成证明。

`testdata/result_source_vectors.py` 仅用维护期 Python 3.13 的标准库与 AST 提取源 `generation/media.py` 的 `generated_type`、`generation/result_urls.py` 的公网判断纯函数，冻结 147 条地址及 380 条格式向量与源 SHA。运行时不调用 Python。真实本地 TLS httptest 检查 IP 固定、Host/SNI/证书、IDNA、跳转、合成 DNS 回退、断流、正在传输的取消、晚撤权、大小和压缩边界；只有测试内部注入的 resolver/dial/测试 CA 能映射到 loopback，没有运行时本地结果下载豁免。`golang.org/x/net v0.62.0` 只用于维护中的 IDNA 实现，配合已有 `x/text v0.44.0`，不手写国际域名算法。

`NewClient` 必须接收上层受控 RoundTripper。没有默认 transport；不自动跟随重定向，不读取环境代理配置。本包语法上允许显式 HTTP（本地 ZEALMAN/httptest），实际 endpoint、DNS、内网权限和代理策略由提供方 transport 执行。POST 超时 120 秒，单次 GET 30 秒，响应最多 2 MiB；输入快照最多 1 MiB，参考资源合计最多 45 MiB，AutoDL 单图 30 MiB、单音频 15 MiB，请求 JSON 最多 64 MiB，编码前另保留 1 MiB 的固定头部余量。数字保留精度并限制指数展开，避免恶意指数耗尽内存。

`Fault.Attempted` 只表示已经调用 transport，不证明供应商收到请求；`Uncertain` 不代表失败或取消成功。源协议没有远端 cancel 或费用字段，本包不会造 `fee=0`、退款或取消成功。这里不实现可选 ZEALMAN WebSocket 进度推送；现有 HTTP 是结果确认依据，WebSocket 只属于后续即时提示能力，不得用于结算。

## 原合同与验证

原合同位于本仓库：

- `maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/providers/autodl_workflows.py`：15 个固定工作流，参数、数量、种子、角色、临时 URL、MIME 和大小。
- 同目录 `autodl_video.py`：原样 Authorization、提交/结果端点、任务号和状态。
- 同目录 `zealman_workflows.py`、`zealman_video.py`、`zealman_progress.py`：两个工作流、Bearer、multipart 上传、有限查询恢复、队列与账本提示。
- `maintenance/reference-python/dsh_core_worker/extracted/contracts/model_service/generation_tasks.py`、`workflow_video.py` 及 `providers/seedance_parameters.py`：公共请求形状、重复资源/模式、共享参数字段、ZEALMAN 6000 字提示词上限。

`testdata/source_vectors.py` 是维护期标准库提取器：AST 去掉 FPL imports，只执行这两个纯 workflow 模块，注入最小能力 DTO；不导入旧 runtime、不读取配置或数据。固定种子、client ID 和合成引用生成 245 条原合同向量及源文件 SHA256；Go 测试逐条核对接受/拒绝和 wire。其他 Go 测试覆盖共享 schema、精确大整数、快照不可变恢复、MIME/临时 URL、两个认证头、上传大小变化、响应限额、禁止重定向、撤权、断流保留事实、每跳授权、有限 GET 恢复、未知不重发与 telemetry 不能结算。

这些是纯协议、受控下载和本地合成证据。它们不证明根 Driver 装配、账户全量迁入、原子素材发布、最终交付、崩溃恢复或真实模型可用。Catalog 的视频 driver 迁移 blocker 必须等根侧完整闭环另行验收后再处理。
