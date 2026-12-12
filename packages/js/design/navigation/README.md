# @fpl/navigation

React 19 的页面离开保护。应用根挂载一个 NavigationProtection。编辑器使用 useNavigationGuard 注册回调，无需 Core 服务或桌面宿主。

```tsx
import { NavigationProtection, useNavigationGuard, guardedNavigation } from "@fpl/navigation";

function Draft({ dirty, askToLeave }) {
  useNavigationGuard(resume => {
    if (!dirty) return false;
    askToLeave(resume);
    return true;
  });
  return <button onClick={() => guardedNavigation(() => location.reload(), true)}>刷新</button>;
}
// 在应用入口用 <NavigationProtection> 包裹 Draft 和路由。
```

守卫返回 false 表示直接继续，返回 true 表示暂停。用户取消时丢弃 resume，确认后调用一次。guardedNavigation 负责发起导航，返回本次是否被暂停。直接调用 protection.protect 时，未暂停的调用方自行提交导航。

同文档路由可使用 useApplicationNavigation(scope, ownsPath)，由应用声明哪些地址归自己处理。外部地址和刷新使用文档级导航。应用负责未保存提示与写入，宿主退出仍须等待编辑会话的保存回执。Provider 与所有消费 Hook 应从同一包实例导入。

## 工坊页面

工坊可把现有路由模块传入 `useWorkshopNavigation`。在模块顶层定义路由对象，确保其身份在导航期间保持稳定。

```tsx
import { useWorkshopNavigation } from "@fpl/navigation";

function Projects() {
  const { route, navigate, go } = useWorkshopNavigation(workshop);
  return <>
    <p>{route?.page}</p>
    <button onClick={() => navigate("editor", "project-id")}>编辑</button>
    <button onClick={() => navigate("apps")}>回到工坊首页</button>
    <button onClick={() => go("/core/")}>返回首页</button>
  </>;
}
```

`definition.id` 隔离历史记录，`definition.path` 和 `matchPath(pathname)` 共同限定同文档导航。应用提供 `pathFor(page, projectId?, documentId?)`，无法构造目标时返回空值。特殊页名 `apps` 默认打开同源的 `/core/`，宿主可以通过第二个参数指定其他目录地址。宿主可用 `go` 传入其他明确地址。两种调用均沿用已有离开保护，页面读写权限、草稿与退出确认仍由宿主管理。

### 草稿离开确认

在 `NavigationProtection` 内使用 `@fpl/navigation/draft`。编辑器决定哪些修改尚未保存、何时正在等待写入。返回值可以直接传给宿主确认框，导航包不依赖控件库。

```tsx
import { useUnsavedNavigation } from "@fpl/navigation/draft";

const confirmation = useUnsavedNavigation({
  scope: projectId,
  dirty,
  busy,
  title: "内容尚未保存",
  description: "离开会丢失未保存的修改。",
});
return <ConfirmDialog {...confirmation} />;
```

账号切换时应重挂编辑器或将账号纳入 `scope`。切换范围、卸载、取消或发起新的跳转都会使旧确认失效。写入中禁止放弃，等待结束后仍需手动确认。刷新和关闭页面沿用浏览器的 `beforeunload` 提醒，已通过文档离开确认的跳转除外。

页面异常时，`recoverPage(true)` 返回当前工坊的 `/core/`，`recoverPage()` 重新加载原有深链，保留查询参数和片段。两者均通过文档级离开保护，不会重放写请求。
