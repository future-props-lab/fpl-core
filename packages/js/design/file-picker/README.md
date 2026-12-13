# @fpl/file-picker

独立选择器和文件看板共用一套文件浏览实现。应用提供 `FileBrowserAdapter`、账号权限和当前项目。包内负责浏览、选择、预览、传输状态和取消，样式随组件内联。看板入口 `ProductLibrary` 继续留在 Core Web。

## 接入

独立应用使用同一份 React 19、React DOM 和 `@fpl/editor-session`。选择器把保存回调注册到父级编辑会话，文件传输期间会话关闭会被拒绝。应用的 `onChoose` 应等待导入结束，并把取消信号传给实际操作。

```tsx
import { ProductFilePicker } from "@fpl/file-picker";
import { EditorSessionProvider, editorSessionScope } from "@fpl/editor-session";

<EditorSessionProvider application="studio" scope={editorSessionScope("studio", ownerId)} port={port}>
  <ProductFilePicker adapter={adapter} projectId={projectId}
    onChoose={(file, signal) => importFile(file, signal)} />
</EditorSessionProvider>
```

已有 Core UI 的应用配套使用 `@fpl/core-ui/files` 和 `@fpl/core-ui/lifecycle`。同一组件树内请使用同一组入口，确保选择器和 Provider 共享保存注册表。Core 开发与联合构建从 `designSources` 解析这两个设计包，独立包则将编辑会话保留为外部依赖。

## 选择器的关闭回调

`SharedFileBrowser` 的 `close` 是可选宿主回调。选择器顶栏和底部取消按钮仅在提供该回调时显示，并请求宿主关闭当前选择器；不调用浏览器全局 `window.close`，不接管应用或桌面窗口的生命周期。`picker: false` 的文件管理页不显示选择器关闭按钮。

`ProductFilePicker` 已由包装层提供关闭弹窗的回调，调用方无需新增 `close` 参数。显式关闭弹窗会卸载其浏览会话并取消本次在途读取或导入的 signal；不代表服务端已提交的操作已回滚。父编辑会话的关闭保护继续由编辑会话注册表负责，不能把选择器取消和关闭整个编辑会话混为一谈。实际包消费回归见 `web/e2e/file-picker-package.spec.ts`。

## 项目文件

`createFileBrowserAdapter` 默认用宿主传入的 `request` 读取 `GET /v1/app/file-projects`。有独立目录的宿主仍可提供 `projects(signal)`。项目素材的来源由各工坊选择。

- 使用 `projectFiles: "references"` 时，工坊服务须通过 `apphost.ProjectFileBrowser.References` 返回当前用户可见的 `asset_ids`。选择器按编号去重，同时最多读取四份素材的响应头，保持清单顺序，只展示只读引用。读取失败会报告错误，不会回退到整篇文档。
- 需要原生目录或写入的工坊可以传入 `projectFiles: ({ read, write, upload }) => ({ ... })`，也可直接传入原有的 `NativeProjectFiles` 对象。宿主决定目录层级、路由、版本字段和允许的操作。读写和上传共用宿主的请求通道。删除时省略请求体，上传使用 `upload` 文件字段及宿主声明的表单字段。

## 工坊绑定

在模块级创建一次。宿主读取登录账号和写权限，提供带认证的适配器及可选 API 基址。独立包从 `@fpl/file-picker` 导入同名工厂。

```tsx
import { createLibraryAttachmentPicker } from "@fpl/core-ui/files";

export const { ProductFilePicker, LibraryBrowser } = createLibraryAttachmentPicker({
  adapter: fileBrowser,
  useAccountId,
  useCanWrite: () => useAccountPermission("content.write"),
  serviceOrigin: import.meta.env.VITE_API_BASE,
});

<LibraryBrowser picker multiple projectId={projectId}
  onSelect={async (items, signal, readFile) => {
    for (const item of items) {
      const file = await readFile(item);
      signal.throwIfAborted();
      await importFile(file, signal);
    }
  }} />
```

`readFile` 与列表共用本次账号的 `adapter.forScope` 和取消信号。回调需等待实际业务操作，并在异步读取后再次检查信号。服务范围取基址的 origin，未设置时使用页面来源。Core 导入回执按服务、账号、应用、目标目录和文件签名隔离。结果未知时，原账号可重选同一文件以沿用回执。

无账号时两个组件都不展示。撤销写权限时隐藏选择按钮，内嵌浏览器保留只读浏览，清除选择并中止在途传输。权限校验和已发写请求的结果核对仍由服务与宿主负责。

## 验证

在 Core 仓库根目录运行。先构建会话包以生成声明。浏览器测试需要可用的 Playwright Chromium，也可以设置 `CORE_TEST_BROWSER_CHANNEL=chrome`。

```sh
pnpm --filter @fpl/editor-session build
pnpm --filter @fpl/file-picker typecheck
pnpm --filter @fpl/file-picker build
pnpm --dir web build
node --test tests/core-ui-source.test.mjs tests/file-browser*.test.mjs tests/editor-session.test.mjs
pnpm --dir web exec playwright test file-browser-selectors.spec.ts file-picker-package.spec.ts library-attachments.spec.ts --workers=1
```

选择器用例通过 Vite 使用公开源码入口。独立消费用例将两个包实际打包、解包，在临时消费者目录中解析其公开入口并验证等待、阻止关闭、取消和再次关闭。

## 样式顺序

构建时内联 `@fpl/controls/asset-browser.css` 的基础布局、卡片和集合规则，随后依次拼接选择器的文件库样式、下拉控件和浏览器局部样式。宿主不需要额外加载 CSS 或运行 Core 服务。项目文件的读取和写入仍通过宿主提供的适配器完成。
