# @fpl/transfer

根入口提供浏览器传输和进度类型。React 19 应用可单独从 `@fpl/transfer/react` 引入 `useTransferProgress`。两个入口都导出 TypeScript 源码。

## 接入

在宿主的 API 模块中绑定一次发送函数。宿主准备服务地址、身份凭据、会话及版本头，决定是否允许发送，处理权限和响应错误。下面的 `withEditorRequest`、`application` 和 `createClient` 由宿主提供。

```ts
import { createTransferClient } from "@fpl/transfer";

const transfers = createTransferClient((request, dispatch) =>
  withEditorRequest(application, request, dispatch),
);
const api = createClient({ baseUrl, credentials: "include", fetch: transfers.fetch });
const upload = transfers.createUploadTransfer(onProgress);
await api.POST("/v1/files", {
  body: { upload: file },
  bodySerializer() {
    const form = new FormData();
    form.append("upload", file);
    return upload.capture(form);
  },
  fetch: upload.fetch,
});
```

每个上传请求创建自己的 `upload`，避免并发串用文件。OpenAPI 的单次 `fetch` 会替换默认发送函数。下载使用同一实例的 `transfers.transferFetch(onProgress)`。直接请求调用 `transfers.request(request, { body, signal, onProgress })`，由它进入同一发送函数。外层勿再次登记。

取消会中止浏览器端的传输，服务端结果需由宿主核对。传输层不重试写入。进度 Hook 的 `run` 只显示最近操作的进度，卸载后停止更新；实际取消由宿主传入的 `AbortSignal` 控制。

## 媒体预览

工坊在模块初始化时用固定的请求函数创建 Hook。传给 `readBlob` 的 `signal` 和 `onProgress` 需要透传到实际读取操作。

```ts
import { createBlobHooks } from "@fpl/transfer/react";

export const { useApiBlobUrl, useVisibleApiBlobUrl } = createBlobHooks({
  readBlob: fetchApiBlob,
});
```

`useVisibleApiBlobUrl(path, { active, fallbackMimeType })` 返回的 `ref` 需要绑定到容器。默认在元素接近视口时读取，也可由 `active` 提前触发。路径变更或卸载时会中止读取、释放对象 URL，并丢弃迟到结果。需要从上下文获取身份的组件可直接调用 `useVisibleBlobUrl(source, path, options)`。同一身份使用稳定的 `source`，切换账号时提供新的对象。

视觉工坊在工厂参数中另传 `subscribeReady(notify)`，监听宿主的媒体来源就绪事件并返回取消订阅函数。该事件只允许失败的读取重试。事件发生时仍在途的读取如果随后失败，可补读一次。成功的媒体保留播放地址和进度。

## 服务端事件流

`@fpl/transfer/sse` 导出 `readSse(stream, { signal, onEvent })`，按 SSE 的 `data` 行解析 JSON，支持分块 UTF-8、多行数据和未以空行结束的最后一帧。回调按顺序执行。解析失败、回调异常或取消时会终止当前读取并释放锁，回调抛出的异常按原样传给调用方。

需要发送请求时使用 `createSseClient({ send, error })`。宿主的 `send(path, body, signal)` 负责服务地址、凭据、CSRF、401 通知并返回原始 Response。`error(message, problem, status)` 构造宿主的错误对象。工厂返回的 `postSse({ path, body, signal, onEvent, defaultErrorMessage })` 只发起一次请求。调用方负责决定业务上的恢复方式。
