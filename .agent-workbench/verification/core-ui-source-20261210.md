# 热开发 Core UI 子入口修复（2026-12-10）

用户截图与本机 HTTP 均复现视觉热开发 `@fpl/core-ui/model-input` 导入失败。公共包当前文件存在，但长驻开发控制器仍持有迁址前的源码别名；此前生产构建通过没有覆盖这条长驻开发路径。

Core 的公开 `@fpl/core-ui/build` 现在提供 `coreUISource({root})`。显式选择当前 Core 源码，解析真实路径，以完整公共子入口匹配覆盖源码映射，并在 Core 作用域内重写内部别名。产品自己的别名保持所属作用域。视觉 Vite 配置与源码启动器共用该提供方插件，删除启动器中重复的源码别名表。没有增加旧目录转发或文件回退。

已刷新当前开发依赖中的公开构建工具，Vite 配置自动重载；未重启业务后端、未初始化或改写用户业务数据。

验证：

- 真实 Vite 回归与既有构建/热开发单测共15项通过；临时独立产品夹具故意提供过期别名，核对当前入口、model-input、files、产品私有别名及真实 transformRequest。
- 视觉前端类型检查和生产构建通过。
- 已运行的 `http://127.0.0.1:19760/src/features/models/generation/modelInput.ts` 从500恢复200，输出指向当前 `packages/js/core-ui/model-input.ts`。
- Chrome 对同一19760开发服务加载实际页面与模块，API用隔离未登录模拟；无页面异常、无失败模块、无Vite错误遮罩。没有登录真实账号或调用模型。
- Core与视觉相关 diff 空白检查通过。日志与截图位于总工作区 `.local/core-ui-dev-fix/`。
