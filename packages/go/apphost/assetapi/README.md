# 文件读取与预览

工坊把自己的素材存储交给 `Content.Install`，由宿主会话决定可读账号。普通文件只接受素材编号，不能把调用方给的本地路径当成原件。

| 路径 | 响应 |
| --- | --- |
| `GET /v1/files/{asset}/preview` | 预览类型及可选文本。图片、视频和音频只返回类型，由播放器按需访问原件。 |
| `GET /v1/files/{asset}/thumbnail` | 由已配置的 [mediarender](../mediarender/README.md) 生成图片缩略图或视频海报。 |
| `GET /v1/files/{asset}/media-info` | 由媒体工具探测视频。 |
| `GET /v1/files/{asset}/content` 和 `/download` | 返回原件，支持范围读取。下载使用安全的附件名。 |

预览、缩略图和视频信息共用一次已授权的原件选择。处理期间借用同一文件描述符，发回结果前复查会话、存储记录及当前位置的原件版本。缓存标识不代替授权。

预览仅对文档类的 TXT、Markdown（`.md`）、CSV 和 JSON 返回纯文本。最多解码 64 KiB 原始数据，额外读取一个字节判断 `truncated`。支持 UTF-8、带字节序标记的 UTF-16 和旧版 GB18030。调用方应将内容作为文本展示。当前没有 PDF 页渲染及音频波形服务，其他文档返回 `unsupported`，界面可保留原件下载。

工坊负责项目目录和副本导入的业务规则，Core 的 `Content` 不创建副本或修改卡片引用。
