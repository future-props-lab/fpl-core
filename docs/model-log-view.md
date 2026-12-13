# 调用日志的消息视图

调用日志详情将显示归一化放在应用私有 `web/src/features/models/logs/logTraceModel.ts`。该模块不导入 React、DOM 或服务，只把已有请求/响应形状转换为消息、工具和显示度量。`ModelCallLogDetail.tsx` 继续持有查询、权限、Markdown/JSON切换、复制与复现入口；私有显示模型不成为公共协议解析器。

## 显示策略与事实来源

请求保留现有 nullish 优先级；存在 messages 数组时按该数组显示，即使它为空。响应优先使用直接 message，再使用 choices 过滤后的首个对象，不向后寻找其他 message；actions 数组优先于 tool_calls，即使为空。未知 role 显示为工具，图片内容显示占位，附件与工具对象保持原引用。

近似 Token 仅供界面阅读：现有 CJK U+3400–U+9FFF 每码点计一，其余码点计四分之一并向上取整。它不是供应商 tokenizer、计费数据或服务端用量校验。日志账本、授权和实际用量仍以原接口及提供方回执为准，不由显示模型改写。

重构回归使用合成请求/响应检查空值、优先级、附件/工具引用及 Unicode 边界，冻结旧函数对照新模型；不是把某个供应商返回包装成所有协议兼容。原始 JSON 与可读视图、复制、复现和权限限制仍由详情组件核对。

实现与回归入口：[纯消息模型](../web/src/features/models/logs/logTraceModel.ts)、[详情组件](../web/src/features/models/logs/ModelCallLogDetail.tsx)、[行为回归](../tests/model-log-trace.test.mjs)。
