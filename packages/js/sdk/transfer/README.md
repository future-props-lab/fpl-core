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
