# 独立应用的 DSH 配对

启动 Go 应用后，先通过 `/v1/app/login`、Core 授权、`/v1/app/session` 建立本应用浏览器会话。显式调用 `POST /v1/app/plugin`，JSON 为 `{}` 或 `{"read_only":true}`，必须携带应用 Cookie、准确 Origin 和 `X-CSRF-Token`。回复仅含应用、账号、权限和到期信息，不返回凭据。

应用在自己的私有数据根写入 `plugin.json`（`endpoint`、随机 `token`，0600），供原 DSH 客户端读取；`go-plugin.json` 持有独立 Core audience 会话与绑定摘要，不交给插件。独立会话有效期 30 天，浏览器退出不会撤销它；应用授权撤销、账号失效或密码重置仍即时生效。到期后需在应用中重新授权。

`GET /v1/app/plugin` 使用本应用浏览器会话读取当前账号的连接状态，不返回凭据；其他账号看到未连接。健康的 `/ready` 通过 `capabilities:["dsh-plugin-pairing"]` 声明该完整 GET/POST/DELETE 合同，公共界面可据此兼容仍未提供此功能的旧服务。

插件以 `Authorization: Bearer <本地 token>` 请求，只能访问本应用 `/v1/<应用名>` 业务与 `/v1/files` 素材接口。只读授权禁止写入；不接受附带 Origin、Cookie 或浏览器 Fetch 元数据的请求，不允许访问 Core 公共设置、其他应用、账号登录/退出或配对管理。账号与 owner 映射均重新核验，不能由插件参数选择。

`DELETE /v1/app/plugin` 同样要求原账号的应用会话和 CSRF，先发布本地撤销记录，再撤销 Core 独立会话。重新配对会轮换本地凭据；进行中的业务在最终发布前调用 `Principal.Refresh`，同时检查本地轮换/撤销和 Core 当前授权。插件停用只断开连接，不调用此撤销接口，也不停止服务或已提交任务。

同一应用实例一次绑定一个账号。服务端口改变时必须重新配对，不自动修改现有凭据指向。此开发接口尚需连接设置页面接入；初始化不会在未获账号授权时生成万能插件凭据。
