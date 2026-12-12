# @fpl/project-library

录音标注、Galgame、思绪、剪辑与视觉工坊共用的项目卡片和封面预览。提供 React 19 和 TanStack Query 5 的同一实例，使用支持 TSX 和 CSS 的构建工具。演示工坊自行展示文稿。

在宿主模块顶层绑定一次，组件在应用的 QueryClientProvider 和账号上下文内渲染。

```tsx
import { createProjectLibrary } from "@fpl/project-library";
import { useAccountId } from "@platform/auth/AccountAccess";
import { fetchApiBlob } from "@platform/api/client";
import { relativeTime } from "@shared/lib/date";

export const { ProjectCoverPreview, ProjectLibraryCard } = createProjectLibrary({
  useAccountId,
  readBlob: fetchApiBlob,
  relativeTime,
});
```

- 宿主持有项目列表、权限、路由和打开操作。卡片的封面按钮调用 `onOpen`，下方的 `children` 独立承载业务操作。`coverContent` 可以替换预览。卡片布局和主题变量由应用提供，预览组件自带 CSS。
- 每个独立服务使用自己的 QueryClient。图像缓存按账号、命名空间、项目和预览版本区分。同一服务内不同项目类型应传不同的 `namespace`，预览内容改变时更新 `preview.version`。没有账号时不会读取图像。
- 预览进入视口附近后才读取。普通媒体最多并发四项，帧渲染最多一项。宿主的 `readBlob(path, { signal })` 负责认证和取消。可选的 `renderPreview(signal)` 只用于只读渲染。渲染失败时依次尝试候选图片，取消后停止，全部失败不会自动重试。替换图像或卸载时组件释放对象地址。
- 波形、表格和文本直接使用传入的数据。宿主应在账号变更时替换项目列表，按权限筛选后再传入。组件不会向其他工坊查询或同步数据。

## 验证

在 Core 根目录执行 `pnpm --filter @fpl/project-library typecheck`。执行 `pnpm --dir web exec playwright test e2e/project-library.spec.ts` 可验证键盘焦点、预览失败回退、并发限制、旧账号取消与对象地址释放。浏览器测试使用本地模拟媒体。
