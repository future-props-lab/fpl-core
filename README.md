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

FPL Core 提供公共模型、编程智能体、本地模型、任务与资源能力。你可以独立运行看板，也可以把公共 Core 内嵌在工坊里，集中管理创作需要的连接与配置。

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

## 启动独立看板

准备 Git、Node.js 22+、pnpm 和 uv，然后执行：

```sh
git clone https://github.com/future-props-lab/fpl-core.git
cd fpl-core
pnpm install --frozen-lockfile
pnpm setup:service
pnpm build
pnpm start
```

打开 [本机看板](http://127.0.0.1:9310)，默认免密进入本机所有者。各工坊的桌面入口已内嵌公共 Core；使用工坊时，按对应项目 README 安装即可。

本地 MLX / Metal 模型需要 Apple Silicon 与 macOS 15+；不同模型的硬件和运行条件见[能力盘点](docs/scope.md)。

<a id="documentation"></a>

## 使用与开发文档

| 入口 | 内容 |
| --- | --- |
| [使用、运行与维护](docs/usage-and-maintenance.md) | 独立服务、看板、账号、存储与 DSH 接入 |
| [产品内嵌 Core](docs/embedded.md) | 工坊中的公共 Python 包与 UI |
| [能力盘点](docs/scope.md) | 支持协议、本地模型与运行条件 |
| [API 契约](docs/api.md) | 公共 HTTP、任务与资源接口 |
| [集成中心](docs/integrations.md) | 工具 API、MCP、Skill 和外部连接 |
| [展示素材说明](docs/readme-media.md) | 封面与功能图来源 |

<a id="ecosystem"></a>

## 让创作继续

[视觉创作工坊](https://github.com/future-props-lab/visual-workshop) · [视频剪辑工坊](https://github.com/future-props-lab/video-editor) · [演示工坊](https://github.com/future-props-lab/presentation-workshop) · [思绪工坊](https://github.com/future-props-lab/thought-workshop) · [Galgame 工坊](https://github.com/future-props-lab/galgame-workshop) · [录音标注工坊](https://github.com/future-props-lab/audio-annotation)

公共能力：[FPL Core](https://github.com/future-props-lab/fpl-core) · 整套项目：[未来道具研究所](https://github.com/future-props-lab/fpl-workspace)


目录与文件归档说明见[目录导航](.agent-workbench/structure.md)。

公共包、兼容入口和本地预览见[模块与构建入口](docs/component-layout.md)，联合验收见[跨工坊验收](tests/integration/README.md)。

模型接口与 SDK、ACP / A2A 接入和旧模型迁移见 [标准协议接入说明](docs/standard-model-protocols.md)。
