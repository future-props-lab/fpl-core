# AGENTS.md

本仓库维护 Core 公共服务、独立看板及 DSH 连接层；账号、授权、公共任务与资源由 Core 持有。

- 看板和连接层通过 Core 公开接口操作；连接层仅持有宿主集成数据，不另建业务事实来源。
- 默认在 `main` 工作，保留已有改动；提交、推送、发布和正式安装按当前授权执行。
- 按任务查[约束索引](.agent-workbench/rules/index.md)。约束只写项目特有、当前有效的要求，使用相对链接；修改时检查重复、冲突和失效条目。

跨仓库职责、设计包边界和联动验收遵循[跨工坊维护约定](.agent-workbench/rules/cross-workshop.md)。

## Agent Workbench

执行任务前读取 [Agent Workbench Skill](.agent-workbench/skills/agent-workbench/SKILL.md)，按其中流程读取项目约束，并留档重要修改与实际验证结果。
