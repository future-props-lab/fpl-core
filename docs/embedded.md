# 产品内嵌 Core

六工坊均通过 [Go 内嵌接口](embedded-go.md) 装配 Core，使用 [当前公共包](current-architecture.md)。Python 业务嵌入和独立 Core 服务入口已移除。

工坊使用 `apphost.Definition` 配置应用标识、端口、业务初始化/打开/升级函数与 `embedded.Provider{}`。业务代码通过 `Runtime.Core` 调用公共 SDK。React 页面通过 `@fpl/core-ui` 配置应用路由、API 前缀和当前文件浏览适配器。

文件选择器必须提供当前 `FileBrowserAdapter`，项目文件由工坊原生项目文件接口提供。没有旧附件聚合或单独文件页回退。桌面保存按当前应用作用域收集编辑器确认；页面未挂载保存入口时阻止关闭。
