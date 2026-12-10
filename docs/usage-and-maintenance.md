# 使用与维护

按目标工坊的 README 启动工坊。Core 没有独立业务服务、统一看板进程或额外监听端口；公共页面运行在工坊内。

维护公共库：

```sh
pnpm install --frozen-lockfile
pnpm build:connector
pnpm build:ui
pnpm typecheck
pnpm test:connector
```

Go 组合检查在总工作区运行 `python3 scripts/check_go.py`；六工坊隔离实例验收运行 `python3 scripts/verify_embedded_workshops.py`。公共 UI 与消费示例采用 React 19，DSH 连接器采用宿主要求的 React 18，二者分开检查。

工坊原生 CLI 提供 `init`、`start`、`status`、`stop`、`resume`、`upgrade`。`init` 仅面向明确选择的新数据根，`start` 不初始化、不升级、不接管来源数据。旧外部 Core 数据根必须在停止与保全后显式迁入，随后只按新嵌入逻辑运行。详见 [Go 内嵌](embedded-go.md)。

DSH 托管只接受当前原生 Go 应用配置；程序安装、应用初始化和启动相互独立。插件启用不启动服务，业务请求按明确配置启动，解绑不停止应用。见 [DSH 接入](managed-setup.md)。

`fpl-core-maintenance` 只提供停止状态下的来源保全与维护，不提供常规 Core init/serve/start。冻结 Python/UI 资料不属于正常启动、安装或发布输入。当前打包仅支持六工坊原生 Go payload，提供方源码必须是已审核提交，FFmpeg/ffprobe 来源必须显式指定。
