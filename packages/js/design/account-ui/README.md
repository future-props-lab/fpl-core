# @fpl/account-ui

React 19 账号面板，包含个人资料、密码与会话、管理密钥和安全记录。入口提供 TSX 源码及样式，消费端应支持 TypeScript 与 CSS 导入。面板不启动服务，也不持有全局账号或请求缓存。

```tsx
import { AccountPanel } from "@fpl/account-ui";

<AccountPanel
  session={session}
  commands={accountApi}
  canWrite={accountAllows(session.me, "content.write")}
  ResponsiveImage={ResponsiveImage}
  LoadingState={LoadingState}
  putAvatar={(file, revision) =>
    run((onProgress) => accountApi.putAvatar(file, revision, { onProgress }))
  }
  transferFeedback={<TransferFeedback progress={progress} />}
/>
```

应用提供当前会话、权限判断、传输反馈和绑定本应用的命令，服务端仍负责授权与版本校验。面板使用宿主的 `@fpl/navigation` 上下文协调离开确认，使用 `@fpl/controls` 和 `@fpl/http-errors` 的公开入口。

每个窗口只挂载一个面板。自定义菜单可以设置 `hiddenEntries` 并发送 `future-props:open-account` 事件。切换用户 ID 时面板重置草稿、等待中的离开操作和密钥显示。应用在退出登录或切换同一账号的服务实例时应卸载旧面板。
