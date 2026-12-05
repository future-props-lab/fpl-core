# 冻结 Assets 元数据与账号闭包计划

此组件生成私有计划，不复制原件、不写目标库、不创建资产 ID/owner 映射或新任务，也不解除完整账号迁入屏障。原件摘要仅来自已批准 manifest，本批没有读取原件来重新验证它们。

## 入口与可信边界

`sourceimport.ReadAssetsSnapshot(ctx, AssetsReadRequest)` 要求批准记录中的 manifest、Identity DB、Assets DB 完整 SHA-256 和字节数，固定来源 revision `ef9839797833729c62b7e01eadba1ae323ec03dd`。两库位于冻结根 `.runtime/independent-services/targets/{identity,assets}/service.db`。

读取器复用逐层 `openat/NOFOLLOW`、held FD 和 inode/size/mode/mtime/ctime 前后核验。它流式校验并复制两库到独占 0700 临时目录中的 0600 文件，只对绑定副本使用 immutable/read-only SQLite。源路径和批准 manifest 中的非空 WAL/journal 均拒绝，不 checkpoint 来源。调用者须提供已存在的 0700 TempDir，并在使用后调用 `AssetsSnapshot.Close()`。完整来源值仅保留在这些私有副本中，Snapshot/Plan 共享可撤销能力；不使用全库行内存副本。

原 21 条 ledger 已逐项与 v0001–v0021 原 SQL 常量的 SHA 对照；生产读取固定这 21 条及 35 张业务表加 ledger 的原 DDL/列，不执行来源迁移脚本。Identity users 结构和账号集合一起核验，两库 integrity/FK 必须通过。已知表漂移拒绝；未知额外表的 schema 与全部行留在私有全局 snapshot，增加隔离归档阻塞，不进入单账号计划。

显式上限：manifest 64 MiB/250,000 文件项/10,000 symlink 项（路径最长 4,096 字节）；每库 2 GiB；256 表/每表 256 列；累计 500,000 行/2,000,000 cells；单 cell 16 MiB、单行 32 MiB。原值逐行扫描/TypedCell 校验和摘要，流式原值总量上限为 2 GiB；256 MiB 预算保留为驻留 manifest、短路由索引和计划选择索引的保守计费上限，而不是把超过 256 MiB 的历史 JSON 同时放入内存。路由索引单值最多 4,096 字节；计划开始前预估其索引空间，超限拒绝。SQL 在向 Go 提取行前检查行/cell 预算，不返回截断快照。单行编码、SQLite 和解析器另有有界临时开销；这里不是进程 RSS 的精确承诺。JSON 按 token 遍历，不构建完整对象树；深度 40、50 万 value token/10 万对象 key 上限，超限原值仍完整留存并增加历史 JSON review blocker。

## 保留与筛选

有 rowid 的表同时保留来源 rowid（不是新运行 ID）；WITHOUT ROWID 表保留原主键列。每个 SQLite cell 保留原类型：NULL、十进制 int64、IEEE-754 real bits、原始 TEXT 字节和 BLOB。TEXT/BLOB 使用私有 base64 表示，包含非法 UTF-8 的历史内容也不会被 JSON 编码替换。原 JSON 列保存其原文本，不删未知字段，不经 float64 重写整数。

`PlanAssetsImport(ctx, snapshot, AssetsPlanRequest{OwnerID})` 从此账号的全部已知表行出发，包括所有资产、空文件夹、已删除 reference sets、全部历史 intents/results、current/prepared pins、project links、删除/去重回执、archive/upload stages 与输出历史。没有当前 pin 的资产仍然入计划；未知表或其他账号行不会被塞入此账号计划。

项目列、reference service、历史 JSON 中匹配既有资产 ID 的保守边只形成候选归属。文件夹祖先、跨账号关系、服务冲突会检查并阻塞；不根据文件名或空 pin 推断业务 owner。单应用候选、跨应用共享、延后组件只读归档和不可归属资产分别保留。没有项目归属的公共库需要明确政策，不自动复制到各应用或直接认作 Core 新可写事实。

原件使用原 storage_version/项目列/owner 推导路径并与批准 manifest 的 bytes/SHA 关联；超过普通上传 256 MiB 限制的文件不转码、不截断。该账号 Assets 目录中不在当前 visual_assets 表内的 manifest 文件及 symlink 事实也保留为待核验历史，避免漏掉暂存、删除与归档原件。关联不表示本次已经打开、验证或复制文件。

## 输出与未完成项

Snapshot 禁止 JSON/text 导出，fmt 始终脱敏。Plan 的 JSON/Summary 只有计数、来源及计划摘要和固定 blocker；没有账号 ID、文件名、storage key 或原业务正文。计划内部只保留原表/rowid/完整 TypedCell SHA、短归属字段、候选与文件清单选择；完整事实通过仍有效的私有只读 SQLite 能力保留，unknown 表只在全局副本中。每次计划逐行重核完整值的 SHA，计划摘要使用 `assets-plan-v2`。这不是一份新的运行事实库。

`Close()` 与并发计划使用共享读写锁，撤销所有复制出的 Snapshot/Plan。关闭、丢失、替换或改写私有副本后，Summary 返回 `valid:false` 与明确阻塞，计数和计划摘要不再作为有效证明；再次规划失败。清理仅通过持有的目录 FD 和原创建文件 FD 核验并删除本次拥有的副本；未知替换或内容变化保留并返回错误，不递归删除目录。清理过程只重核私有 DB，不打开任何原件。

固定保留 `provider_business_closure_unverified`、`original_file_bytes_unverified`、`account_full_import_gate_required`。Assets DB 不能单独证明四工坊的全部项目/修订/模板/社区历史；后续各提供方必须补业务根闭包核验。跨应用共享、未知表、归属不明、孤立原件和延后组件继续明确阻塞。旧 unknown/queued/prepared 状态原样保存，不注册执行器、不建立 Go lease，也不重新提交。

验证只使用合成原结构数据库与清单；涵盖全部 schema/ledger、精确数字/文本/BLOB、未知全局表隔离、无 pin/已删历史/共享/大文件/暂存、跨账号关系、路径逃逸、取消与资源限额。新增 260 MiB 以上合成历史库、驻留 heap 观测、关闭/复制能力撤销、私有 DB 删除/改写/替换、目录替换、并发关闭与 WITHOUT ROWID 保留测试。没有真实来源迁入完成声明。
