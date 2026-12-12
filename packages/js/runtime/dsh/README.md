# DSH 公共运行组件

无宿主和 React 依赖的传输实现。应用注入凭据定位、服务配置和资源读写能力；不导入 Core 根插件或应用私有源码。Core 插件通过公开 `./dsh-runtime` 出口一起分发，消费者不需要相邻源码目录。

每个应用插件保留自己的 package.json、固定应用 ID、工具契约和 Skill；client.mjs 仅把本应用能力接到公共传输。传输不管理服务启停或保存项目绑定。

各工坊只在 `package.json` 声明公开的 Core peer 范围。在本地，`pnpm-workspace.yaml` 将这个 peer 解析到选定的 `.runtime/core-source`，setup 在安装后核对实际路径。npm 与 pnpm 打包时均不携带本地链接。开发和发布包通过同一个 `@dsh-plugin-fpl/dsh-core/dsh-runtime` 入口读取标准库实现。

单独测试传输无需构建 Core 看板或连接器。完整插件的其他入口仍需在 Core 运行 `pnpm build:connector`。视觉工坊的增强交互还需在视觉仓库运行 `pnpm build:connector`。
