# @fpl/account-client

账号命令使用应用已装配的 `openapi-fetch` 客户端。该包只导入类型，无 React、界面或服务启动依赖。应用提供自己的 OpenAPI 类型、请求中间件、结果解包和上传进度处理。

```ts
import { createAccountApi } from "@fpl/account-client";
import type { components, paths } from "./generated/api";
import type { TransferOptions } from "@fpl/transfer";
import { api, unwrap, createUploadTransfer } from "./client";

const accounts = createAccountApi<
  paths,
  components["schemas"],
  TransferOptions["onProgress"]
>({ api, unwrap, createUploadTransfer });
```

每个服务绑定单独调用一次工厂。切换服务时用新客户端重新绑定。宿主设置服务地址、凭据、CSRF、编辑会话、构建标识和错误处理，服务端继续校验权限和修订号。SDK 不读取 Cookie，不保存会话或密钥，不重试写入。`requestCurrentSession()` 返回包含原始 Response 的客户端结果，`getMe()` 与其他命令经过宿主 `unwrap`。

上传头像时每个请求分别创建上传传输对象，传入原始文件、修订号和进度回调。宿主的 `fetch` 须保留客户端已经设置的认证信息。密钥查看必须传入 `AbortSignal`，重新验证密码也接受该信号。

从 Core 根目录执行 `pnpm --dir packages/js/sdk/account-client typecheck` 检查类型契约和反例，执行 `node --test tests/account-client.test.mjs` 验证真实客户端、模拟传输及请求隔离。
