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
