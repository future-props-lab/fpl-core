# @fpl/assistant-runtime

供六个工坊的 React 助手使用。公共模块处理会话列表、草稿、模型能力、运行恢复与轮询。工坊提供已绑定本应用的请求函数、账号和页面上下文。包入口导出 TypeScript 源码，消费端需要支持 TS 的构建工具和 React 19。`@fpl/core-ui/assistant-model` 提供共享协议、目录和引用规则。

## 最小接入

只读会话列表时，应用可单独使用 `useAmadeusData`。以下示例假定调用者已传入本工坊的请求和桥接实现。

```tsx
import {
  useAmadeusData,
  type ConversationBridge,
  type ConversationPorts,
} from "@fpl/assistant-runtime";

type Props = {
  owner: string;
  bridge: ConversationBridge;
  ports: ConversationPorts;
  onError: (message: string) => void;
  onPickFinished: () => void;
  isExecutingAction: (id: string) => boolean;
};

export function Conversations({ ports, ...options }: Props) {
  const { conversations, open } = useAmadeusData(ports, {
    ...options,
    standalone: false,
  });
  return (
    <ul>
      {conversations.map(({ id, title }) => (
        <li key={id}>
          <button onClick={() => void open(id).catch(error => options.onError(String(error)))}>
            {title}
          </button>
        </li>
      ))}
    </ul>
  );
}
```

## 调用约束

- 在应用入口或功能模块中装配稳定的请求函数、页面桥接和回调。不要在每次渲染时重新创建它们。请求函数负责选择当前工坊的服务地址、身份凭据和写入保护，并传递取消信号。
- `owner` 使用当前账号标识，`service` 使用工坊原有的服务标识，`standalone` 区分独立窗口与嵌入窗口。`amadeusTabKey(owner, scope, service)` 保留原有草稿键格式。切换账号时取消旧读取，避免用新会话轮询旧任务。
- `approvalTarget` 负责从已完成动作提取刷新目标，`mergeReferences` 负责引用去重与数量限制。页面桥接只发布当前应用有权处理的变化。
- 完整助手依次装配 `useAmadeusData`、`useAmadeusCapabilities` 和 `useAmadeusRun`。应用注入 `getAgents` 和 `resolveContexts`，仅传入当前账号已选且可访问的项目上下文。发送前公共模块移除原始选区。模型授权和项目权限仍由服务端核验。
- `conversationActions` 与运行逻辑通过 `apiError` 识别本应用的版本冲突。提交未得到确认时保留输入，不自动重放工作请求。恢复只读取原任务。
- 消费端接入示例见各工坊 `web/src/features/amadeus/useAmadeusController.ts`。演示工坊的 `web/tests/shared-assistant-runtime.test.tsx` 覆盖切换账号、草稿恢复、未知提交和轮询取消。

## 装配完整助手窗口

只需要会话能力时使用根入口的 `createAmadeusController`，分别提供会话、审批、附件、分组和项目选择的实现。普通入口不加载助手 UI、CSS 或 Pixi。六个工坊在延迟加载的窗口中使用 `@fpl/assistant-runtime/workshop`，共用审批执行、附件读取和会话分组。示例中的请求、错误、品牌和桥接由宿主提供。

```ts
import {
  createWorkshopAssistant,
  executionControls,
} from "@fpl/assistant-runtime/workshop";

export const useAmadeusController = createWorkshopAssistant(
  {
    service: import.meta.env.VITE_FPL_SERVICE,
    fetchApiJson, requestApi, getAgents,
    apiError: (error) => error instanceof ApiError ? error : undefined,
  },
  {
    useBridge: useAmadeusBridge,
    applications: APPLICATION_DEFINITIONS,
    previewMode: "media",
    approvalControls: executionControls,
  },
);
```

- 视觉、剪辑、演示和思绪使用 `executionControls`，可显式停止指定动作。录音与 Galgame 使用 `scriptOutputControls`，只返回本对话的脚本输出，不新增停止操作。审批只在当前对话内派发，已批准的动作可以显式执行，终态与未知结果不会自动重放。读取到其他对话的详情、历史或轮询回执时不替换当前记录。
- `media` 预览支持至多 50 MiB 的受支持图片和至多 1 MiB 的 UTF-8 文本。录音与 Galgame 使用 `text`，只预览至多 1 MiB 文本。关闭预览、切换对话或账号会取消旧读取，已提交的导入按原请求完成。导入默认逐项执行，单文件至多 50 MiB，每轮共用 20 个引用名额。
- `@fpl/assistant-runtime/window` 的 `createWorkshopWindow<Session>` 绑定 `ownerOf`、`canWrite`、`useAppearance`、`useController`、`media`、`Avatar`、`ProjectPicker` 和 `workshopImage`。`createBundledAppearance(url, name)` 使用宿主内置资源，浏览器拒绝本地存储时仍可打开。这个入口引入窗口样式，按账号重新挂载控制器和视图，仅独立页面读取 URL 的初始对话。宿主继续决定加载时机与写权限。装配示例见各工坊 `web/src/features/amadeus/Window.tsx`。
- 可选的 `folderFor(session)` 返回当前会话可用的 `openFolder(conversationId)` 异步操作，或在不可用时返回 `undefined`。宿主须在执行时校验授权与会话归属。切换会话时传入新的会话对象，变更权限时重新决定可用性。六个现有工坊未提供该操作，默认不显示目录按钮，也不查询本机浏览器标记来推断权限。文件列表、预览、下载和导入仍由会话控制器提供。

## 项目选择器

在模块级调用 `@fpl/assistant-runtime/project-picker` 的 `createWorkshopProjectPicker(fetchApiJson)`，将返回的组件传给窗口。九项资源声明来自 `@fpl/core-ui/assistant-model` 的 `workshopProjects`，`list` 和 `paginated` 描述查询方式，不授予其他项目的读取权限。请求通过宿主注入的客户端调用 `/v1/amadeus/operations/read`。此入口自带样式，需要 Radix Dialog、Lucide React 和 TanStack React Query，并挂载 `QueryClientProvider`。

自定义目录仍可用 `createProjectPicker` 绑定目录、上限、引用键、`readPage` 和 `toProject`。读取时转发 `signal`，带有 `paginated: true` 的目录项会收到 `query`，返回 `{ items, total }` 时按实际收到的数量计算下一页偏移量。普通来源也可返回数组。关闭选择器或切换账号后，最后一个观察者退出时中止未完成的查询。演示工坊 `web/tests/shared-project-picker.test.tsx` 覆盖分页和取消。

## 页面元素引用

从 `@fpl/assistant-runtime/elements` 导入 `AssistantElements`、`useAssistantElements`、`assistantElementSource` 和 `elementReference`，由工坊提供可见元素、选区、定位和可选的 `refresh`。这个入口依赖 React，运行时不引入控件、样式和渲染器。

从 `@fpl/assistant-runtime/source-host` 导入 `createSourceHost`，在模块级绑定 `useBridge`、`elementReference` 和 `workshopProjects`。这个入口随包加载样式，通过 `@fpl/navigation` 监听已完成的导航。视觉和剪辑将刷新函数直接交给当前编辑器，返回 `updated` 或 `dirty`。仅同一账号桥接、相同资源及项目的编辑器响应。更换注册对象后旧回执失效。无需页面全局刷新事件，未提供刷新的工坊保留更新提示。

默认页面选取只读取数字和范围输入的控件值，文本、密码和多行输入不采集内容。编辑器显式组装的引用及选区由应用筛选。跨项目、导航、切换账号及卸载会清理页面提示并使在途定位和刷新结果失效。演示工坊的 `web/tests/shared-source-host.test.tsx` 验证这些交互及监听注销。

## 角色展示

在工坊的 `web/src/features/amadeus/Avatar.tsx` 里调用一次 `createAssistantAvatar`，将返回的组件传给 `AssistantWindow` 的 `Avatar` 插槽。

```tsx
import { createAssistantAvatar } from "@fpl/assistant-runtime/avatar";
import { pixiAvatarRenderer } from "@fpl/assistant-runtime/avatar-pixi";
import { packageUrl, poster, stagePoster, Image, readPackage } from "./hostAssets";

export const AmadeusAvatar = createAssistantAvatar({
  packageUrl, poster, stagePoster, Image, readPackage,
  renderer: pixiAvatarRenderer,
});
```

- `/avatar` 负责组件生命周期和姿态计算。它使用 `@fpl/live2d-pose` 和 PixiJS 8 的类型，可以继续注入自定义渲染器。运行时只有选用 `/avatar-pixi` 才会载入 PixiJS。
- `/avatar-pixi` 提供默认渲染器。它使用 PixiJS 8 的应用和纹理缓存，更新共享遮罩的每个网格副本。销毁场景时释放网格私有的几何数据和缓冲区，缓存中的纹理可供其他场景使用。
- 单独使用 `@fpl/assistant-runtime/avatar-static` 的 `renderStaticPose(parts, urls, camera, width, height, signal?)` 时，运行时仅使用浏览器图像和 Canvas 2D API。TypeScript 消费方需要 `@fpl/live2d-pose` 的姿态类型。传入纹理 ID 到地址的 Map，返回 PNG 数据地址的 Promise。调用方持有输入地址，函数在完成、失败或取消时清理临时图像与画布。

工坊指定内置包、头像海报和舞台海报的地址，注入图片组件，并在 `readPackage(url, signal)` 中按本应用的凭据策略读取和解压文件。工厂校验清单、七种状态绑定和所需纹理。相同地址在同一工厂中共享读取，最后一个使用者离开时取消未完成的读取。成功的模型按原有方式在该工厂内按地址缓存，只用于各宿主的程序资源。解析中途失败会撤销已建立的临时地址，下次挂载可以重试。

切换资源、镜头或减少动画偏好会释放原有画布、观察器和帧循环。仅切换角色状态继续复用当前画布。减少动画时，内置待命头像直接使用海报，其他状态使用静态姿态。模型不可用时保留海报，海报也不可用时显示占位图标。角色的可访问名称始终包含当前状态。演示工坊 `web/tests/avatar.test.tsx` 使用合成模型验证生命周期，Galgame 工坊 `web/e2e/assistant-window.pw.ts` 验证窗口键盘操作和资源缺失时的展示。

在 Core 仓库运行 `node --test tests/assistant-avatar.test.mjs tests/live2d-pose.test.mjs` 验证依赖边界、共享遮罩与几何资源清理。运行 `CORE_TEST_BROWSER_CHANNEL=chrome pnpm --dir web exec playwright test e2e/assistant-avatar.spec.ts` 验证静态绘制的像素、取消和失败清理。以上测试只使用合成图形。

### 在纯 JavaScript 入口中使用 Vite

头像入口发布 TSX 源码，需要支持 TSX 的构建器。六个工坊已使用 Vite 的 React 插件，沿用现有配置即可。在没有 React 插件的极简 JavaScript 应用中，Vite 7.3.8 开发服务器冷启动时可能漏掉 `file:` 包间接使用的 CommonJS 依赖，出现找不到 `jsx` 或 `createPortal` 命名导出的错误。可在应用入口显式导入这两个模块，让 Vite 将其纳入依赖预构建。

```js
import "react/jsx-runtime";
import "react-dom";
```

已在独立应用中验证上述开发方式。生产构建无需为此添加这两行导入，开发和生产均无需设置全局 `React`。

## 页面桥接与项目选择

`@fpl/assistant-runtime/page-bridge` 提供纯 TypeScript 的 `createPageBridge(owner, close, elementReference)`、`AmadeusPageBridge<Source>` 和 `ReferenceLocation`。这个入口运行时不加载 React、样式或渲染器。每次调用创建独立事件通道，页面发布的上下文不能改写所属账号。注册新的编辑器来源会结束当前选取。解除旧注册不会移除新来源或定位器，替换期间未完成的定位返回 `wrong-project`。

自定义 React 宿主可在模块顶层分别装配页面上下文和项目选择。

```ts
import { elementReference } from "@fpl/assistant-runtime/elements";
import { workshopProjects } from "@fpl/core-ui/assistant-model";
import {
  createAssistantPageContext,
  createProjectSelection,
} from "@fpl/assistant-runtime/page";

export const { AmadeusPageContext, useAmadeusBridge, createPageBridge } =
  createAssistantPageContext(elementReference);

export const {
  useProjectSelection,
  selectedProjectContexts,
  projectKey,
  maxSelectedProjects,
} = createProjectSelection(workshopProjects);
```

工坊在 `PageContext.tsx` 绑定页面上下文。使用 `createWorkshopAssistant` 时已绑定标准项目选择。`PageProvider.tsx` 在账号切换时重新创建 `createPageBridge(owner, close)` 的实例，沿用宿主的焦点、分栏与编辑器注册逻辑。访问权限由提供方核验。

选择记录继续使用 `sessionStorage` 中的 `amadeus-projects:<owner>:<conversationId>`，新会话使用 `new`。手动选择优先，自动项目可单独排除，按资源与项目 ID 去重，最多保留 20 项。没有手动记录时，侧栏从上一轮上下文恢复显式选择的项目（`windowId === 0`），独立窗口还可恢复上一轮的页面项目。明确属于其他账号的上下文会被忽略。切换账号或会话以及卸载后，旧选择回调无法再写入。存储不可用时仍可在当前页面选择。

演示工坊 `web/tests/assistant-page.test.tsx` 验证上述行为。`web/tests/shared-source-host.test.tsx` 覆盖导航、定位、编辑器刷新和私密输入过滤。

## 助手侧栏与独立页面

在工坊的 `PageProvider.tsx` 模块顶层调用一次 `@fpl/assistant-runtime/page-layout` 的 `createAssistantPageLayout`。组件使用 React 19，页面环境需提供 `ResizeObserver`。工坊绑定当前账号、服务、编辑器上下文、加载占位和延迟加载的窗口。样式与分屏手柄显式引入，纯桥接入口无需加载界面。

```tsx
import { lazy } from "react";
import { createAssistantPageLayout } from "@fpl/assistant-runtime/page-layout";
import { SplitResizeHandle } from "@fpl/core-ui/assistant-ui";
import "@fpl/core-ui/assistant-styles/sidebar.css";

export const { AmadeusPageProvider, AmadeusWorkspace } =
  createAssistantPageLayout({
    ownerOf: (session: AccountSessionContext) => session.me.user.id,
    service: import.meta.env.VITE_FPL_SERVICE,
    AmadeusPageContext,
    createPageBridge,
    AssistantElements,
    SourceHost: AmadeusSourceHost,
    Window: lazy(() => import("./Window").then(m => ({ default: m.AmadeusWindow }))),
    loading: <LoadingState label="正在打开 Amadeus…" variant="page" />,
    SplitResizeHandle,
  });
```

`AmadeusPageProvider` 接收 `session` 和页面子树。侧栏按账号和服务隔离，沿用 `amadeusTabKey(owner, "pane", service)` 的标签页偏好。账号变更会重新挂载页面桥接与偏好状态。视觉工坊在 `SourceHost` 插槽中额外挂载自己的 DSH 选取桥。页面如需更大的编辑区域，可调用同入口的 `useAssistantSplitMinimum(width)` 声明最小宽度，卸载后恢复默认的 600 像素。

六个工坊使用 `@fpl/assistant-runtime/workshop-entry` 组装页面。这个入口依赖 `@fpl/navigation` 和 `lucide-react`。普通编辑页面保留子树与草稿，单独打开 `/amadeus` 或带会话参数的 `/amadeus/` 时只渲染独立会话，沿用账号、更新提示与离开保护。

```tsx
import { WorkshopAssistant, createAssistantButton } from "@fpl/assistant-runtime/workshop-entry";
import * as layout from "@features/amadeus/PageProvider";

export const AmadeusButton = createAssistantButton(useAccountPermission);

function Application() {
  const session = useStudioSession();
  return (
    <WorkshopAssistant session={session} layout={layout} update={<ApplicationUpdate />}>
      <Editor />
    </WorkshopAssistant>
  );
}
```

工具栏按钮按 `content.read` 显示，在当前窗口触发 `future-props:open-amadeus`。独立页面忽略该事件，原有侧栏偏好按账号和服务保留。宿主需要自定义路由时仍可直接使用 `AmadeusPageProvider` 和 `AmadeusWorkspace`。

演示工坊的 `web/tests/assistant-page-layout.test.tsx` 验证装配和账号切换。在其 `web/` 目录运行 `node_modules/.bin/playwright test -c e2e/playwright.config.ts assistant-page-layout` 可用本机 Chrome 检查真实分屏手柄、拖动取消和窄屏选取后的焦点恢复。
