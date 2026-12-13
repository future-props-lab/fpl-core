# DSH 公共运行组件

无宿主和 React 依赖的传输实现。应用注入凭据定位、服务配置和资源读写能力；不导入 Core 根插件或应用私有源码。Core 插件通过公开 `./dsh-runtime` 出口一起分发，消费者不需要相邻源码目录。

每个应用插件保留自己的 package.json、固定应用 ID、工具契约和 Skill；client.mjs 仅把本应用能力接到公共传输。传输不管理服务启停或保存项目绑定。

各工坊只在 `package.json` 声明公开的 Core peer 范围。在本地，`pnpm-workspace.yaml` 将这个 peer 解析到选定的 `.runtime/core-source`，setup 在安装后核对实际路径。npm 与 pnpm 打包时均不携带本地链接。开发和发布包通过同一个 `@dsh-plugin-fpl/dsh-core/dsh-runtime` 入口读取标准库实现。

单独测试传输无需构建 Core 看板或连接器。完整插件的其他入口仍需在 Core 运行 `pnpm build:connector`。视觉工坊的增强交互还需在视觉仓库运行 `pnpm build:connector`。

## 应用就绪观察

`@dsh-plugin-fpl/dsh-core/dsh-runtime/application-ready`（独立包为 `@fpl/dsh-runtime/application-ready`）提供零 import 的 `watchApplicationReady({ endpoint, application, register })`。宿主先校验本机 endpoint，传入 `/ready` 所属的固定 application ID；`register(ready)` 返回本次应用登记的解绑函数。工具表、dashboard 内容与业务授权仍由宿主装配。

观察器立即登记未就绪状态并发起请求，之后每 5 秒探测一次；请求超时为 2 秒且拒绝重定向。仅 `status: "ready"` 且 application 完全匹配时登记就绪，同一布尔状态不重复登记。探测及响应体读取期间不叠加新请求。网络、解析或状态异常转为未就绪，不触发应用启动。初次登记失败同步抛出；轮询中的登记失败不缓存成功状态，下次轮询可重试。

返回的解绑函数幂等清理轮询、取消本次观察器自己的在途请求并解绑应用。即使请求实现忽略取消、稍后才返回，也不能再次登记。它不停止应用进程，不取消已提交任务，不接管本地服务管理、原生工具或 Skill 的生命周期。回归入口为 `node --test tests/application-ready.test.mjs`。
