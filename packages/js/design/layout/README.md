# @fpl/layout

工坊壳提供桌面折叠侧栏、返回按钮和导航菜单。独立使用时从 `@fpl/layout` 导入组件，并加载 `@fpl/layout/style.css`。已经安装 Core UI 的应用可以使用下面的公开入口，同一棵组件树使用同一份侧栏上下文。

```tsx
import { WorkshopShell } from "@fpl/core-ui/shell";
import "@fpl/core-ui/shell.css";

<WorkshopShell
  module={workshop}
  page={page}
  navigate={navigate}
  onBack={back}
  BrandImage={ResponsiveImage}
>
  <ApplicationPage>{content}</ApplicationPage>
</WorkshopShell>
```

宿主提供 `definition` 和 `shellConfig`，自行决定页面权限、加载提示、返回地址和离开保护。可选的 `BrandImage` 接收标准图片属性，宿主可以在此解析品牌路径和响应式图片。请把 `onError` 转交给图片元素，资源缺失时侧栏会显示应用图标。省略此参数时直接使用普通图片。

桌面折叠偏好按 `definition.id` 分开保存。视口宽度不超过 1200 像素时侧栏自动显示图标，恢复宽屏后仍沿用桌面偏好。切换应用时由宿主重挂壳，切换页面时可保持侧栏挂载。
