# Integrations 账号冻结计划与事务回执

这是维护级内部端口，不是 HTTP 创建/导入 API。先完成
[全 Source 加密维护归档](source_import_archive.md)，再对每个真实账号执行独立迁入。

1. 对已打开、原 v1 schema 正确且八张业务表空的明确 staging 根，显式调用
   `Store.InitializeSourceImport(ctx, CheckStaging)`。它只 EXCL 创建固定
   `go_source_integration_import_v1` receipt 表，并核对精确 DDL；原
   `integration_migrations` v1 和来源十条 SQL 不改。重复空初始化可核对；完成后的重复
   `Import` 直接使用普通 `Open`，不重新初始化非空目标。普通 `Open/Check` 从不造此表。
2. `SourceAccountImporter{Store, Reader, Archive}.Import(ctx, request)` 必须有真实成员
   verifier、同 manifest SourceCredentials、个人 Cipher、目标 `CheckStaging`，以及当前
   维护授权仍有效的 opaque archive receipt。维护 Root 与账号 Store Root 必须独立。
   `CheckStaging` 核账号映射、profile/key 域、停服和迁入屏障；首次未使用/重复同源的实际
   业务行检查由组件完成，不能因 Models 等其他组件已迁入就覆盖数据或解除激活。
3. 在任何随机目标加密前，先按 source revision、manifest/DB/identity/config SHA、来源
   owner、目标账号和目标 key 域查私有 frozen intent。存在时只核原件，不再 Plan、解密
   Source 或重新随机加密。未知、缺失、损坏和异 scope 的 intent 均拒绝收养/覆盖。
4. 首次 Plan 通过真实只读 Reader 全过程后，冻结七表 target-encrypted 完整行及原行
   指纹、完整选择/计划 SHA 和维护 archive SHA。intent 以个人 Cipher 的认证封条绑定
   全部 body，再通过 held root/child FD、0600 EXCL 文件和 fsync 保留到
   `.source-integration-account-v1/frozen/intent.json`。不落其他 owner 的原文或机器秘密。
5. 没有 Skill 版本时，七表行和唯一完成 receipt 在同一账号 SQLite 事务写入。每条
   INSERT 要求 RowsAffected==1，所有列/表集合精确重读；无 Source 的
   `integration_transfer_receipts` 始终为空。原 UUID、revision、状态、disabled、JSON
   大整数/`1.0`、有效 DATETIME 的原 SQL TEXT 字节均保留，不经过 Create/Save 补默认。

返回 `staged` 仅说明此组件七表/receipt 已确认，不激活账号、不启动 MCP/外部服务或
恢复历史任务。提交后授权撤销仍返回已知组件 receipt 并带 error，不能据此对外放行。

普通 `Import` 存在 Skill 版本时返回 `prepared_blocked`：`planned_rows` 描述冻结计划，`rows=0`；
八张业务表和完成 receipt 都为空，也不创建假版本原件目录。必须下一批先核批准 manifest
的原 owner/skill/version 文件闭包、完整 SHA/bytes 和私有 EXCL 原件复制，才能增加明确
文件 capability 后本地补交。旧绝对 storage_path 与源 ZIP content SHA 不等同于文件授权
或展开目录校验；它们不能绕过该屏障。

显式停机迁入现使用 `ImportWithSkillOriginals`。它从批准清单建立原账号各版本的文件
闭包，核对每文件字节、完整 SHA、版本文件数和展开总量；拒绝链接、未知路径、缺失
原件及未被原冻结计划认领的目标目录。目标使用私有 held FD、EXCL 和 fsync；同源重试
只核原冻结计划及相同字节。原件确认后，七表行和完成 receipt 在同一事务写入。

`PublishSourceImport` 另行签封组件发布证明；启动通过 `VerifySourceImportPublication`
核对原账号、来源与目标密钥域、冻结 intent 和同库完成 receipt。日常合法编辑不与冻结
原行逐条比较。此发布仅开放对应账号的原生 Integrations 范围，不解除整账号迁入屏障，
不启动 MCP、Skill 脚本或历史任务。公开停机 CLI 为 `stage-integrations --request`。

SQL 失败或未知 COMMIT 均保留原 frozen intent；重启仅核实际完成 receipt 与原冻结密文。
receipt 已确认但实际行漂移会阻塞，不以覆盖旧行“修复”。原事务未提交且目标仍空时可
精确补本地 SQL，SourceCredentials 已关闭或 Source 路径不可读也不会重开 Source。
这不是付费重放，整个接口没有执行许可。未确认提交的 `rows=0`，不把 planned 数计为
实际已迁行；保留状态让上层维护协调器决定下一步。

测试用真实原 schema 和 SQLite：两账号/零配置账号、公开目标目录读取、原参数精度、
正常 DATETIME（曾复现 driver 自动转 time.Time 后拒读，现用 SQL CASE 保留原 TEXT）、
禁覆盖/改 key/伪造 intent、IGNORE/rewrite/额外行、真实 TEMP deferred-FK COMMIT 未确认、
关库重启且关闭 Source 密钥/删除合成 Source DB 后的仅本地补交、8 并发单 intent/receipt、
晚撤权、Skill 原件闭包及组件发布均通过。已在用户授权的本地停机候选核验 43 个 Skill、
51 个版本及 1,018 个版本文件，另有 2 个外部连接；另一原账号无集成配置。
该验证不代表其他 Core 历史已映射到界面，也不包含正式安装或外部执行。
