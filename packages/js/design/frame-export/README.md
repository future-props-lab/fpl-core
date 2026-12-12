# @fpl/frame-export

浏览器视频帧抓取、图像编码和导出弹窗。包提供 TypeScript 源码，应用需使用支持 TS 的构建器。弹窗还需支持 TSX 和 CSS。

## 抓帧与编码

根入口没有运行时依赖，不读取账号、服务地址或远程素材。仅在调用抓帧和转码时需要浏览器视频与画布 API。

```ts
import { captureVideoFrame, encodeFrameSnapshot } from "@fpl/frame-export";

const frame = await captureVideoFrame(video, 1.25, signal);
const webp = await encodeFrameSnapshot(frame, "webp", 92, signal);
```

宿主传入已获权且允许画布读取的视频元素。抓帧会暂停视频，按秒定位，返回包含 `blob`、`capturedAt`、`width` 和 `height` 的 PNG 快照。宿主决定何时恢复播放位置。定位等待上限为 15 秒，取消、源清空或定位错误时清理计时器及监听器。编码支持 PNG、JPEG、WebP，质量值采用百分数。取消时停止等待浏览器编码，迟到的位图会关闭，临时画布和对象 URL 会释放。

`canvasToBlob` 可用于裁剪等场景，由创建画布的调用方释放画布。`sanitizeExportBaseName` 清理文件名，`buildFrameFileName` 可追加四舍五入到毫秒的时间戳。

## 绑定导出弹窗

使用 `@fpl/frame-export/dialog` 时安装 React 19、React DOM 19、`@fpl/controls`、`@radix-ui/react-tooltip` 和 `lucide-react`。入口随组件加载选择器和弹窗样式，主题变量由宿主提供。弹窗使用 `@fpl/controls/dialog-focus` 管理 Tab 和 Shift+Tab，点击遮罩关闭后将焦点归还原触发控件。以下代码假定应用已提供自己的加载动画、预览图片组件及保存回调。

```tsx
import { createFrameExportDialog } from "@fpl/frame-export/dialog";
import { captureVideoFrame } from "@fpl/frame-export";

const FrameExportDialog = createFrameExportDialog({ LoadingScene, ResponsiveImage });

<FrameExportDialog
  key={sourceKey}
  baseName="scene-frame"
  destination="上传至项目素材并下载"
  initialTime={video.currentTime}
  maxTime={Math.max(0, video.duration - 0.001)}
  step={0.001}
  loadSnapshot={(time, signal) => captureVideoFrame(video, time, signal)}
  onSave={saveToProject}
  onClose={closeDialog}
/>;
```

请在账号、项目或源切换时卸载弹窗或更换 `key`。`loadSnapshot(seconds, signal)` 也可通过工坊认证客户端读取精确帧。剪辑工坊保留时间轴版本、微秒换算与资产列表刷新，视觉工坊保留上传回执、画布节点写入和冲突检查。读取失败时不能继续导出上一张快照。

保存期间焦点留在弹窗内，删除、撤销等按键不会传给下层编辑器。只有 `onSave(file)` 成功且当前弹窗仍挂载时才触发浏览器下载。卸载会取消尚未完成的本地编码，不会撤销已提交的上传。保存结果不明时由宿主核对回执，组件不会自动重发写请求。分步保存由宿主在每次写入前复核当前账号、权限和来源，避免把已上传的图片插入已替换的视频节点旁。

浏览器启动下载时若同步抛错，可重新下载本次已保存的文件，组件不会再次调用 `onSave`。浏览器是否最终把文件写入磁盘由用户和浏览器决定。

## 验证

- 包目录运行 `pnpm typecheck`。
- 剪辑工坊 `web/` 运行 `pnpm exec vitest run tests/frame-export.test.ts tests/frame-export-dialog.test.tsx tests/frame-export-host.test.tsx`，覆盖定位、取消、位图和对象 URL 释放、迟到预览、保存与卸载以及项目、版本和写入权限变更。
- 剪辑工坊 `web/` 运行 `pnpm exec playwright test -c e2e/playwright.config.ts frame-export`。需要本机 Chrome 和支持 libvpx-vp9 的 ffmpeg。测试在内存中合成双色短片，校验实际下载文件的颜色及尺寸、弹窗键盘焦点及遮罩关闭后的焦点恢复，无需后端或真实素材。
- 视觉工坊 `web/` 运行 `pnpm exec vitest run tests/visual-frame-export.test.tsx tests/canvas-frame-save.test.tsx`，核对原播放位置恢复、裁剪输出及上传后账号、权限、项目和视频来源变化。
