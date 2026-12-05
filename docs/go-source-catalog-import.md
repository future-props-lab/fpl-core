# 来源模型目录的离线迁入

`catalog.SourceCatalogImporter.Import` 只负责模型目录组件落入明确的目标账号 staging。
它要求 `ReadLegacySnapshot` 的私有 reader attestation、同 manifest 的
`sourceimport.ReadCredentials`、目标账号 Cipher，以及必需的 `CheckStaging`。
不能从 summary、普通 JSON 或公开创建 API 重建此来源授权。

`CheckStaging` 的装配方须确认完整账号迁入屏障仍在、目标 profile/account 与传入绑定一致、
没有运行中的服务，并核对目标密钥文件的 `SourceImportDomain`。该检查在准备和提交前后
执行。本组件不打开身份库、修改 Tenant 或解除任何激活屏障。

沿用 `PlanLegacyImport` 的原始 UUID、顺序、defaults、revision、Source 扩展元数据及目标
密钥重加密；数字开头 UUID 不经过交互式 Create/Save 改写。retired 配置与凭据仅进入
独立私有只读 archive，不恢复为可执行连接。当前 driver 未完成不会删除原 enabled 字段。

首次随机加密前，导入器先按完整 Source/owner/selection/target-key-domain 查询既有 intent。
`taskstore.ImportConfigsOnce` 只允许此组件的固定 catalog/connections/defaults、Source UUID
凭据键和保留 archive/receipt，不是任意 config 写 API。它通过 rooted FD 在新私有组件内
冻结 0600 完整计划，EXCL 发布目录；原 revision 配置、archive 和完成回执同事务写入并
逐行及完整集合重读。已有业务、未知目录、缺失/损坏 intent、不同来源或目标域均拒绝。

SQL 回滚或未知 COMMIT 后仍保留已加密 intent。重启只核原 intent/receipt并补本地事务，
不重新解密来源或替换随机密文。normal Open 不执行迁入，不初始化缺失组件，不提交任务、
调用网络或启用本地模型。返回 `staged` 只表示此组件已落库，不代表账号可以使用。

测试使用合成 Models/Identity/config manifest 和独立目标根，覆盖真实 reader 与重加密、
retired、中文和大整数、回滚/IGNORE/rewrite/未知 COMMIT、重启、并发、staging 撤销与异 key。
此组件不包含 Models 的任务、资源、日志、原生安装历史或其他公共配置；它们仍需各自的
完整迁入闭包，不能由模型目录组件回执代替。
