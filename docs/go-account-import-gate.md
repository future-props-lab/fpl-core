# 完整账号迁入屏障

本组件只阻止提前运行，不宣称完整迁入完成。身份库事务成功或 `identity_go_snapshot_imports` 回执存在，不能证明目录、凭据、会话、任务历史、资源与各应用业务已经迁入。

## 当前入口与落盘顺序

- `tenants.Manager.BeginSourceImport(ctx, identitySourceSHA)`：调用方已经持有 Core lifecycle 锁的离线入口；自身只持 Manager 锁与私有目录发布锁，不重复取得 lifecycle 锁。拒绝已有打开 runtime 的 Manager。相同来源重试幂等，不同来源、损坏记录或未知状态拒绝。
- `tenants.CheckSourceImportGate(root)`：只读、不取得 lifecycle 锁；检测 `provisioning/source-import.json`。存在有效记录返回 `source_import_pending`，记录不可核验返回 `source_import_invalid`。记录只有 schema 1、kind `source-import`、state `preparing` 和规范完整来源 SHA。
- `PrepareMigration`：检查账号与已有 profile 归属后，必须通过已经持有 Manager 锁的私有 begin helper。新 profile 写入前先原子发布并 fsync 屏障，因此直接调用也无法绕过。
- `importIdentity`：现有 root lifecycle 锁内，完成目标/空实例/来源凭据的只读预检后，在写入身份凭据密钥与准备账号前落屏障。身份事务失败也保留屏障；事务成功或重试读取旧身份回执都不解除它。
- `serve`：取得 root lifecycle 锁后、打开 code-agent runtime 或监听之前检查全局屏障。
- `Manager.Open`：在缓存命中与任何存储打开、任务恢复、原生队列恢复之前检查全局屏障及账号准备记录。规范来源 SHA 的 `prepared` 和历史 `ready` 都阻止打开；普通 Prepare 的空来源以及 `PrepareFirstAdmin` 的 `first-admin` 来源保持既有行为。

没有 Release API，没有自动删除屏障，没有将 `preparing` 改成完成的入口。CLI 失败后不能通过手工删标记恢复服务；须继续同一已批准来源的维护流程。

## 后续原子发布边界

多个 SQLite 与不同应用根无法用一条 SQLite 事务同时提交。后续发布应采用“各提供方完成持久化、最后一次原子公布可用性”的方式：

1. 在持久屏障和离线生命周期锁保护下，固定完整来源清单、账号集合、必需组件及每个组件的 owner、来源摘要、转换版本与目标位置。身份回执只算其中一项。
2. 各提供方使用独立 staging 或自身事务持久化业务与组件回执。目录 config、重加密凭据和目录回执应在同一目标事务提交；文件资源先持久化再提交引用。未知旧任务只保留为历史，不获得新的 Go 执行归属。
3. 只读核验全部必需组件及账号引用闭包；空账号、零模型或 Harness 成功不能代替其余组件。将账号准备记录的最终状态与组件摘要持久化，但全局屏障仍生效。
4. 所有组件、回执与文件完成 fsync 后，最后原子发布完整可用性记录。这是对服务的可见性提交点，不是跨库物理原子事务。发布前崩溃继续被拦；发布后仍须校验记录绑定的组件，不能只信一个 `complete=true`。

上述完成记录格式与解除逻辑尚未实现，本版本明确拒绝未知完成状态。不得预先以身份回执生成完整账号完成证明。

## 兼容与验证范围

合成测试覆盖：屏障落盘后但 profile 未准备时中断、缺失 profile 的部分准备、同来源重试、不同来源与损坏/重复字段拒绝、缓存 tenant 不绕过、历史 SHA ready 仍被拦、普通注册及首次管理员正常打开、调用方持 lifecycle 锁时不重入，以及取消与错误收养不制造屏障。

旧版本若已经同时丢失全局记录和账号准备记录中的来源 SHA，正式 `serve` 仍会只读核验 `identity_go_snapshot_imports`：完整发布证明尚未实现时，任一身份迁入回执都会拒绝启动；损坏回执也不会按空库处理。启动不补写 marker。当前 CLI 对完成身份回执的同来源重试可补建持久屏障。

本批不读取真实密钥、不执行真实来源迁入、不发布完整账号、不自动恢复任何旧任务。
