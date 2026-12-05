# 模型目录历史转换与冻结计划

这是完整来源迁入的一个前置组件：只转换目录并生成待核验计划，不写账号数据库，不建立或恢复任务，不读取真实配置密钥，也不把账号标记为准备完成。

## 已实现接口

`internal/catalog/legacy_import*.go` 提供：

- `DecodeLegacySnapshot(raw) (SourceSnapshot, error)`：严格解析来源目录 DTO。只接收供应商、连接、模型、目录修订与账号默认项五张表；未知字段、重复 JSON 键、缺失必填字段、未知账号、跨账号关系、损坏或未知 ledger 均拒绝。原任务、运行、审计等不是此 DTO 的输入，不能夹带到执行队列。
- `PlanLegacyImport(ctx, snapshot, ownerID, source LegacyDecrypter, target *secrets.Cipher)`：选择一个已声明账号，保留原 UUID、disabled、默认项、中文、协议字段、排序、时间和原修订；只解密选中账号的凭据，再由真实目标 Fernet cipher 重加密并往返核验。源 key 不进入参数，源解密端口只需 `Decrypt(string) (string,error)`。
- `plan.Summary()` / JSON：只返回状态、范围、来源摘要、账号摘要、计数和阻塞原因；不含账号 ID、目录正文、密文或明文。
- `plan.Document()`：返回无凭据的脱离计划副本，修改它不会影响冻结结果。
- `plan.WritePrivate(ctx,path)`：在已有私有目录内独占发布0600计划文件，不覆盖已有目标；文件只包含目标密钥保护的凭据。它是 `planned` 工件，不是导入完成回执。摘要 `PlanSHA256` 绑定完整私有字节，`SelectionSHA256` 绑定转换版本、原快照字节与账号选择。重新加密具有随机性，重新生成工件可能有不同 PlanSHA256，不能凭 SelectionSHA256 当作完成回执。

## 来源 DTO 与可信边界

外层字段固定为 `format_version=1`、`source`、`ledger`、`table_columns`、`account_ids`，以及数组 `model_suppliers/model_providers/model_entries/model_catalog_state/model_account_defaults`。数组中每行必须具备对应来源表的全部列。SQL BOOL 须投影为 JSON bool，JSON 列须为其实际 JSON 值；nullable 字段仅为模板与供应商引用。整数用 int64 读取，不经过 float64。

`source` 必须声明 manifest、Models DB、Identity DB 的 SHA256，以及 `service=models`、`schema_version=22` 和来源 revision `ef9839797833729c62b7e01eadba1ae323ec03dd`。`LegacyModelsLedger()` 与 `LegacyModelsColumns()` 返回独立元数据副本，便于来源读取器逐项比较；不能直接拿这些预期值代替实际数据库观测。

22条 ledger 的 ID/checksum 来自冻结提供方；建立组件时已将每项与该 revision 的 `backend/studio/apps/model_service/storage/migrations/versions/v0001.py` 至 `v0022.py` 原 SQL 字符串 SHA256 对照。原 SQL 未改写、未执行。这一版本只支持该已核来源 schema，未来来源须显式扩展。

`DecodeLegacySnapshot` 仅验证 DTO 声明并保留 `source_reader_attestation_required`。`ReadLegacySnapshot` 根据批准记录核对 manifest、Identity 与 Models 三文件的完整摘要和大小，持有 NOFOLLOW FD 验证并复制到私有临时目录，只读检查原 DDL、22 条 ledger、完整性/FK 与账号范围；只有实际成功的 reader 才能附加不可通过 JSON 伪造的私有证明并解除该阻塞。账号整体迁入仍保留 `account_full_import_gate_required`，这三文件的证明不代表完整资源 bundle 或目标账号已经可用。后续来源读取器必须验证批准 manifest、文件归属与快照不可变性，账号 stager 必须确认目标空且仍在全量迁入屏障内，再将目录、连接、默认项、凭据及其完成回执在同一事务发布；本组件没有伪造这些证明或增加 TaskStore 持久化端口。

来源当前 schema 没有单独的 `protocol_parameters` 列；kind/base_url/capabilities/categories 原样保留，不虚构新列。已知时间、排序、owner与原状态元数据保留在目录扩展字段中，其中 source_catalog_state/source_account_defaults 为不可变导入证据；活动目录仍只有一份可变事实。未知行字段不会静默丢失，而是拒绝转换。

## 原 ID 与普通编辑兼容

来源连接使用规范小写 UUID，部分以数字开头。普通 `Catalog.Save` 原本仅允许以字母开头的安全 ID；`Mutate` 和 `SetDefaults` 都会调用它，因此仅绕过创建接口导入仍会导致后续编辑失败。

目前只在 Save 的 ID 校验增加规范 UUID 分支：`uuid.Parse` 成功且 `parsed.String()==input`。原安全 ID 规则保持；额外分支不接受任意数字 ID、紧凑 UUID、URN、括号、大小写别名或带路径的 ID。原 model UUID 不需要改写。回归已覆盖来源目录读取、连接改名、模型改名和默认项关联保留。

其他现有编辑约束没有放宽。来源协议/能力/类别尚不支持、端点会被现有规则改写、默认模型已停用或本地运行环境未核验时，计划保留原值并增加对应 blocker。不能删掉原默认项、换 ID、启用旧连接或改 URL 以制造成功。目录原始空 categories 保留；运行时旧规则的推导类别、安装可用性仍由后续兼容工作处理，不在离线迁入计划里猜测 ready。

## 验证范围

合成测试覆盖：以数字开头的原 UUID、两账号选择与跨账号父子/default拒绝、disabled默认值、中文、超过2^53的排序和revision、未知/重复/null/缺失字段、坏schema/ledger、源坏key/密文、目标nil/无效cipher、加密错误脱敏、私有计划权限与拒绝覆盖、计划并发读取及取消。包含旧 `unknown` native jobs 的扩展输入明确拒绝；组件没有执行/队列/TaskStore写入依赖。

另从原提供方 AST 仅提取 `supplier_out/_provider_out/_model_out/_default_categories` 纯函数，以3连接、6模型、角色模板字段、disabled、中文及大整数排序构造独立对照向量。它核验目录公共字段子集；不代表完整模型业务或运行时类别/安装投影已验收。

本批未执行真实模型、未修改冻结来源、未使用真实key、未写实际账号。真实全量迁入、任务/资源历史、本地模型安装及账号原子发布仍由各提供方后续完成。

实际批准冻结快照的只读探针已成功核对这三文件：2账号、10供应商、22连接、73模型；没有读取来源密钥、解密凭据或写正式目标。匿名计数证据位于组合工作区忽略目录 `.local/go-migration-audit/real-reader-report.json`，不把数据读取验证当成迁入完成。
