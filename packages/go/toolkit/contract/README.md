# 内嵌文档契约

此包使用固定版本的 [jsonschema v6.0.3](https://github.com/santhosh-tekuri/jsonschema/tree/v6.0.3) 校验提供方维护的 JSON Schema，并补齐明确声明的静态默认值。外部网络和文件引用被禁用，不导入 Python 或相邻工坊。

结构校验不能替代业务规则：对象引用、版本升级、图结构、时间线、模板解析、素材权限和编辑事务仍由业务提供方的 Go 代码负责。`Normalize` 用于明确的输入处理；`Validate` 不改写内容。历史业务数据不能仅因结构校验失败而被替换或删减。

`Project` 按声明输出公开字段。`ProjectNonNull` 在完成输入校验后，额外省略模型声明字段中的 null，供提供方保留既有 `exclude_none` 序列化约定；自由 JSON 字典内的 null 仍保留。模式只对本次调用生效，不修改共享契约。
