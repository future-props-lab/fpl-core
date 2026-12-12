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

## 项目官方标记

可单独导入确认弹窗及其样式。宿主负责权限、请求、错误转换和缓存更新。

```tsx
import { ProjectCertification, type CertificationProject } from "@fpl/account-ui/project-certification";

const project: CertificationProject = { id: "p1", title: "示例", revision: 3, is_official: false };
return canCertify && canWrite ? (
  <ProjectCertification
    key={JSON.stringify([userId, kind])}
    project={project}
    onSubmit={() => updateOfficialMark(project.id, !project.is_official, project.revision)}
  />
) : null;
```

`onSubmit` 返回 `Promise<void>`。成功关闭弹窗，失败保留弹窗并显示错误。提交中禁止重复确认、取消和关闭。项目 ID、修订号或官方标记变化时重置弹窗。切换账号或项目类型时由宿主更换 `key`，失去权限时卸载。已发请求不会因卸载自动撤销，宿主须隔离旧请求的缓存副作用。

此入口只处理视图。视觉和 Galgame 通过公开 Go `apphost/projectcertification` 接入 PATCH 处理器，在各自事务中更新标记、修订和本地业务审计。已有数据库须先显式升级。UI 模拟请求测试只覆盖前端，实际后端与存储另行验收；本地业务审计不属于 Core 账号安全记录。

### 接入宿主认证请求

在模块初始化时从 `@fpl/account-ui/certification-action` 调用 `createProjectCertification<"visual">` 或 `createProjectCertification<"galgame">`，传入 `useAccountId`、`useAccountPermission` 和 `useRequest({ kind, project, queryKey })`。仅在有账号、`projects.certify` 和 `content.write` 时调用请求 Hook。返回的组件接收相同的三个属性。

请求 Hook 返回稳定的缓存实例 `cache`、`submit(operationId)` 和 `refresh()`。宿主用自己的 DTO 发出带 `X-FPL-Operation-ID` 和预期修订号的 PATCH，将失败响应转换成 `ApiError`，并在刷新函数中更新发起请求时的列表。成功、传输失败或服务端 5xx 时请求刷新。未知结果仅允许手动重试，同一挂载范围内复用操作标识。账号、授权、项目类型、项目、修订、标记或缓存实例变化时关闭旧确认，忽略已发请求的迟到结果。
