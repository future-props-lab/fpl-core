# 工坊本地登录界面验收

共用页面由 `apphost` 随各工坊 Go 二进制编入。产品表达使用账号、项目和素材，不展示底层存储目录或工作空间概念。保留原品牌图标、受控本地进入和可选密码登录。

```sh
twp --project tests/desktop-login doctor --json
twp --project tests/desktop-login run --criterion desktop-login.presentation --json
```

执行前把四个真实工坊入口分别构建到联合工作区 `.runtime/login-ui/bin/fpl-visual|fpl-video|fpl-presentation|fpl-thought`。测试读取各应用已有私有启动配置中的前端与引擎位置，仅使用新的隔离账号和 18561–18564 端口，不改变原运行根，不调用供应商。证据包含四应用明暗与窄屏截图、视觉原生窗口、失效登录校验刷新、真实断连后的可重试提示、正确首页和仅本应用的网络请求。

隔离账号用于验证界面和进入行为，不作为原账号历史迁入证据。截图保留人工审阅。
