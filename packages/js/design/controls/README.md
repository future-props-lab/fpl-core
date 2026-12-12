# @fpl/controls

六个工坊共用的 React 19 选择控件、弹窗和焦点管理。应用持有选中值、选项、异步操作和保存策略。组件不启动 Core 服务，也不访问业务数据库。

## 最小接入

在支持 TSX、CSS 和包导出的前端构建中安装本包及其 peer dependencies。六工坊通过已准备的 Core 目录使用 `file:../.runtime/core-source/packages/js/design/controls`。React 与 React DOM 应由消费方提供同一个 React 19 实例。提示层使用 Radix Tooltip，弹窗使用 Lucide 图标。

```tsx
import { useState } from "react";
import { CustomColorPicker, CustomSelect } from "@fpl/controls";

export function Palette() {
  const [mode, setMode] = useState("auto");
  const [color, setColor] = useState("#4AA3DF");
  return (
    <>
      <CustomSelect
        ariaLabel="配色方式"
        options={[
          { value: "auto", label: "跟随主题" },
          { value: "manual", label: "选择颜色" },
        ]}
        value={mode}
        onChange={setMode}
      />
      <CustomColorPicker
        ariaLabel="强调色"
        value={color}
        onChange={setColor}
        disabled={mode !== "manual"}
      />
    </>
  );
}
```

下拉框可选 `tooltip` 和 `ariaInvalid`。方向键跳过禁用选项。选色器接受六位十六进制颜色，可用 `open` 与 `onOpenChange` 控制开关。自定义浮层可用 `useSelectPopover` 跟随锚点及视口变化。

日期输入框从 `@fpl/controls/date-input` 单独导入，自带局部样式。传入 `value`、`onChange` 和 `ariaLabel`。输入时只保留数字和半角连字符，最多 10 位，允许暂未填完的日期。调用方决定何时校验日期和范围，以及如何保存空值。

## 弹窗与交互

- `ConfirmDialog` 和 `TextInputDialog` 由应用控制 `open`、`pending`、确认和取消回调。等待期间禁止取消，空闲后由调用方决定是否关闭。文本输入会去掉首尾空格，密码输入保留原值。
- 默认等待提示可独立使用。工坊在应用入口通过 `<DialogLoadingContext value={LoadingState}>` 注入自己的加载组件。该组件接收 `label` 与 `variant="inline"`，不在本包中引用工坊品牌资源。
- `useDrawerFocus(close, active, compactOnly)` 返回挂入抽屉的 ref。默认仅在宽度不超过 1200px 时管理焦点。需要全宽启用时将第三个参数设为 false。`useBackdropDismiss(close)` 返回可展开到遮罩上的事件属性，只有按下和点击都在遮罩区域才会关闭。
- `CompactPanelTabs` 仅在不超过 1200px 的视口显示。传入 `label`、`value`、`options` 和 `onChange`。

## 样式与视口

控件自带配套 CSS。应用提供主题变量、通用按钮和弹窗布局，包括 `--text`、`--surface`、`--accent`、`--border`、`--ui-control-height` 及 `.btn`、`.modal-backdrop`、`.modal-card`。业务专属样式由使用方定义。其他弹窗可在自己的样式表中用 `@import "@fpl/controls/dialog-actions.css";` 复用动作区样式。具有多个独立确认动作的业务弹窗可通过 `import "@fpl/controls/confirm-dialog.css";` 复用确认弹窗样式，该入口已包含动作区样式。

需要把样式内联进独立产物时，可从 `@fpl/controls/select` 引入无样式副作用的 `CustomSelect` 或 `useSelectPopover`，并在 Vite 中通过 `import styles from "@fpl/controls/custom-select.css?inline"` 读取样式文本。普通应用直接使用包根入口即可。

Core 等已有动作区样式的宿主可从 `@fpl/controls/dialogs` 引入 `ConfirmDialog`、`TextInputDialog` 和 `DialogLoadingContext`。这个入口带入弹窗布局，按钮沿用宿主样式，危险操作的确认按钮只显示文字。根入口仍提供动作区样式和删除图标。只需要紧凑面板标签时，使用带局部样式的 `@fpl/controls/compact-panel-tabs`。

页面需要视口约束时，在应用入口显式加载以下样式并挂载一次 `<ViewportBounds />`。组件同步 `--visible-height` 与 `--visible-top`。视口样式会影响页面和弹窗布局，普通控件入口不默认引入。

```tsx
import { ViewportBounds } from "@fpl/controls";
import "@fpl/controls/viewport-bounds.css";
```

录音标注、Galgame 和视觉工坊的编辑器在原有样式加载位置显式引入 `@fpl/controls/forms.css`，为输入框、选择框、弹窗和按钮行设置基础样式。它包含面向整个文档的 `input` 与 `textarea` 规则，控件根入口不会自动加载。独立模型设置页由 Core 提供自己的样式。

## 工坊工具栏和只读页

两个子入口分别带入工具栏和只读页的 CSS。在模块顶层绑定一次宿主组件，避免重新创建组件导致搜索内容丢失。

```tsx
import { createWorkshopChrome } from "@fpl/controls/workshop-chrome";
import { createReadOnlyPages } from "@fpl/controls/read-only";
import { ThemeToggle } from "@fpl/theme/react";
import { LoadingState } from "./LoadingState";

const chrome = createWorkshopChrome(ThemeToggle);
export const { WorkshopAppChrome, WorkshopSearch } = chrome;
export const { ReadOnlyPage, ReadOnlyCollection, ReadOnlyWorkshopLibrary } =
  createReadOnlyPages({ ...chrome, LoadingState });
```

只使用工具栏时可单独导入 `workshop-chrome`。传入 `utilities` 时显示紧凑工具栏，由宿主提供操作区。未提供工具区时默认显示注入的主题组件，可用 `showThemeToggle={false}` 隐藏。宿主提供主题变量和 `--page-gutter`。主题组件可自行实现。

`ReadOnlyWorkshopLibrary` 组合工具栏搜索和列表，`ReadOnlyCollection` 默认提供内联搜索。加载时调用传入的 `LoadingState` 并指定 `variant="region"`。宿主负责权限判断、读取和下载媒体、打开项目和返回导航。只读组件本身不执行授权。视频工坊的时间线与预览尺寸规则由视频页面加载。

### 只读媒体与素材列表

同一子入口提供 `createReadOnlyMedia`。图片调用宿主的原图预览组件，保留 1280 预览尺寸和原图下载地址。其他媒体用宿主的授权 Blob hook 显示进度、错误、音视频控件和下载链接。宿主决定能否读取资源，并负责在 hook 清理时中止请求和释放对象 URL。

```tsx
import { createReadOnlyMedia } from "@fpl/controls/read-only";

export const { ReadOnlyMedia, ReadOnlyAssetList } = createReadOnlyMedia({
  useAccountId, useApiBlobUrl, ImagePreview, LoadingState,
});
```

单项传入 `path`、`kind`、`name`，列表的 `items` 还需稳定的 `id`。没有当前账号时不渲染。切换账号、移除选中项或更换其路径或类型时清除预览。浏览器回归见 Core 的 `web/e2e/library-attachments.spec.ts`。

## 可搜索的选择器

`@fpl/controls/searchable-picker` 需要 React 19 和 Lucide，自带选择器样式。请在模块顶层绑定宿主组件和错误转换函数。

```tsx
import { createSearchablePicker, type PickerItem } from "@fpl/controls/searchable-picker";
import { ImagePreview } from "./ImagePreview";
import { LoadingState } from "./LoadingState";
import { apiErrorMessage } from "./errors";

export const { SearchablePickerDialog, SearchablePickerField } =
  createSearchablePicker({ ImagePreview, LoadingState, apiErrorMessage });

const items: PickerItem[] = [{ id: "music", label: "片头曲", icon: "audio" }];
export function MusicField({ choose }: { choose: (id: string) => Promise<void> }) {
  return <SearchablePickerField title="选择音乐" items={items} onChange={choose} />;
}
```

- `items` 是当前候选集，每项 ID 在集合内唯一。按名称、详情和关键词本地过滤，每次显示 48 项。媒体授权读取、预览和宿主操作由应用负责。
- 单选确认时传入最新候选，清除时传入 `null`。多选用 `multi.onChoose`，并在确认前复核禁用状态和 `multi.max`。本地搜索不会丢弃已选项。
- 默认不允许提交已从候选集中消失的项。若工坊工具栏切换类别只提供部分候选，可设置 `multi.allowHiddenSelection`，此时宿主必须按完整可用集合复验。视觉工坊在设定卡选择时采用此模式。
- 确认回调可以返回 Promise。等待期间禁止再次提交或关闭，失败保留选择并显示错误。账号、项目或来源切换时宿主应通过 `key` 或卸载隔离对话框。旧异步完成不会关闭新实例，已经提交的业务请求由宿主管理。
- 原生弹窗打开时聚焦搜索框，关闭时尝试将焦点还给触发器。嵌入 Radix Dialog 时将 `@fpl/controls/picker-keyboard` 的 `keepPickerEscapeLocal` 传给父层 `onEscapeKeyDown`，组合输入期间保留输入，其他情况下先关闭内层选择器。键盘入口不加载组件或 CSS。

## 验证

在 Core 仓库执行 `pnpm --filter @fpl/controls typecheck` 和 `pnpm --dir web exec playwright test controls.spec.ts workshop-chrome.spec.ts searchable-picker.spec.ts`。使用本机 Chrome 时可设置 `CORE_TEST_BROWSER_CHANNEL=chrome`。

子入口按实际依赖选择。`read-only` 只需要 React 和宿主组件；`workshop-chrome` 需要 React 与 Lucide。React DOM、Radix Tooltip 和 Lucide 标为可选 peer，以允许不使用相关控件的消费方省略安装。使用根入口及依赖这些库的控件仍须安装对应 peer，已安装版本仍按声明范围检查。

### 页面错误恢复

从 `@fpl/controls/page-recovery` 导入 `PageErrorBoundary`，入口自带恢复页样式。将它放在页面外层，以 `<PageErrorBoundary onRecover={recoverPage}>{children}</PageErrorBoundary>` 包裹应用。抛出空值也能显示恢复页，错误摘要以纯文本显示，最多 500 个字符。

用户选择操作并再次确认后，组件才调用 `onRecover(home)`。宿主负责用受保护的文档导航执行刷新（false）或返回首页（true），不重放写请求。出错子树卸载后，其中的草稿守卫可能已注销，须保留独立的放弃修改确认。

## 工坊内容区

在需要项目卡片、状态提示、编辑弹窗和内容布局的应用入口显式导入 `@fpl/controls/workshop-shell.css`。它包含动作区规则，不自动引入主题、重置或响应式侧栏。侧栏继续使用 `@fpl/core-ui/shell.css`。两者的导入顺序沿用宿主原有布局。单独导入控件不会带入整套页面布局。素材来源选择和画布网格属于视觉工坊。

## 素材浏览器

需要文件工具栏、网格和列表的页面可显式引入 `@fpl/controls/asset-browser.css`，再加载宿主的弹窗、预览与响应式规则。此入口仅提供样式，不读取文件或注册路由。只使用 `@fpl/file-picker` 时无需再次引入，选择器已包含这些规则。
