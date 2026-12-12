# @fpl/theme

可分别使用的颜色变量、偏好读取和 React 19 主题控件。包不读取账号、不发请求，也不启动服务。

```tsx
import "@fpl/theme/tokens.css";
import { ThemeToggle, useTheme, applyTheme } from "@fpl/theme/react";
```

React 入口需要宿主安装 React 19，ThemeToggle 自带控件样式；字体、页面背景和宿主布局覆盖留在应用。明暗颜色变量由显式 tokens.css 导入。`/preference` 是无 React、CSS 或运行时依赖的 TypeScript 入口，导出 readThemePreference、loadTheme、systemTheme、THEME_KEY 和 ThemeMode，可供首屏或其他构建工具复用。React 标为可选 peer 是为了支持纯 CSS 和偏好入口，使用 `/react` 仍需 React。

沿用 `future_props_theme` 键。只有显式选择才保存偏好，缺失、无效或无法读取时跟随系统。多个已挂载控件在同一文档同步；跨文档 storage 更新及清空也会重新核对。存储读取被阻止或配额写入失败时，本页临时选择由文档保存，晚挂载的控件继续沿用；显式写入成功或真正的 localStorage 变化后重新核对。sessionStorage 同名事件不影响主题，卸载后清理媒体和窗口监听。此同步只协调展示偏好，不同步账号或项目。

应用 HTML 原有内联首屏脚本保持现有路径；运行时迁移不增加首屏网络依赖。CSS 只收敛原有变量和控件规则，应用的主题专属布局继续由各宿主维护。
