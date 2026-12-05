# Integrations 全事实维护归档

`SourceMaintenanceArchive{Root, Cipher, CheckMaintenance}.Write(ctx, reader, request)`
在账号迁入前保存一份**全 owner** 私有历史。它使用真实来源 10 项 registry 和已批准
`sourcebusiness.Reader`；`reader` 的成员/staging 校验与维护 `CheckMaintenance` 同时必需。
维护 Cipher 必须与当前账号个人 Cipher 域不同，不能用个人账号密钥承载其他账号数据。

归档包含全部 19 张业务表、原 `_fpl_service_schema`、未知表及完整 `sqlite_schema`；存在时
也保留 `sqlite_sequence` 等内部表事实，防止丢失已删除 AUTOINCREMENT 行的原序列状态。
来源独有的 validation/native MCP/creative/external/旧 import receipt 等只是事实，不转换为
新的执行队列、ownership 或普通账号可读的表。没有任意 HTTP/SDK 查询、执行或激活入口。

每张表保存完整 schema、列顺序、行数及各行原 SQLite storage class。TEXT/BLOB 都先在
SQL 中按原字节读取，再用 base64 封装，非法 UTF-8、NUL、空 TEXT 和空 BLOB 不互相替换；
INTEGER 用精确 int64 十进制、REAL 用 IEEE 754 位值，NULL 保持独立类型。原 rowid 可读时
一并保留；WITHOUT ROWID 表按原主键排序。完整 sqlite_schema 保留索引/视图/触发器定义。
typed 内容是惰性维护事实，不能直接作为 SQL 脚本执行。

内容按 64KiB 明文窗口加密为有序 Fernet 帧，包含完整密文/明文 SHA、帧数、表/行闭包。
加密流本身绑定 Source 指纹和维护 key 域；只有 Reader 前后复验与维护授权通过后才写
带前序明文 SHA/完整闭包的认证完成封条。不能仅改明文 receipt 指纹，或复制/重排合法
Fernet 片段后重算公开 hash，冒充另一来源或完整历史。
磁盘上只有 0600 加密 facts 与不含 owner/内容的 Source 指纹 intent/receipt，目录 0700。
不落全局明文归档；Reader 自有的私有只读 scratch 仍沿既有合同验证并清理。单行原始 cell
合计先经 SQL 检查最多 4MiB，避免 driver 无界分配；整个加密归档最多 8GiB。超界会阻塞并
保住来源及已写加密证据，不截断、跳过或以空值替代。单个 JSON record 的验证也有限额。

Root 由维护方显式指定，不能与 Source 根互相包含。固定 Source revision、manifest SHA、
DB SHA/bytes 决定唯一组件 key；账号和个人 key 不参与物理归档命名。同源其他账号只复用
同一份加密归档，但仍须各自的成员/staging 验证，不能据此宣称其账号业务已完成或激活。

所有操作保持 held root/child FD，拒链接与路径替换；文件 EXCL 创建、fsync 后才生成完成
receipt。任何失败/取消/未知结果保留已创建组件，不覆盖或自动收养未知半成品。存在完整
receipt 时重复 Write 先完整解密/hash/typed 闭包核对，再重新验证本次批准 Source；不重新
随机加密。`receipt.Verify` 可跨进程确认旧归档而不重读 Source，必须当前维护授权仍有效。
Source 后来漂移不抹掉已经确认的旧归档事实，但新的 Write 不能确认漂移来源。

receipt 是禁止序列化的私有 capability。其 `Verify` 只返回匿名 SHA/字节/表/行计数，
不是账号迁入、权限或 SQL apply 的完成回执。目标七表、Skill 原件与同库 receipt 仍须
下一步独立确认；`SourcePlan` 的依赖标记不会因维护归档单独存在而自动变成完成。

实际合成测试核对所有类型、非法 UTF-8/BLOB、两账号/全局/未知表、WITHOUT ROWID、完整
schema、密文无敏感假值、8 并发单份、重启复用、个人/维护 key 隔离、晚撤权、源漂移、
符号链接/intent/facts/receipt 篡改及 receipt EXCL 冲突后保留原证据。不访问真实来源。
