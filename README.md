<div align="center">

# FPL Core

**让模型、智能体与创作工具，在同一个地方协作。**

<sub>Models, Agents & Creative Infrastructure · Future Props Lab</sub>

<p>
  <a href="#quick-start">快速开始</a> ·
  <a href="#showcase">功能展示</a> ·
  <a href="#documentation">使用文档</a> ·
  <a href="#ecosystem">更多工坊</a>
</p>

<img src="docs/images/readme/cover.svg" alt="FPL Core产品封面" width="100%" />

</div>

FPL Core 提供公共模型、智能体、任务与资源能力，本地模型通过标准服务接入。公共 Core 以内嵌库随各工坊运行；每个工坊独立管理自己的账号、模型配置、任务与素材。DSH 连接器提供本进程的工坊注册、工具和文件传输，不启动独立 Core 服务。

## 一套公共能力，连接不同创作

| 能力 | 你可以做什么 |
| --- | --- |
| **模型与供应商** | 管理供应商、连接、模型与默认用途，按需接入自己的服务。 |
| **模型测试** | 在看板里测试对话、图像、视频、语音等已配置能力。 |
| **编程智能体** | 通过 ACP 接入本机智能体，通过 A2A 接入远程智能体，查看测试进度和结果。 |
| **文件与资源** | 浏览、筛选、上传、预览与下载创作素材。 |
| **集成中心** | 管理工具 API、MCP、Skill 和外部连接。 |

**使用流程**：添加连接 → 配置模型与智能体 → 测试能力 → 在工坊中创作 → 管理任务与素材。

<a id="showcase"></a>

## 看看实际工作界面

### 模型怎么接，由你决定

在模型与智能体页面管理供应商和连接，把不同能力放回同一个可查看、可调整的目录。

<a href="docs/images/readme/models.webp"><img src="docs/images/readme/models.webp" alt="FPL Core：模型供应商与连接管理" width="100%" /></a>

<table>
  <tr>
    <td width="50%" valign="top">
      <strong>先试一试，再放进创作流程</strong><br /><br />
      <a href="docs/images/readme/test.webp"><img src="docs/images/readme/test.webp" alt="先试一试，再放进创作流程" width="100%" /></a>
      <p>对话、图像、视频与语音等能力有统一的测试入口；实际可用项由已配置的模型决定。</p>
    </td>
    <td width="50%" valign="top">
      <strong>让编程智能体成为工具箱的一部分</strong><br /><br />
      <a href="docs/images/readme/agents.webp"><img src="docs/images/readme/agents.webp" alt="让编程智能体成为工具箱的一部分" width="100%" /></a>
      <p>检查本机 CLI、建立连接，并通过测试查看进度与输出。</p>
    </td>
  </tr>
</table>

### 创作素材，也有清楚的去处

通过文件管理浏览图片、音频、视频和文档，切换列表与网格，预览内容、整理目录，再交给后续创作。

<a href="docs/images/readme/files.webp"><img src="docs/images/readme/files.webp" alt="FPL Core：文件管理与素材浏览" width="100%" /></a>

配图使用隔离演示环境与通用图标；连接配置和模型测试结果以实际接入为准。

<a id="quick-start"></a>

## 在工坊中使用

按对应工坊的 README 启动应用。源码和 App 使用该工坊的同一份 Library 数据，Core 能力随应用进程运行。

本仓库只发布公共库与连接器，不提供独立 Core 启动命令。维护连接层可运行 `pnpm build:connector`、`pnpm typecheck`、`pnpm test:connector`；独立模型与任务操作请在目标工坊中完成。

DSH 包仍使用 `@dsh-plugin-fpl/dsh-core` 名称，供现有工坊注入 `ctx.dshCore`；它提供应用注册、原生工具、各工坊生命周期和 DSH 文件传输。旧 Core endpoint、配对凭据及统一账号服务配置已退役，不能作为正常运行入口。迁移保全的旧实例数据保持离线，不能当作新账号初始化来源。

## 运行时操作说明

语义一致的连接器可以复用无依赖纯子出口，不加载 DSH 传输或启动服务：

```js
import { describeOperation } from "@dsh-plugin-fpl/dsh-core/dsh-runtime/operation-description";

const description = describeOperation(selectedOperation, schemas);
```

独立运行库也提供 `@fpl/dsh-runtime/operation-description`。宿主传入已选定的 OpenAPI 操作对象与本地 schema 字典，函数返回 `{ operation, schemas }`，按既有遍历顺序收集可达引用，缺少的组件保留原引用。函数不修改输入、不读取规范、不查找操作，也不执行权限检查；这些仍由宿主负责。操作说明语义不同的适配器保留自身规则，不以说明生成代替工具执行验收。

## 使用与开发文档

| 入口 | 内容 |
| --- | --- |
| [使用、运行与维护](docs/usage-and-maintenance.md) | 工坊内运行、账号、存储与 DSH 接入 |
| [产品内嵌 Core](docs/embedded.md) | 工坊中的公共 Go 库与 UI |
| [当前架构与目录](docs/current-architecture.md) | 公共包真实位置、职责与启动边界 |
| [能力盘点](docs/scope.md) | 支持协议、本地模型与运行条件 |
| [API 契约](docs/api.md) | 公共 HTTP、任务与资源接口 |
| [集成中心](docs/integrations.md) | 工具 API、MCP、Skill 和外部连接 |
| [展示素材说明](docs/readme-media.md) | 封面与功能图来源 |

<a id="ecosystem"></a>

## 让创作继续

[视觉创作工坊](https://github.com/future-props-lab/visual-workshop) · [视频剪辑工坊](https://github.com/future-props-lab/video-editor) · [演示工坊](https://github.com/future-props-lab/presentation-workshop) · [思绪工坊](https://github.com/future-props-lab/thought-workshop) · [Galgame 工坊](https://github.com/future-props-lab/galgame-workshop) · [录音标注工坊](https://github.com/future-props-lab/audio-annotation)

公共能力：[FPL Core](https://github.com/future-props-lab/fpl-core) · 整套项目：[未来道具研究所](https://github.com/future-props-lab/fpl-workspace)


目录与文件归档说明见[目录导航](.agent-workbench/structure.md)。

公共包、兼容入口和本地预览见[模块与构建入口](.agent-workbench/system/component-layout.md)，联合验收见[跨工坊验收](tests/integration/README.md)。

模型接口与 SDK、ACP / A2A 接入和旧模型迁移见 [标准协议接入说明](docs/standard-model-protocols.md)。
