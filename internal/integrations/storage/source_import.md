# Integrations 来源迁入：只读计划

本叶组件固定 Source 提交 `ef9839797833729c62b7e01eadba1ae323ec03dd`，从其真实
Python migration 常量提取 10 项原 SQL，不修改其字节或 ledger。固定数据库路径为
`.runtime/independent-services/targets/integrations/service.db`。

完整全账号维护归档现由独立的 [SourceMaintenanceArchive](source_import_archive.md) 提供；
本页描述的账号计划仍须它及后续 Skill 原件/SQL 回执，不能把单项归档当账号完成。
现已增加[冻结 intent/同库 SQL 回执](source_import_apply.md)；有 Skill 版本但尚未核文件时
仍明确阻塞，不写账号完成状态。

这与当前账号目标 `integrations.sqlite3` 的 8 张表 / `integration_migrations` v1 不同。
来源有 19 张业务表及 `_fpl_service_schema`；共同表只有七张。目标新增的
`integration_transfer_receipts` 不能用旧 import receipts 伪造。来源独有的 12 张业务表、
全部未知表/global 行和原迁移登记仍须整份维护归档，不复制为一个账号的可执行记录。

`SourceAccountReader.Plan(ctx, SourceReadRequest)` 使用 `sourcebusiness.Reader` 的批准
manifest / DB 完整 SHA、固定来源路径、NOFOLLOW held FD、私有 read-only scratch、最终
Source 复验。正常 Source 不用 SQLite 打开，不迁移或改写。来源 ledger、表列、FK 都与
精确 Source registry 比较，并检查 integrity / FK；schema 漂移不当作“空库”兼容。

调用方必须注入 `SourceMemberVerifier`、同 manifest 的 `SourceCredentials`、个人目标
Cipher、`CheckStaging`。已实现的 `catalog.SourceSnapshot.VerifySourceMember` 只认真实
reader attestation、同 manifest/identity SHA 与来源账号成员；普通 JSON 和零值不成立。
`CheckStaging` 仍须另核目标账号映射、profile/key 域、停服和完整迁入屏障，在读取前后
执行。这里不直接依赖 catalog、identity、Tenant、HTTP 或普通用户请求对象。

账号选择保留原 ID / revision / 时间 / 状态 / enabled / 默认版本 / 最新版本和 JSON 原文。
五张表的 `owner_user_id` 从明确 SourceOwner 映射为该独立目标库的 `local-owner`：
Tool API、MCP server、Skill、check、external connection。MCP tools 与 Skill versions 只
经属于该 SourceOwner 的父表 join 选择；其他账号不会混入。

四个来源密文列分别解密后用目标 Cipher 重加密并验证明文等价：Tool API secret、MCP
bearer、MCP environment、external secret。空密文仍空。MCP 来源没有 cwd、timeout、header
keys / ciphertext，仅为这四个缺失字段补目标兼容值 `""` / `30000` / `[]` / `""`；不修剪原
参数或启用值，不启动 MCP 命令或调用 URL。

Skill 版本原 `storage_path` 不提供访问权限。计划只推导目标
`accounts/local-owner/integrations/skills/<原 skill ID>/<原版本>`，并保完整 Source 行指纹。
原 `content_sha256` 是原 ZIP 内容事实，不能替换成展开目录摘要。**本批不读 Skill 文件**；
后续须从批准 manifest 和 Source owner/version 规范路径建立每文件 SHA/bytes 闭包，再
通过私有 EXCL 复制。跨 owner、链接、未知路径或缺失版本不能借绝对 storage_path 兜底。

私有 `SourcePlan` 禁止 JSON 反序列化/序列化并隐藏日志格式，`Close` 撤销所有副本。
输入指纹绑定完整 source / owner / target key 域和原 Source 行摘要，与随机目标密文独立；
计划摘要仅含匿名计数和摘要。原 JSON 文本保留大整数、`1.0` 和未知合法字段，非法 UTF-8
的可读投影拒绝，不能由 JSON 编码器静默替换原字节。SQL 预先核单行 4MiB、投影总计
64MiB，避免 driver 分配未受限大 cell；超过范围保留来源、阻塞此计划，不截断历史。

`requires_maintenance_archive` 始终为 true，存在 Skill versions 时
`requires_skill_originals` 为 true。这是依赖清单，不是已归档/已复制回执。该批没有目标
SQL apply、文件复制、unknown COMMIT 恢复、账号激活或执行入口；后续固定事务及冻结
target-encrypted intent 必须先核维护归档/Skill 原件，重复只读原 intent/receipt，不再加密
或 stage。历史 queued / unknown / observation 不会变成新的 Go ownership 或重放授权。

合成测试使用真实 10 项 SQL 建库，覆盖两账号隔离、真实来源与目标 schema 互拒、secret
换域、参数精度/原文、disabled、未知/global BLOB 历史、读前后身份/staging撤销、源漂移、
schema/ledger 漂移、UTF-8 损坏、缺版本、取消、并发和 0500/0400 来源不变。未读取真实
冻结数据库、Skill 原件、密钥或正式目标。
