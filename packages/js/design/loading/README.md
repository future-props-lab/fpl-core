# @fpl/loading

React 加载状态、进度条、可选装饰场景和独立的首屏启动逻辑。从根入口 `@fpl/loading` 使用组件时，应用须提供 React 19、`@fpl/transfer` 的进度类型，以及支持 TSX 和 CSS 的构建工具。仅使用 `@fpl/loading/boot` 和 `@fpl/loading/styles.css` 时无需安装 React 或传输包，因此将这两项 peer 标为可选。包不启动 Core，不附带品牌素材。只有宿主明确传入资源地址后才会请求图片或视频。

## 应用接入

在模块顶层装配。样式在应用入口引入一次。已有首屏样式的工坊从 `boot-loading.css` 导入同一份样式，嵌入库由场景模块导入。

```tsx
import { createLoadingScene, createLoadingState, ProgressBar } from "@fpl/loading";
import "@fpl/loading/styles.css";
import { formatFileSize } from "@shared/lib/fileSize";

export const LoadingScene = createLoadingScene();
export const LoadingState = createLoadingState({ LoadingScene, formatFileSize });

export function Saving() {
  return <LoadingState variant="inline" label="正在保存…" />;
}

export function FileProgress({ loaded, total }: { loaded: number; total: number }) {
  return <ProgressBar label="文件传输" value={loaded} max={total} />;
}
```

- 默认场景是单环，`fallback: "double"` 选择双环。可传 `getArtwork()`，关闭品牌时返回 `undefined`，打开时返回 `{ dial, poster, webpPoster?, animation?, props? }`。地址由宿主解析。表盘为带有 `compact`、`base`、`sweep` 等符号的 SVG。装饰物使用 `{ name, src }`，仅区域和页面展示。
- 场景仅作装饰。视频失败时显示静态图，WebP 失败后尝试普通海报，海报缺失时显示圆环。偏好减少动态效果时不挂载视频。不可见或暂停时停止播放。
- `LoadingState` 使用 `role="status"`，支持 `page`、`region` 和 `inline`，默认延迟 150 毫秒，等待 10 秒后显示提示。传入 `TransferProgress` 以显示传输指标或服务端处理状态。请求进度和完成后的卸载仍由调用方负责。

## React 启动前

在首屏 CSS 开头使用 `@import "@fpl/loading/styles.css";`。若宿主 HTML 已经提供 `.fpl-boot-loading .fpl-loading-scene` 和视频元素，可从 `@fpl/loading/boot` 单独导入 `startBootLoading`。该入口只使用 DOM，按页面自身的 data 属性读取资源。调用返回的清理函数移除计时器和事件监听。普通无品牌首屏没有视频时不会请求媒体。

工坊使用同一入口的 `startWorkshop({loadCore, loadWorkshop, icon, rootPath})`。宿主提供两个动态导入函数，启动时只请求当前路由对应的入口。可选的 `rootPath` 仅重写根路径，保留查询参数和片段。未传入 `icon` 时保留 HTML 原有图标。导入失败会清理首屏场景并提供手动重新加载按钮。

本机品牌包的场景可在 `getArtwork()` 中返回 `workshopArtwork(programAsset("/brand/loading/"))`。由宿主先检查品牌开关，嵌入式 Core 在每次渲染时读取当前应用的素材前缀。

## 验证

在 Core 仓库执行 `pnpm --filter @fpl/loading typecheck` 和 `node --test tests/loading-boot.test.mjs`。使用 `pnpm --dir web exec playwright test e2e/loading.spec.ts` 检查长等待提示、进度、动效偏好、缺失图片、视频失败以及首屏清理。浏览器测试使用本地占位资源。
