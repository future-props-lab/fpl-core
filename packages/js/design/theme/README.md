# @fpl/theme

可分别使用的颜色变量、偏好读取和 React 19 主题控件。包不读取账号、不发请求，也不启动服务。

```tsx
import "@fpl/theme/tokens.css";
import { ThemeToggle, useTheme, applyTheme } from "@fpl/theme/react";
```

React 入口需要宿主安装 React 19，ThemeToggle 自带控件样式；宿主自行选择页面样式。只使用明暗变量时显式导入 tokens.css。`/preference` 是无 React、CSS 或运行时依赖的 TypeScript 入口，导出 readThemePreference、loadTheme、systemTheme、THEME_KEY 和 ThemeMode，可供首屏或其他构建工具复用。React 标为可选 peer 是为了支持纯 CSS 和偏好入口，使用 `/react` 仍需 React。

沿用 `future_props_theme` 键。只有显式选择才保存偏好，缺失、无效或无法读取时跟随系统。多个已挂载控件在同一文档同步；跨文档 storage 更新及清空也会重新核对。存储读取被阻止或配额写入失败时，本页临时选择由文档保存，晚挂载的控件继续沿用；显式写入成功或真正的 localStorage 变化后重新核对。sessionStorage 同名事件不影响主题，卸载后清理媒体和窗口监听。此同步只协调展示偏好，不同步账号或项目。

应用 HTML 原有内联首屏脚本保持现有路径；运行时迁移不增加首屏网络依赖。应用的主题专属布局由各宿主维护。

## 显式页面样式

独立工坊入口按以下顺序加载。只需主题控件的页面不必引入这些全局样式。

```tsx
import "@fpl/theme/base.css";
import "@app/tailwind.css"; // 工坊自己的 Tailwind 入口
import "@fpl/theme/studio.css";
import "@fpl/theme/independent.css";
```

`base.css` 包含主题变量、文档和表单基础样式、字体与焦点轮廓。`studio.css` 提供看板和工坊通用控件、账号、展示页和减少动画规则。`independent.css` 仅为独立工坊提供更新提示和页面未找到样式。Core 看板保留自己的产品布局。

工坊可在应用加载后从 `@fpl/theme/workshop-utilities` 导入 `WorkshopUtilities`。它渲染紧凑主题选择器，包含窄屏与触控布局，不会自动加载页面样式。显示位置和编辑时是否隐藏由页面决定。
