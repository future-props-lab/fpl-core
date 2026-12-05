# 来源公共设置的离线迁入

`sourceimport.ReadSettings` 只读取明确维护证据指定的 config 与 manifest，通过 held FD、
完整 SHA、字节数和前后文件版本核对生成私有 capability。来源 revision 必须与 Models
reader 一致。Source 可以是 0500 目录、0400 文件的冻结副本，不修改其权限或内容。
不能从 summary、普通 JSON 或账号请求重建此 capability；`Close` 撤销其共享副本。

## 固定账号映射

| 来源 config.toml | 目标账号 settings |
| --- | --- |
| `integrations.temp_media_upload_url` | `temporary_upload_url` |
| `integrations.autodl_temp_media_upload_url` | `autodl_temporary_upload_url` |

字符串逐字保存，包括 query、转义及显式空字符串；缺字段仍缺字段，不补默认值，也不把
两项地址合并。已知字段类型错误时阻止账号投影，完整维护归档仍可保存原值。
Source TOML 没有账号 revision，因此新 settings revision 为 0；已有非空值或非零 revision
拒绝覆盖。Models UUID、catalog/defaults revision、enabled 等原行不受此次设置写入影响。

`catalog.SourceSettingsImporter.Import` 要求真实 `ReadLegacySnapshot`、同 manifest/config
指纹、明确 SourceOwner→TargetAccount 绑定、个人目标 Cipher 和必需的 `CheckStaging`。
装配方必须校验账号成员/映射、目标密钥域、停服和完整迁入屏障；在提交前后都检查。
组件不打开身份库、不运行外部命令、不解除账号屏障。`staged` 只证明组件本地写入已确认，
即便提交后 staging 检查失败仍保留确认回执，不能据此宣称整体迁入或激活成功。

## 单份维护归档

`SettingsArchive{Root, MaintenanceCipher, CheckMaintenance}` 由维护装配方显式注入；必须
使用独立于个人账号的维护密钥，账号导入器拒绝两者密钥域相同。组件不生成密钥、不从
来源或账号配置推断维护权限。Root 为独立的私有目录，不能与 Source 根互相包含。

完整 config 原字节及 typed TOML 树只进入一份加密维护归档：全部 17 个已知 section、
未知 section/字段、bool/禁用值、默认值、数组、表、精确整数、IEEE 浮点位和日期时间
均保留。机器路径、旧服务秘密、`security.secrets_key`、部署/安装事实始终只读惰性归档，
不变成运行配置或安装证明。账号仅存归档 SHA 与 Source 指纹引用，没有机器内容或路径。
typed 形式用于核对，不赋予执行权；原字节保留注释、拼写和所有 TOML 表示细节。

归档使用 0700 组件目录、0600 文件、rooted NOFOLLOW、完整 SHA/FD 版本核对与独占发布。
加密前先核原回执；相同 Source、维护密钥域和内容只复用原随机密文，不为每账号复制。
未知/半成品目录、缺失/损坏归档或 key 域变化均阻塞，不清未知文件、不收养空目录。
归档 capability/receipt 禁止 JSON 序列化并隐藏格式化内容；清除自有临时 byte buffer，
但不承诺 Go、TOML 或密码库内部全部分配可零化。

## 账号事务与恢复

`taskstore.ImportSourceSettingsOnce` 只写固定的 `settings`、私有 archive 指纹及导入 receipt，
不是任意 config 写端口。目标 Models 已迁入不要求整个 DB 为空；只允许 settings 缺失或
revision 0 的空对象。三个固定行同事务，逐条 RowsAffected==1 并精确重读；重复须完整
Source/owner/selection/目标个人 key 域/归档 SHA/内容一致。旧 settings、不同域或不同来源
拒绝覆盖。未知 COMMIT 保留已确认维护归档，重启只核同一输入/原回执，不重新随机加密。

合成回归覆盖 17 section、未知与敏感假值、源漂移、归档链接/篡改、个人与维护密钥隔离、
Models 共存、中文/URL query/显式空/缺省、IGNORE/rewrite/未知提交、重启、并发及晚撤权。
没有读取真实冻结 Source、真实凭据或正式目标。

本批只提供迁入叶组件，不自动接维护 CLI 或启用模型。现有 Video/Generation 消费者仅读
`temporary_upload_url`；分别消费 AutoDL 地址仍需后续独立接线。Models 的任务、资源、日志、
批次/测试会话及安装历史不由此回执代替，见既有有限历史归档清单。
