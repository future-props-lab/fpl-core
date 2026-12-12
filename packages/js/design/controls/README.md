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

## 弹窗与交互

- `ConfirmDialog` 和 `TextInputDialog` 由应用控制 `open`、`pending`、确认和取消回调。等待期间禁止取消，空闲后由调用方决定是否关闭。文本输入会去掉首尾空格，密码输入保留原值。
- 默认等待提示可独立使用。工坊在应用入口通过 `<DialogLoadingContext value={LoadingState}>` 注入自己的加载组件。该组件接收 `label` 与 `variant="inline"`，不在本包中引用工坊品牌资源。
- `useDrawerFocus(close, active, compactOnly)` 返回挂入抽屉的 ref。默认仅在宽度不超过 1200px 时管理焦点。需要全宽启用时将第三个参数设为 false。`useBackdropDismiss(close)` 返回可展开到遮罩上的事件属性，只有按下和点击都在遮罩区域才会关闭。
- `CompactPanelTabs` 仅在不超过 1200px 的视口显示。传入 `label`、`value`、`options` 和 `onChange`。

## 样式与视口

控件自带配套 CSS。应用提供主题变量、通用按钮和弹窗布局，包括 `--text`、`--surface`、`--accent`、`--border`、`--ui-control-height` 及 `.btn`、`.modal-backdrop`、`.modal-card`。业务专属样式由使用方定义。其他弹窗可在自己的样式表中用 `@import "@fpl/controls/dialog-actions.css";` 复用动作区样式。具有多个独立确认动作的业务弹窗可通过 `import "@fpl/controls/confirm-dialog.css";` 复用确认弹窗样式，该入口已包含动作区样式。

需要把样式内联进独立产物时，可从 `@fpl/controls/select` 引入无样式副作用的 `CustomSelect`，并在 Vite 中通过 `import styles from "@fpl/controls/custom-select.css?inline"` 读取样式文本。普通应用直接使用包根入口即可。

页面需要视口约束时，在应用入口显式加载以下样式并挂载一次 `<ViewportBounds />`。组件同步 `--visible-height` 与 `--visible-top`。视口样式会影响页面和弹窗布局，普通控件入口不默认引入。

```tsx
import { ViewportBounds } from "@fpl/controls";
import "@fpl/controls/viewport-bounds.css";
```

录音标注、Galgame 和视觉工坊的编辑器在原有样式加载位置显式引入 `@fpl/controls/forms.css`，为输入框、选择框、弹窗和按钮行设置基础样式。它包含面向整个文档的 `input` 与 `textarea` 规则，控件根入口不会自动加载。独立模型设置页由 Core 提供自己的样式。

## 验证

在 Core 仓库执行 `pnpm --filter @fpl/controls typecheck` 和 `pnpm --dir web exec playwright test controls.spec.ts`。使用本机 Chrome 时可设置 `CORE_TEST_BROWSER_CHANNEL=chrome`。
