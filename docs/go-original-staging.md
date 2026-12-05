# Go 原件准备与提供方发布

`apphost/assets.Store.PrepareOriginal` 为已有且校验通过的本应用 Assets 存储准备原件，不创建业务行、任务或应用请求回执。提供方仍拥有自己的 SQL 事务、修订与授权；共享组件只核对原件及其放置事实，不读取其他应用数据库。

## API 与顺序

```go
stage, err := store.PrepareOriginal(ctx, assets.OriginalRequest{
    Owner: owner, RequestID: requestID,
    Filename: filename, MIME: mime, SHA256: sha,
    ByteSize: exactBytes, MaxBytes: permittedMaximum,
    Placement: assets.Asset{VideoProjectID: sql.NullString{
        String: projectID, Valid: true,
    }},
}, sourceFile)
```

成功后调用方 `defer stage.Close()`，读取 `stage.Record()`，在本应用已经校验的 Assets 库事务中写 `visual_assets` 及本应用原有请求回执。显式 SQL 成功后调用 `stage.Committed(ctx)`；只有明确回滚/并发输家才调用 `stage.DiscardKnownRollback(ctx)`。提交结果未知时两者都不调用，保留原件、任务及私有 stage 证据，按本应用原请求核对。

`Placement` 只接现有 ProjectID、GalgameProjectID、VideoProjectID、MotionProjectID、FolderID 选择器；项目只能选一个，Owner 独立显式提供。组件按现有 StorageVersion 2 的 `candidate` 布局保存，不增加应用 DTO 或 SQL 表。原件描述中默认显示名为原文件名；显示名、修订与时间戳仍归提供方业务，提交确认绑定的是不可变原件字段与项目/目录范围。

每次准备都随机产生独占 asset ID、storage key 与 stage lease，不按 request ID 共用物理文件。同请求幂等由提供方自己的请求回执决定；并发输家只能清理自己的 lease，不能借 request ID 删除赢家。

## 文件与证据

输入必须为普通文件描述符，长度与显式 ByteSize 相同；明确 MaxBytes 约束格式与大小，拒绝溢出。格式复用 Kit `ValidateOriginalReader`。ReaderAt 和分段复制保留调用方文件 offset，不把大原件整体载入内存，也不关闭来源 FD；受既有 2/50 MiB 格式上限约束的 SVG/GLB 仍使用原有完整格式校验。完整 SHA-256、精确字节数及来源前后 inode/大小/模式/mtime/ctime 都核对；即使改动后恢复字节与 mtime，来源版本变化仍拒绝。SVG 等需要规范化的原件不在此入口静默改写。

目标目录通过 NOFOLLOW 的持有 FD 逐级锚定。准备只在此前不存在的随机叶子发布；返回前核对规范位置与完整原件。私有 `.go-original-stages-v1/<lease>.json` 为 0600，记录 Go-owned preparing/prepared、输入摘要、原件描述和放置范围，不包含来源绝对路径或凭据。准备中无法确认发布的失败保留原件与证据；确定发生在发布检查前的取消/拒绝只回收自己的临时工作及 marker。`Close` 仅关闭持有 FD，从不自动 unlink。

## 明确收口

- `DiscardKnownRollback` 先查询当前 Assets 库：任何已发布 ID 或 storage key 都禁止删除，数据库不可用也保留。先核对本次 marker 的描述符与完整内容，缺失/被改写/被替换的证据不允许删除仍在的原件；仅两者都已缺失时可确认已知清理的幂等完成。随后通过 Kit `Directory.RemoveFile` 将本 lease 的普通文件独占隔离，两次核对实际 FD 身份与完整摘要后才 unlink；父路径替换不会把清理指向其他文件。原件清理后仅移除确切绑定的 marker。
- `Committed` 核对当前 owner 的已发布行、不可变元数据/放置、规范路径、持有 FD 和完整 SHA；长读取后重查发布字段，只有一致才清 marker，绝不删除原件。

这些方法不扫描或收养未知旧目录、未知 stage 或其他服务的回执。未知提交不是清理授权，也不会触发重新渲染或再次调用模型。准备和收口的方法受本次私有对象生命周期限定，没有按公开 ID 重新领取删除权限的接口。

## 验证范围

实际普通文件与原 Assets 表测试覆盖：offset 保留、不写业务行、完整发布后内容、257 MiB 合法静音 WAV 的流式 SHA/末段、8 个同请求独占 lease、并发输家不删赢家、数据库不可用、已发布 ID/key 别名拒删、元数据/内容/marker 篡改、Close 保留、源字节/ctime 变化、符号链接/父目录替换及准备中取消。所有数据均为隔离合成文件，0 模型调用，不访问冻结业务原件。

Apple Silicon macOS 为本轮实际验证平台；Linux arm64 分支已交叉编译，尚未实际运行；其他平台尚不提供这一保证。此组件通过不代表提供方的实际导出、数据库发布回执与正式安装已整体验收，后者由各应用组合验证。
