# 剪辑工程包与项目原件收口

`apphost/assets` 的 `StageVideoArchive`、`SealVideoArchive`、`SettleVideoArchive`、`InspectVideoArchive` 复用既有 `asset_video_archive_batches/files` 原表及不可变描述摘要。调用方持有业务提交决定；公共组件只暂存、核对和发布本账号的精确原件组，不读剪辑私有数据库。

Stage 接收受限普通 FD，保留原始 SHA、长度、文件名与展示名。Seal 固定有序清单和目标项目，未 seal／未提交的素材不可见。Settle publish 只接受准确清单摘要；明确 abort 只删除本批未发布的已知原件。已发布及未知结果保持，所有应变更一行的 SQL 都检查实际影响数量。

`CheckVideoProjectRemoval` 与 `FinalizeVideoProjectRemoval` 分别在业务删除决定前后核验：同账号、已登记的视频项目、无外部引用／未决准备、项目和时间线投影确为对应删除版本，才排队删除本项目原件。`VideoProjectFolder` 仅把已登记有效项目映射到自身私有存储目录，调用方另行核验本机授权；不接受任意路径。

实际 Core 资产全包 race 通过，包含工程包暂存不可见、清单变化、发布回执、晚授权撤销、回滚、SQL IGNORE 与重读。剪辑实际工程包、删除、正常重启的组合验收由提供方 [迁移报告](../../video-editor/.agent-workbench/requirements/%E8%BF%9B%E8%A1%8C%E4%B8%AD/go-remaining-migration.md) 维护。未据此宣称正式安装或生产容量通过。
