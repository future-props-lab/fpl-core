# 视频结果私有暂存与本地发布

本包只处理已经由 ModelOwner 确认结果 URL 的媒体字节。它不拥有任务队列、模型发出权限、轮询、任务恢复授权或最终 Outcome。模型原任务、issued 证明和可追加观察仍由根 Driver／TaskStore 持有；这里的文件是该任务的私有结果原件及其从属回执。

```go
stager, err := videoresult.Initialize(privateRoot, resourceLibrary) // 仅显式 profile 初始化/升级
stager, err := videoresult.Open(privateRoot, resourceLibrary)       // 正常启动，缺失即失败
defer stager.Close()

resource, err := stager.Materialize(ctx, taskID, applicationID, privateURL, authorize, observe)
resource, err := stager.Recover(ctx, taskID, applicationID, authorize, observe)
```

`Resources` 小端口直接适配现有 `*resources.Library` 的 `Put` 和 `Content`，不要求修改公共资源接口。`authorize func(context.Context) error` 须核对本次原任务／应用／凭据或显式恢复用户授权；`observe func(taskstore.ModelObservation) error` 须写入原任务的私有可追加观察。观察只有 Private 字段，不设置 Partial、Interrupted、Problem 或 Outcome。根应允许已收到的私有事实在断连／取消后仍落盘；即使观察投影失败，本组件也保留本地原件和回执。

`Recover` 没有 URL 参数、不调用下载器、不调用模型，也不获得 live claim。只有完整且从未发起资源登记的本地原件，才能在重新授权后首次 Put；一旦 `publication_started` 已落盘，任何回执不明只能通过资源提供方 Content 读取核对，绝不再 Put。崩溃恰好发生在标记之后、真实 Put 之前也保守停留在该状态，不猜测未发生副作用。

存储流程如下：

1. 初始化必须创建一个全新目录，已有空目录也不收养。Open 只接受已注册、0700 私有目录；同时持有 `os.Root` 与 Kit `privatefile.Directory`，用私有 marker 文件的 inode 核对两个锚定句柄，后续根替换／marker 改变即拒绝。它们不会跟随相对原件软链，也不通过递归删除清理任何内容。
2. 写入精确 task/application/root/URL 摘要绑定的 intent，再以 0600、EXCL 创建 `<task UUID>.media`。这个相对 token 和确定的资源 UUID5 在下载前写入私有观察。生产下载只使用 `videoprovider.DownloadResult` 的受控公网 HTTPS 能力；不把模型凭据传给结果 URL。
3. 部分字节、完整字节和每次实际下载回执都保留。下载后 fsync 并关闭写 FD，再用独立的 NOFOLLOW 读 FD 检查格式、完整 SHA256、长度、权限及文件版本。未能完整确认的阶段保持 `downloading`／`partial`，不会因为原件存在或看起来像视频而自动升级。
4. 完整媒体固定使用 `resources.MaxBytes` 的 256 MiB 限制；确定 ID 为 `uuid.NewSHA1(uuid.NameSpaceURL, "fpl-core/model-video-result/v1/" + taskID)`。新资源名称按 Source 使用 `generated.` 加 MIME 子类型（如 `generated.quicktime`），不来自供应商 URL。名称策略持久记录；旧 Go 回执维持原名称，禁止为改名重放 Put。元数据包括完整 SHA、MIME、字节数及应用归属。
5. 先 fsync 私有完整记录并 Observe，再重新授权。若资源库已存在该 ID，必须核对全部元数据和实际内容，不能借用别的应用或冲突原件。首次 Put 前先持久化 `publication_started` 并 Observe。传给资源库的 reader 在 EOF 时再次验证完整 hash、文件版本和 fresh 授权，避免“先 hash、再不受检地重读”留下变更窗口。
6. Put 无论成功还是报回执不明，都由 Content 和完整字节 SHA 核对真实回执。确认后再持久化本地 `published` 从属记录、Observe，并在返回前重新检查授权。晚撤权返回零 Resource 和错误，保留私有原件／真实回执；不公开 partial 结果，不假造成功。

文件回执最大 128 KiB，远低于 ModelObservation 的 2 MiB 单条限制；媒体不内联。`downloading`、`partial`、`complete`、`publication_started`、`published` 只是结果暂存阶段，不是第二套任务状态。任何阶段均不自动删除原件，尤其不会删除唯一原件、来源不明文件或替换后的目录。普通 fmt/JSON 不会展开 Stager 的私有根。

测试使用实际 `resources.Library`／TaskStore 和合成下载注入，验证重启后本地恢复、观察失败、部分数据、资源登记回执不明、晚撤权、原件读取中变化、外应用冲突、软链／损坏回执／替换根、跨实例竞争及并行任务。网络下载本身由 `videoprovider` 的真实本地 TLS httptest 覆盖，包括 DNS/IP pin、证书、跳转、断流、取消及大小边界。这些证据不代表生产公网模型或正式账号数据已经跑通，也不解除视频 Driver、账户全量迁入或最终交付的验收阻塞。
