# AutoDL 临时参考素材上传

本包提供 AutoDL TITI/TITIM 所需的提供方临时素材上传能力，不拥有任务队列、模型提交、轮询、恢复执行权或最终 Outcome。

```go
uploader, err := videoreference.New(resolveEndpoint, videoreference.NewTransport())
err = uploader.Configured(ctx) // 动态配置、只读、零网络，供 admission 使用
referenceURL, err := uploader.Upload(ctx, slot, bytes, mime, authorize, observe)
```

`ResolveEndpoint(ctx)` 由账号提供方读取本账号明确设置，不能从宿主环境或未知配置代码查找凭据。`Configured` 每次重新读取，只做与 Upload 共用的端点语法检查，不访问素材或网络；配置变化不需要重新打开 Tenant。它不能替代真正上传时的 fresh 授权和重新解析端点。

根 Driver 先核对参考资源完整 SHA、归属和工作流数量／合计大小，再调用 Upload。这里接收稳定 ReferenceSlot 与字节副本，限制 AutoDL 图片 JPEG/PNG/WebP 每张 30 MiB、视频 MP4/WebM 每份 45 MiB；跨引用合计 45 MiB 仍由根 Driver 的工作流准备负责。上传名只含随机 UUID hex 和 MIME 推导的扩展名，不使用原文件名或引用 ID。媒体内容不内联到观察记录。

Source 原合同来自：

- `maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/generation/provider_tasks.py::upload_temporary_reference`。
- `maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/providers/temporary_media.py::upload_temporary_media`、`_validated_result_url`、`_tempfile_download_url`。
- `maintenance/reference-python/dsh_core_worker/runtime.py` 的 settings 校验与 `extracted/runtime/http/outbound_urls.py::normalize_provider_base_url`。

端点遵循配置供应商的原政策：HTTPS 可以指向明确配置的内网服务；HTTP 仅允许 localhost／回环 IP，不借用生成结果下载的公网 DNS/IP 限制。`NewTransport` 不读取环境代理；连接和 TLS 超时 15 秒，单次读写／响应头 300 秒，整体取消由调用方 context 控制，不把大文件的总上传时间错误地限制为 300 秒。也可传入提供方控制的 RoundTripper，但须保持其授权、TLS、超时和无隐式凭据约束。结果下载的 sealed transport 没有因此放宽。

普通端点只发 multipart `file`，返回体必须是最多 4096 个 UTF-8 字节的纯文本 URL：HTTPS、同 hostname（原合同允许端口变化）、非空非根路径、无 userinfo／fragment／内部空白。只对精确规范地址 `https://tempfile.org/api/upload/local` 使用 multipart `files` 和 `expiryHours=1`；响应 JSON 必须 `success` 为布尔 true、`files` 恰好一个、ID 仅 ASCII 字母数字，再组成 `https://tempfile.org/{id}/download`。其他别名、路径或带 query 的地址仍走普通合同，不猜测转换。

不跟随 3xx Location；与源函数一致，3xx 只解释其返回体。4xx/5xx、未知网络结果或不完整响应均阻止继续生成。原 Python 会对网络错误、429 和 5xx 自动再试一次；本次授权明确要求不重试 POST，所以新组件始终只尝试一次，不能将失败或取消解释为远端未执行。

上传前依次保存 `prepared` 和 `upload_started` 私有观察，再发出唯一 POST；收到响应后保存 `observed`，之后重新核对授权。观察只写 `ModelObservation.Private`，包含引用 ID／种类、字节数和 SHA256、不透明上传名、配置端点摘要、HTTP 状态、响应是否完整、URL 候选及静态问题代码。`upload_started` 是可能即将／已经发出的栅栏，不是远端接收证明；`Confirmed` 只说明完整服务回执，不代表仍有授权或模型已执行。

晚撤权、断流或观察写入错误时，正向 URL 候选可能与 error 同时返回，以免丢失已收到的私有事实。**只有 error 为 nil，根 Driver 才能把 URL 用于后续模型提交。** 不完整纯文本体中的 URL 仅为候选，不能算确认上传成功。任何错误均不公开 URL／原文件名／原始服务错误正文，也不重试上传或提交模型。

验证包含 62 条从原纯函数用 Python 3.13 标准库 AST 生成的端点／返回值／JSON／文件名合同向量，保存源 SHA；运行时不调用 Python。真实本地 HTTP/TLS 测试覆盖两套 multipart、4096 字节边界、压缩、同源 URL、私有 HTTPS、3xx 不跟随、429/5xx 不重试、活跃取消、断流候选、晚撤权、观察失败、动态配置和并发引用隔离。没有请求真实上传服务或真实模型。
