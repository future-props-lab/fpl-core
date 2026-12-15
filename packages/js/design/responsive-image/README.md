# @fpl/responsive-image

根入口 `@fpl/responsive-image` 提供图片组件，使用时必须安装 React 19，并使用能处理 TSX 和 CSS 的构建工具。

只需要路径和尺寸计算时，可以单独导入 `@fpl/responsive-image/sources`，无需安装 React。该入口不读取 DOM、应用环境变量或账号信息。

```ts
import { imagePreviewSource } from "@fpl/responsive-image/sources";

const preview = imagePreviewSource("/v1/files/example/content", 320);
// /v1/files/example/thumbnail?size=320
```

## 在宿主装配

工坊用 `@fpl/responsive-image/sources` 的 `workshopAssets(application, base, localBrandEnabled)` 统一选取应用图标。`application` 是工坊目录名，`base` 使用带末尾斜杠的资源前缀。通用包的 `brandAsset` 与 `cutoutAsset` 均使用随包的 `app-icon.svg`。本机品牌包才选取 PNG 和对应缩略图，仅在提供透明图的编辑器使用 `cutoutAsset`。

在模块顶层绑定应用的资源地址和预览能力。需要预览的应用再传入认证读取和加载组件。

```tsx
import { createImagePreview, createResponsiveImage } from "@fpl/responsive-image";
import { imageVariants } from "@fpl/responsive-image/workshop-variants";
import { programAsset } from "./programAsset";
import { useApiBlobUrl } from "./useApiBlobUrl";
import { LoadingState } from "./LoadingState";

export const ResponsiveImage = createResponsiveImage({
  base: import.meta.env.BASE_URL,
  programAsset,
  variants: imageVariants,
});

export const ImagePreview = createImagePreview({
  ResponsiveImage,
  LoadingState,
  useApiBlobUrl,
});
```

- `variants` 由宿主指定。可提供自有表，也可以传空对象使用原资源。公开资源使用宿主的 `programAsset` 映射，同一图片可按宽度选取多个尺寸。外链、Blob URL 和 data URL 保持原值。原生 `sizes`、加载属性、ref 和事件处理器会传递给图像。
- `./workshop-variants` 仅列出六工坊本机品牌包实际提供的十组标识与透明图变体，共三十个 WebP 文件。包内不包含这些私有品牌图，宿主应按其实际资源选择清单。退役应用和演示模板的旧路径不再声明；应用专有素材及变体由拥有者提供，未声明的路径使用原图。
- `imagePreviewSource(path, size)` 只改写列出的本地预览路由。导出与像素编辑继续使用原始地址。预览进入视区附近后才把本地 API 路径交给 `useApiBlobUrl`，读取失败可手动重试或查看原图。宿主的 Hook 负责鉴权、取消、进度和对象 URL 释放，可使用 `@fpl/transfer/react` 的 `createBlobHooks`。
- 可选的 `subscribeReady` 用于解码失败后订阅宿主媒体恢复信号，应返回取消订阅函数。视觉工坊保留自己的事件名。读取失败的恢复由宿主 Hook 处理。

## 验证

在 Core 根目录运行 `pnpm --dir packages/js/design/responsive-image typecheck`、`node --test tests/responsive-image.test.mjs` 和 `pnpm --dir web exec playwright test e2e/responsive-image.spec.ts`。浏览器用例使用模拟媒体和本地测试页。
