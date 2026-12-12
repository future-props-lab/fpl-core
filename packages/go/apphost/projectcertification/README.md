# 项目认证边界

`projectcertification.Handler` 统一作品认证的浏览器请求边界。工坊在经 `Host.Handler` 保护的业务 mux 上安装自己的 `Kind`，将 `Apply` 绑定到所属项目存储。项目 SQL、迁移编号和事务由工坊维护。

```go
pc.Handler{Kind: "visual", Apply: projects.CertifyProject}.Install(mux)
```

唯一入口为 `PATCH /v1/account/project-certification/{kind}/{project_id}`。请求包含严格布尔值 `is_official` 和非负整数 `expected_revision`，零修订和撤销标记都有效。当前账号必须具备 `projects.certify` 与 `content.write`，并且是来源、audience、账号和会话仍有效的浏览器会话。插件、peer、未分类会话和需要修改密码的账号不可认证。`Principal.RefreshBrowserWrite` 会核验原始身份与显式 owner 映射；存储必须在事务内和写入后分别调用命令的 `Refresh`。

`Command.Validate` 仅检查结构，不认证任意 Go 调用者。存储只接经过本 Handler 派发的命令，不另设裸露的认证入口。调用方只处理属于 `OwnerID` 的项目，以 `ActorID` 记录真实账号；不得把二者混同。

## 事务与回执

在各自的新迁移 ID 中追加 `Schema`，不得改旧迁移。既有数据库须先停止服务，通过本工坊已有显式升级命令升级；普通 Open 不自动变更数据库。本包不操作真实数据目录。

存储在同一 SQLite 事务中核对授权和项目所有者，调用 `Existing`，执行项目版本 CAS，再调用 `Record`。项目标记、`revision + 1`、`updated_at` 与事件插入一起提交。审计失败或插入零行时整个事务回滚，同值认证也增加版本。回执匹配后还须核对当前项目仍是回执的标记及版本；后续编辑过的项目返回版本冲突。

`X-FPL-Operation-ID` 可选，缺失时服务生成 UUID，响应回显。相同 owner、actor、操作标识及输入可核对原结果，不得使用同一标识提交不同输入。会话重新登录后仍须重新授权，原事件保留首次会话摘要。不会存储 cookie、Bearer token 或其他凭据。`sqlite.CommitError` 返回 503 `project_certification_commit_unknown` 和原操作标识，不自动重放。调用方应先重新读取项目；显式重试沿用原标识。

`project_certification_events` 是工坊本地持久业务审计，事件类型为 `project.certification.updated`。它不是 Core 账号安全事件，也不表示旧 Python 跨库签名审计已确认。旧 `*_certification_receipts` 及其 `authority`、`audit_proof` 保持原样，不回填、不伪造证明。若后续需要账号安全中心汇总，须另外设计带持久 outbox 和幂等确认的公开入口。

## 提供方契约

`contract.json` 是本操作的生成源。脚本只更新目标工坊的认证操作、相应 schema、生成类型及现有归属，保留其他操作。认证不会进入插件原生工具白名单。

```sh
python3 packages/go/apphost/projectcertification/sync-contract.py --root /path/to/visual-workshop --kind visual
python3 packages/go/apphost/projectcertification/sync-contract.py --root /path/to/galgame-workshop --kind galgame --check
```

测试使用隔离账号替身与真实 SQLite，覆盖浏览器授权、严格请求、并发修订、未知提交、审计回滚和升级保留历史。它不代表已经升级本机业务数据或发布桌面程序。
