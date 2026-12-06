# 工坊设计预览

在 Core 根目录执行以下命令。示例从公开包入口加载布局及主题，工坊封面沿用工作区公开 README 的展示素材。收藏、折叠和主题选择保存在本浏览器本地。

```sh
pnpm install --frozen-lockfile
pnpm --filter '@fpl/design-preview^...' --if-present run build
pnpm --filter @fpl/design-preview dev
```

从导航进入「组件展示」，或直接打开 `/#components/sidebar`、`/#components/card` 和 `/#components/picker`。侧栏和文件选择器使用公共包，工坊卡片复用本示例目录中的组件。文件选择器的适配器读取随预览提供的本地封面。
