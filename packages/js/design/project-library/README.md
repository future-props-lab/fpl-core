# @fpl/project-library

录音标注、Galgame、思绪、剪辑与视觉工坊共用的项目卡片和封面预览。提供 React 19 和 TanStack Query 5 的同一实例，使用支持 TSX 和 CSS 的构建工具。演示工坊自行展示文稿，新建和失败恢复复用管理入口。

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

## 项目编辑与快照

Galgame、剪辑和视觉工坊在完整项目列表页使用 `@fpl/project-library/management`。该入口额外需要 `@fpl/controls` 和 `lucide-react`，只接入封面和卡片时无需安装这两项。录音标注保留自己的分页和任务操作。各宿主提供 `workshop-dialog`、按钮及文件输入框样式，加载图形由 `loading` 传入。

```tsx
import {
  useProjectLibraryController,
  ProjectEditorActions,
  ProjectEditorDialog,
  ProjectSnapshotImportButton,
  ProjectSnapshotCardActions,
} from "@fpl/project-library/management";

// 在项目页内调用。列表、写入请求、认证、冲突识别与路由均由宿主提供。
const page = useProjectLibraryController({
  owner, queryKey, listProjects, createProject, renameProject, deleteProject,
  importSnapshot, exportSnapshot, openFolder, onOpenProject, errorMessage, isConflict,
});
return <>
  <ProjectSnapshotImportButton loading={<LoadingScene />}
    pending={page.importMutation.isPending} onImport={page.importMutation.mutate} />
  {page.projectsQuery.data?.items.map(project =>
    <section key={project.id}>
      <ProjectEditorActions project={project} onEdit={page.setEditor} />
      <ProjectSnapshotCardActions project={project} loading={<LoadingScene />}
        exportSnapshot={page.exportMutation} openFolder={page.openFolderMutation} />
    </section>
  )}
  {page.editorProps && <ProjectEditorDialog {...page.editorProps}
    noun="工程" deleteDescription="删除后无法恢复。" />}
</>;
```

- 每个项目需包含 `id`、`title` 和递增的 `revision`。宿主的 `renameProject(project, title)` 与可选的 `deleteProject(project)` 用传入的版本发起条件写入。列表版本变化或服务报告冲突后保留名称草稿。用户核对新标题与版本，选择“使用最新版本”，再主动保存或确认删除。无法加载新版本时不能重放旧请求。
- `ProjectEditorActions` 在按钮的无障碍名称中加入项目标题。点击后只通知宿主打开编辑器，删除仍需单独确认。列表上的操作和弹窗共用同一条查询的生命周期。正常刷新保留冲突草稿，清空并重建查询、切换账号或将 `enabled` 设为 `false` 会关闭弹窗并使旧回调失效。
- 账号与服务切换时，宿主负责隔离查询键或清除旧缓存并按身份重挂项目页。不要把旧列表作为新账号初始数据。单项操作通过 `useProjectAction({ owner, queryKey }, { mutationFn, onSuccess, onError })` 绑定已存在的查询条目。写操作传入 `enabled: writable`，失去权限后不再发起请求，恢复权限也不会重新接受旧结果。同一动作在途时忽略重复触发。页面卸载、账号或查询键改变、清空并替换缓存条目后，迟到的结果无法写回、跳转或下载。已发出的写请求不会自动取消或重试。
- 可以省略 `openFolder` 与文件夹按钮。视觉工坊自行管理复制票据和提示，删除时单独展示关联卡片、原件和主卡替换确认，无需提供通用删除请求。导出进度由各应用的传输层管理。
- `@fpl/project-library/collection` 提供 `upsertProject`、`removeProject` 和 `downloadProjectSnapshot`，无需 React。新增或更新时按 ID 去重并置顶。下载函数接收宿主已获授权的 Blob 和可选文件名，浏览器点击下载后释放临时地址，异常路径也会清理。

## 首页与新建恢复

剪辑、视觉、Galgame、演示和思绪的首页使用 `useProjectHome`。该接口用 `projectHomeKey(queryKey, owner)` 把首页列表按账号隔离。宿主负责判断写权限、提供列表和详情读取、生成请求内容并打开编辑器。列表尚未返回时也可以新建。成功或结果未确认时会取消旧列表读取，按原列表前缀刷新。

```tsx
import {
  ProjectCreateRecovery,
  useProjectHome,
  type ProjectCreation,
} from "@fpl/project-library/management";

const creation: ProjectCreation<Project> = {
  prepare: (_, operationId) => {
    const body = initialProject();
    return () => postProject(body, operationId);
  },
  reload: (id) => getProject(id),
};

// 在首页组件中调用。只读模式保留列表，隐藏所有写入入口。
const { projects, create } = useProjectHome({
  ...creation, owner, enabled: writable, queryKey,
  listProjects: (signal) => listProjects({ signal }),
  onOpen, onError,
});
return <>
  {writable && <button disabled={create.isPending || create.needsReview}
    onClick={() => create.mutate()}>新建项目</button>}
  <ProjectCreateRecovery create={create} />
  <ProjectList items={projects.data?.items ?? []} />
</>;
```

- 用 `prepare` 固定首次提交的请求体，包含随机生成的文稿元素 ID。宿主将操作编号发在 `X-FPL-Operation-ID` 请求头。只在服务支持同号重放时提供这个适配器。带名称输入框时可传入 `ProjectCreation<Project, string>` 并调用 `create.mutate(name)`。
- `useProjectLibraryController` 也接受同一个 `createProject: creation`。把 `createMutation` 传给恢复组件，工具栏和空状态共用一个对象。完整列表不应在查询函数中按搜索词截断。首次提交或重试期间，若项目曾出现在完整列表中又被移除，迟到的成功响应不会把它写回或打开。旧的单次函数形式没有同号重试。
- 自行使用 `useProjectCreate` 时，只有完整列表才提供 `listedIds`。分页或搜索结果里的项目可能仅被隐藏。此时应在删除或移入回收站成功后调用 `create.markRemoved(id)`，阻止同一项目尚未返回的创建或详情请求触发跳转。
- 结果不确定时由用户核对列表后选择 `retry()`。首次重试可以重放原请求，拿到回执后再读最新详情。详情读取失败后只重试读取。同号请求不会自动提交。应用正在停止或限流导致手动重试被拦截时保留原操作号。已删除、回执失效或明确的业务冲突需要重新核对。
- `abandon()` 只丢弃当前页面的尝试，不撤回已发出的请求。退出页面、账号切换、撤销写权限或原查询被替换后，旧尝试失效。刷新或重新登录后请先检查列表再决定是否新建。

在 Core 根目录运行 `pnpm --dir web exec playwright test e2e/project-management.spec.ts e2e/project-creation.spec.ts`，验证键盘操作、版本冲突、重复提交、读取竞争、账号切换、触屏操作与下载清理。
