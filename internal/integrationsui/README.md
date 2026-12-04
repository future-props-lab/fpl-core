# 公共集成目录读取

`Service` 只组装公开 DTO；`Repository` 提供目录事实和未知验证回执，可用替代适配器实现。HTTP、应用 SDK 与公共壳共用此服务。账号由已认证 Core tenant 决定，不接受浏览器自报 owner。

存储适配器只读该 tenant 自己的 `integrations/integrations.sqlite3`，核对原 Python `Database.migrate` 的版本及校验和。全新 tenant 尚无该目录时目录为空；已有目录但数据库缺失、不可读或迁移不符时返回错误。读取不创建、不升级、不迁入原库。

SQL 只投影公开字段，不解密或读取密钥值、私有 headers/environment 或技能文件路径。凭据显示为“已设置”；敏感服务状态详情保持隐藏。分页从 Core 原任务账本读取中断/可恢复的集成验证，保持 `unknown` 与未释放状态，不重提外部任务。

`GET /v1/integrations/{tool-apis,mcp,skills,validation-attempts}` 与应用壳的 `/v1/core/integrations/*` 通过公开 SDK 对接。此批仅实现目录和回执读取；创建、编辑、删除、连接验证、执行和未知任务处置仍需后续迁移与验收。

`python scripts/extract-integrations-read-contracts.py`（设置本仓库 Python 包路径）从唯一 DTO/迁移源生成 JSON schema、校验和和合成 SQL 回归数据；生成过程没有供应商调用。不得手动修改生成契约。
