# Core 标准协议与 SDK 接入

按已确认方案改造嵌入式 Core，模型采用 OpenAI 兼容 SDK、视频采用 LiteLLM videos 合约，本机智能体采用 ACP、远程智能体采用 A2A。撤下旧非兼容主动路由、内置 TTS 和实时通话，保留历史和数据。

<!-- awb-acceptance:start -->
## 验收标准

| 标识 | 标准 |
| --- | --- |
| models | 标准模型接入支持文本、图像、音频、视频及资源输入输出，未知结果不自动重提。 |
| agents | 本机 ACP 和远程 A2A 通过现成 SDK 接入，保留权限、任务状态和续接回执。 |
| retirement | 旧不兼容路由、实时通话和内置本地 TTS 不再主动执行，模型文件、原任务和历史结果保留。 |
| consumers | 公开 SDK、契约和 Core 前端配置同步，完成适用构建与隔离验证。 |
| studio | 采用用户选定第 2 套工作台，核对宽窄屏明暗主题、媒体预览、草稿和未知回执恢复。 |
| installation | 固定远程 Core 与六工坊版本组合，核对正式入口更新、原账号连续及实际安装状态；未切换项明确保留。 |

## 验证记录

### 2026-12-09T01:44:04+08:00 · core-standard-protocol-build-final

代码版本 0.5.0-working-tree

- 标准模型接入支持文本、图像、音频、视频及资源输入输出，未知结果不自动重提。 · 通过
- 本机 ACP 和远程 A2A 通过现成 SDK 接入，保留权限、任务状态和续接回执。 · 通过
- 旧不兼容路由、实时通话和内置本地 TTS 不再主动执行，模型文件、原任务和历史结果保留。 · 通过
- 公开 SDK、契约和 Core 前端配置同步，完成适用构建与隔离验证。 · 通过

### 2026-12-09T12:25:00+08:00 · core-standard-protocol-delivery-20261209

代码版本 0.5.0-standard-studio-delivery

- 标准模型接入支持文本、图像、音频、视频及资源输入输出，未知结果不自动重提。 · 通过
- 本机 ACP 和远程 A2A 通过现成 SDK 接入，保留权限、任务状态和续接回执。 · 通过
- 旧不兼容路由、实时通话和内置本地 TTS 不再主动执行，模型文件、原任务和历史结果保留。 · 通过
- 公开 SDK、契约和 Core 前端配置同步，完成适用构建与隔离验证。 · 通过
- 采用用户选定第 2 套工作台，核对宽窄屏明暗主题、媒体预览、草稿和未知回执恢复。 · 通过
- 固定远程 Core 与六工坊版本组合，核对正式入口更新、原账号连续及实际安装状态；未切换项明确保留。 · 阻塞 · 远程推送按用户决定暂缓；本地 gitlink 与锁文件已固定，三个 Go 入口、两个 Python 兼容入口和视觉保留项已核对，待推送后复核远程组合。

### 2026-12-09T12:35:00+08:00 · core-standard-protocol-delivery-final-20261209

代码版本 0.5.0-standard-studio-delivery

- 标准模型接入支持文本、图像、音频、视频及资源输入输出，未知结果不自动重提。 · 通过
- 本机 ACP 和远程 A2A 通过现成 SDK 接入，保留权限、任务状态和续接回执。 · 通过
- 旧不兼容路由、实时通话和内置本地 TTS 不再主动执行，模型文件、原任务和历史结果保留。 · 通过
- 公开 SDK、契约和 Core 前端配置同步，完成适用构建与隔离验证。 · 通过
- 采用用户选定第 2 套工作台，核对宽窄屏明暗主题、媒体预览、草稿和未知回执恢复。 · 通过
- 固定远程 Core 与六工坊版本组合，核对正式入口更新、原账号连续及实际安装状态；未切换项明确保留。 · 阻塞 · 远程推送按用户决定暂缓；本地 gitlink 与锁文件已固定，三个 Go 入口、两个 Python 兼容入口和视觉保留项已核对，待推送后复核远程组合。

## 代码审核

核对标准模型/智能体/退役/调用方实现与测试；核对安装后入口指纹、明暗与宽窄屏截图、媒体预览、草稿保护与未知回执恢复；隔离组合检出并构建通过。未将真实付费模型、视觉后端切换或远程推送写作已验证。

## 交付与后续

Core d73e899（本地提交，未推送）完成标准模型、ACP/A2A 与退役；六工坊调用方采用共享工作台与更新提示。剪辑/演示/思绪已切换 Go 0.6.0-dev 并核对页面指纹；Galgame/录音为显式 Python 兼容入口，页面已更新；视觉旧实例按未知远端结果与进行中任务显式保留。隔离组合按 workshops.lock.json 检出并构建通过。远程推送按用户决定暂缓，推送后再核对远程组合。

<details>
<summary>验收结构数据</summary>

```xml
<acceptance>
  <id>core-standard-protocol</id>
  <title>Core 标准协议与 SDK 接入</title>
  <description>按已确认方案改造嵌入式 Core，模型采用 OpenAI 兼容 SDK、视频采用 LiteLLM videos 合约，本机智能体采用 ACP、远程智能体采用 A2A。撤下旧非兼容主动路由、内置 TTS 和实时通话，保留历史和数据。</description>
  <version>0.5.0-standard-studio-delivery</version>
  <status>active</status>
  <verification>
    <kind>api</kind>
  </verification>
  <design>
    <confirmedAt>2026-12-09</confirmedAt>
  </design>
  <closure>
    <documents>
      <document>
        <file>docs/api.md</file>
        <status>synced</status>
        <hash>8184b4b80e0ab28089a25840b56e132970e84515bd3cf5997644d396081a1e76</hash>
      </document>
      <document>
        <file>docs/standard-model-protocols.md</file>
        <status>synced</status>
        <hash>9b9486051369615292ce164ca687096f09d6f4d081bb20eb031e094a87a8f506</hash>
      </document>
    </documents>
    <planning>
      <status>recorded</status>
      <file>docs/standard-model-protocols.md</file>
      <hash>9b9486051369615292ce164ca687096f09d6f4d081bb20eb031e094a87a8f506</hash>
    </planning>
    <cleanup>
      <status>done</status>
      <summary>保留既有未提交改动与未知任务；临时测试服务由各测试清理；视觉旧实例继续运行；未改写历史实测轮次。</summary>
    </cleanup>
  </closure>
  <criteria>
    <criterion>
      <id>models</id>
      <text>标准模型接入支持文本、图像、音频、视频及资源输入输出，未知结果不自动重提。</text>
    </criterion>
    <criterion>
      <id>agents</id>
      <text>本机 ACP 和远程 A2A 通过现成 SDK 接入，保留权限、任务状态和续接回执。</text>
    </criterion>
    <criterion>
      <id>retirement</id>
      <text>旧不兼容路由、实时通话和内置本地 TTS 不再主动执行，模型文件、原任务和历史结果保留。</text>
    </criterion>
    <criterion>
      <id>consumers</id>
      <text>公开 SDK、契约和 Core 前端配置同步，完成适用构建与隔离验证。</text>
    </criterion>
    <criterion>
      <id>studio</id>
      <text>采用用户选定第 2 套工作台，核对宽窄屏明暗主题、媒体预览、草稿和未知回执恢复。</text>
    </criterion>
    <criterion>
      <id>installation</id>
      <text>固定远程 Core 与六工坊版本组合，核对正式入口更新、原账号连续及实际安装状态；未切换项明确保留。</text>
    </criterion>
  </criteria>
  <review>
    <status>passed</status>
    <version>0.5.0-standard-studio-delivery</version>
    <reviewer>Claude（自审）</reviewer>
    <summary>核对标准模型/智能体/退役/调用方实现与测试；核对安装后入口指纹、明暗与宽窄屏截图、媒体预览、草稿保护与未知回执恢复；隔离组合检出并构建通过。未将真实付费模型、视觉后端切换或远程推送写作已验证。</summary>
  </review>
  <delivery>Core d73e899（本地提交，未推送）完成标准模型、ACP/A2A 与退役；六工坊调用方采用共享工作台与更新提示。剪辑/演示/思绪已切换 Go 0.6.0-dev 并核对页面指纹；Galgame/录音为显式 Python 兼容入口，页面已更新；视觉旧实例按未知远端结果与进行中任务显式保留。隔离组合按 workshops.lock.json 检出并构建通过。远程推送按用户决定暂缓，推送后再核对远程组合。</delivery>
  <runs>
    <run>
      <id>core-standard-protocol-build-final</id>
      <at>2026-12-09T01:44:04+08:00</at>
      <version>0.5.0-working-tree</version>
      <branch>main</branch>
      <environment>macOS arm64；Go 1.27.4；Python 3.13.15；Node 24；Chrome。隔离目录、账号与协议夹具，未使用真实账号或付费模型。</environment>
      <preparation>保留已有工作树并保存 baseline 快照；本机原品牌资源逐字节比对；临时测试服务器均已由测试清理。</preparation>
      <reportRoot>.local/core-standard-protocol-20261209/report</reportRoot>
      <reportFile>.local/core-standard-protocol-20261209/report/report.html</reportFile>
      <results>
        <result>
          <criterionId>models</criterionId>
          <standard>标准模型接入支持文本、图像、音频、视频及资源输入输出，未知结果不自动重提。</standard>
          <status>passed</status>
          <evidenceList>
            <evidence>
              <title>标准协议构建验收报告</title>
              <file>.local/core-standard-protocol-20261209/report/report.html</file>
              <hash>b5b0fda65eb1f7a8d580ecffde4136b1b800059ceee51ecbe58d74b5ab62374f</hash>
            </evidence>
          </evidenceList>
        </result>
        <result>
          <criterionId>agents</criterionId>
          <standard>本机 ACP 和远程 A2A 通过现成 SDK 接入，保留权限、任务状态和续接回执。</standard>
          <status>passed</status>
          <evidenceList>
            <evidence>
              <title>标准协议构建验收报告</title>
              <file>.local/core-standard-protocol-20261209/report/report.html</file>
              <hash>b5b0fda65eb1f7a8d580ecffde4136b1b800059ceee51ecbe58d74b5ab62374f</hash>
            </evidence>
          </evidenceList>
        </result>
        <result>
          <criterionId>retirement</criterionId>
          <standard>旧不兼容路由、实时通话和内置本地 TTS 不再主动执行，模型文件、原任务和历史结果保留。</standard>
          <status>passed</status>
          <evidenceList>
            <evidence>
              <title>标准协议构建验收报告</title>
              <file>.local/core-standard-protocol-20261209/report/report.html</file>
              <hash>b5b0fda65eb1f7a8d580ecffde4136b1b800059ceee51ecbe58d74b5ab62374f</hash>
            </evidence>
          </evidenceList>
        </result>
        <result>
          <criterionId>consumers</criterionId>
          <standard>公开 SDK、契约和 Core 前端配置同步，完成适用构建与隔离验证。</standard>
          <status>passed</status>
          <evidenceList>
            <evidence>
              <title>标准协议构建验收报告</title>
              <file>.local/core-standard-protocol-20261209/report/report.html</file>
              <hash>b5b0fda65eb1f7a8d580ecffde4136b1b800059ceee51ecbe58d74b5ab62374f</hash>
            </evidence>
          </evidenceList>
        </result>
      </results>
      <cases>
        <case>
          <id>core-standard-models</id>
          <criterionId>models</criterionId>
          <title>标准模型接入支持文本、图像、音频、视频及资源输入输出，未知结果不自动重提。</title>
          <status>passed</status>
          <role>隔离测试账号/应用</role>
          <device>macOS arm64</device>
          <steps>
            <step>
              <text>运行标准模型 SDK 和任务恢复测试</text>
              <expected>满足当前验收标准，未知结果不自动重提，原数据保留</expected>
              <actual>相关自动化全部通过；完整命令和边界见报告</actual>
            </step>
          </steps>
        </case>
        <case>
          <id>core-standard-agents</id>
          <criterionId>agents</criterionId>
          <title>本机 ACP 和远程 A2A 通过现成 SDK 接入，保留权限、任务状态和续接回执。</title>
          <status>passed</status>
          <role>隔离测试账号/应用</role>
          <device>macOS arm64</device>
          <steps>
            <step>
              <text>运行 ACP stdio 端到端、A2A 等待/续发/SSE 和工具权限测试</text>
              <expected>满足当前验收标准，未知结果不自动重提，原数据保留</expected>
              <actual>相关自动化全部通过；完整命令和边界见报告</actual>
            </step>
          </steps>
        </case>
        <case>
          <id>core-standard-retirement</id>
          <criterionId>retirement</criterionId>
          <title>旧不兼容路由、实时通话和内置本地 TTS 不再主动执行，模型文件、原任务和历史结果保留。</title>
          <status>passed</status>
          <role>隔离测试账号/应用</role>
          <device>macOS arm64</device>
          <steps>
            <step>
              <text>运行退役拦截、原视频只读核对和本地 TTS 权重/暂存保全测试</text>
              <expected>满足当前验收标准，未知结果不自动重提，原数据保留</expected>
              <actual>相关自动化全部通过；完整命令和边界见报告</actual>
            </step>
          </steps>
        </case>
        <case>
          <id>core-standard-consumers</id>
          <criterionId>consumers</criterionId>
          <title>公开 SDK、契约和 Core 前端配置同步，完成适用构建与隔离验证。</title>
          <status>passed</status>
          <role>隔离测试账号/应用</role>
          <device>macOS arm64</device>
          <steps>
            <step>
              <text>生成契约、检查公开类型和消费端，运行连接层、浏览器和本机品牌构建</text>
              <expected>满足当前验收标准，未知结果不自动重提，原数据保留</expected>
              <actual>相关自动化全部通过；完整命令和边界见报告</actual>
            </step>
          </steps>
        </case>
      </cases>
      <sources>
        <source>
          <file>go.mod</file>
          <hash>b6fd1be654229182eeea462a7f62f841804c77359738221252b5e95acd065386</hash>
        </source>
        <source>
          <file>protocol/execution.go</file>
          <hash>8755c84f059464d68f9d847da21db9af4a87332afd2df43baa7939315d7c6932</hash>
        </source>
        <source>
          <file>client/execution.go</file>
          <hash>6f5ed15432d82dfc3a7e52504d815df46cab62157e974291900f3f5c033ed294</hash>
        </source>
        <source>
          <file>internal/execution/standard_sdk.go</file>
          <hash>b642356ebba693d9355ee25a604171de8e025e3fc73c5a73e761dfc688951fb3</hash>
        </source>
        <source>
          <file>internal/execution/standard_video.go</file>
          <hash>d1dc63c44a5f921dda3a1475bcf8ca60fe4856df5f184edc40ee083979b86192</hash>
        </source>
        <source>
          <file>internal/execution/a2a_sdk.go</file>
          <hash>4357146984f83576afeeca0855c35f225a062e540cf8b4ba3aab53c8b166cb4d</hash>
        </source>
        <source>
          <file>internal/execution/agent_continue.go</file>
          <hash>579c67e04ce14abd9c4cb174689b00d575d9f5895850de6f42419fdd7dfae43e</hash>
        </source>
        <source>
          <file>internal/catalog/standard_retirement.go</file>
          <hash>f165dcfa45de21583a8dd617c94b9a0fcb747a5b6070d8f37dabc4d00137d796</hash>
        </source>
        <source>
          <file>engines/agent/fpl_agent_engine/host/agent_execution/cli/acp_sdk.py</file>
          <hash>e32464aeb4a7e5cf7dd56c4daf865d971d4a44ed204ce25d98bd551fccd798a1</hash>
        </source>
        <source>
          <file>engines/agent/fpl_agent_engine/host/agent_execution/cli/standard_acp.py</file>
          <hash>bae4e4312e0e51c940fe7c76f91fd76f68f38444aa1e37f18128376024422967</hash>
        </source>
        <source>
          <file>python/dsh_core_worker/standard_retirement.py</file>
          <hash>34bb584308df9624d67aa0b1d2a0e8d6a90cbb16baf0878603b57fae9d7480f7</hash>
        </source>
        <source>
          <file>web/src/features/models/conversation/ModelTestPage.tsx</file>
          <hash>92a2b4fb139b47711976f82687d7a5c3b2fd09cfced6e633d161ecc1e59148fa</hash>
        </source>
        <source>
          <file>web/src/features/code-agents/AgentTest.tsx</file>
          <hash>dc40ad56f69449f7533ee8b7eea35f7ecb821f4da6c2072ea049d1c4fe66874a</hash>
        </source>
      </sources>
      <snapshot></snapshot>
      <bundle>
        <root>.agent-workbench/evidence/core-standard-protocol/core-standard-protocol-build-final-658a98f82f4ca642</root>
        <files>
          <asset>
            <file>.local/core-standard-protocol-20261209/report/browser.log</file>
            <hash>5aab335f9573cf655af4b9a12115ad579d4d8a42d6b745699db6c5f9c638cb31</hash>
            <size>510</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report/build.log</file>
            <hash>97bc7d254e749d1e2e8d84bb27392277480465b6b0ab7126b22ebb9b1f8f891a</hash>
            <size>9304</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report/connector-tests.log</file>
            <hash>61e9bb5aad5face84705559ddfbec2bcae1a556c03182d147c86f98e1ffeee7a</hash>
            <size>9451</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report/connector-typecheck.log</file>
            <hash>8366207267355d3e3d5bf3bf6e8c94c5f93f6078c34f08973fa2b38cdda6cc92</hash>
            <size>15</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report/consumer.log</file>
            <hash>07513f3c6391de8ab26730be4ca224e5e3e226f5c878542770a55733ad5d8a15</hash>
            <size>148</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report/contracts.log</file>
            <hash>ea633d917c30df8cbfa12b7ecbcbb360238e0533240d61ab6bcd15d341069b45</hash>
            <size>153</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report/go-suite-final.log</file>
            <hash>4a078879c2263276884351054776251c959bd5b83d1ba25a507abda15d85b168</hash>
            <size>5232</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report/python-suite.log</file>
            <hash>9d7c70cf3a41deae5fd3e87f8a0a2f351e9d2baf8f5ecb2c0c18c2d0d741cb25</hash>
            <size>919</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report/report.html</file>
            <hash>b5b0fda65eb1f7a8d580ecffde4136b1b800059ceee51ecbe58d74b5ab62374f</hash>
            <size>3626</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report/screenshots/models-dark-1440.png</file>
            <hash>8d8f6ca227fe3a10549fa76a409918d260edd9ce5405d76b5e9441e99abacbcc</hash>
            <size>225097</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report/screenshots/models-dark-390.png</file>
            <hash>f57825b364c107a94b813d3c300e3628f02771cb3f43237a202507925f78246b</hash>
            <size>137211</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report/screenshots/models-light-1440.png</file>
            <hash>d2137a3dddda23faf2b596fffec307da30f28e9fbdec6856a06e1a62f97c3b11</hash>
            <size>215858</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report/screenshots/models-light-390.png</file>
            <hash>35b288f0a22f5407f6b298e2dda720601132f20706fc3a3b0005258beb4f8b48</hash>
            <size>112204</size>
          </asset>
        </files>
      </bundle>
    </run>
    <run>
      <id>core-standard-protocol-delivery-20261209</id>
      <at>2026-12-09T12:25:00+08:00</at>
      <version>0.5.0-standard-studio-delivery</version>
      <branch>main</branch>
      <environment>macOS arm64；Go 1.27.4；Python 3.13.15；Node 24；Chrome。本机原账号与隔离夹具，未调用真实付费模型。</environment>
      <preparation>重建共享 Core UI 与六工坊候选页面；五个已安装入口就地部署新页面；视觉仅构建候选未切换；隔离组合自本地提供方检出。</preparation>
      <reportRoot>.local/core-standard-protocol-20261209/report-delivery</reportRoot>
      <reportFile>.local/core-standard-protocol-20261209/report-delivery/report.html</reportFile>
      <results>
        <result>
          <criterionId>models</criterionId>
          <standard>标准模型接入支持文本、图像、音频、视频及资源输入输出，未知结果不自动重提。</standard>
          <status>passed</status>
          <evidenceList>
            <evidence>
              <title>Go 全量回归</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/go-final.log</file>
              <hash>de7af15a2d96fb3016e42708ecd93567ea555cc3ea6f5df158eac24fbb45046f</hash>
            </evidence>
            <evidence>
              <title>模型选择器（已安装入口）</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/picker-light-1440.png</file>
              <hash>bcfdfaa73581d6c631ad1b2f069e59de33ab25e49f1d6bc5488ebe66a1a4789a</hash>
            </evidence>
          </evidenceList>
        </result>
        <result>
          <criterionId>agents</criterionId>
          <standard>本机 ACP 和远程 A2A 通过现成 SDK 接入，保留权限、任务状态和续接回执。</standard>
          <status>passed</status>
          <evidenceList>
            <evidence>
              <title>Python 全量回归</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/python-final.log</file>
              <hash>726e896909f842533cffaaa887222b1b94c93aba774f65150ed169db284012ca</hash>
            </evidence>
            <evidence>
              <title>智能体结果与回执恢复</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-agent-result.jpg</file>
              <hash>9c4aee25aa82ba9d75cd093d7b57df150386b229a79402bd30efde522eea6a64</hash>
            </evidence>
          </evidenceList>
        </result>
        <result>
          <criterionId>retirement</criterionId>
          <standard>旧不兼容路由、实时通话和内置本地 TTS 不再主动执行，模型文件、原任务和历史结果保留。</standard>
          <status>passed</status>
          <evidenceList>
            <evidence>
              <title>退役与连接层回归</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/connector-final.log</file>
              <hash>67b5ec2f921ef5e3c9a96d833569b04a4ecbbf1f3f589c70bb831c795b3068d2</hash>
            </evidence>
          </evidenceList>
        </result>
        <result>
          <criterionId>consumers</criterionId>
          <standard>公开 SDK、契约和 Core 前端配置同步，完成适用构建与隔离验证。</standard>
          <status>passed</status>
          <evidenceList>
            <evidence>
              <title>契约与前端构建</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/build-final.log</file>
              <hash>1084d2fceceaca5431017dbdd75f3422a20bbee523f4c8deef7e4b44a898edb9</hash>
            </evidence>
            <evidence>
              <title>类型检查</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/typecheck-final.log</file>
              <hash>8366207267355d3e3d5bf3bf6e8c94c5f93f6078c34f08973fa2b38cdda6cc92</hash>
            </evidence>
          </evidenceList>
        </result>
        <result>
          <criterionId>studio</criterionId>
          <standard>采用用户选定第 2 套工作台，核对宽窄屏明暗主题、媒体预览、草稿和未知回执恢复。</standard>
          <status>passed</status>
          <evidenceList>
            <evidence>
              <title>安装后工作台 · 浅色 1440</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-light-1440.png</file>
              <hash>fbca565dc536149a097b063eba6273b31c145474c5d0dae2ecebda79ceefdea7</hash>
            </evidence>
            <evidence>
              <title>安装后工作台 · 深色 1440</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-dark-1440.png</file>
              <hash>12141d86104dbcad7fc459ab5b7ccf4a43333bbedc20a7148f1f3ecd63e27ebf</hash>
            </evidence>
            <evidence>
              <title>安装后工作台 · 浅色 390</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-light-390.png</file>
              <hash>98aa828dc8614f4c78f486d5c2ab1b7b5607845c1426dfe70a54d6fd28f03c9e</hash>
            </evidence>
            <evidence>
              <title>安装后工作台 · 深色 390</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-dark-390.png</file>
              <hash>0fc09f9ecd1ca03e499623828cdbfb717d699f102b0840426f97548a3d398bef</hash>
            </evidence>
            <evidence>
              <title>媒体与参考素材预览</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-reference-comparison-final.jpg</file>
              <hash>f13fdfdd568e116ed8350db6ec93393e4ef14daf5877e59168224224263db367</hash>
            </evidence>
            <evidence>
              <title>未知回执恢复</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-receipt-after-reload.jpg</file>
              <hash>81ada0ededd0f54c38cac4677ac89a7fa84df030cc871819e251b87cbf245f92</hash>
            </evidence>
            <evidence>
              <title>草稿与编辑器测试</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/studio-draft-tests.log</file>
              <hash>e13e0707f2225bd2a81e3a606e562e41afa5eaa7d1c6a768934e7111e3748ac9</hash>
            </evidence>
          </evidenceList>
        </result>
        <result>
          <criterionId>installation</criterionId>
          <standard>固定远程 Core 与六工坊版本组合，核对正式入口更新、原账号连续及实际安装状态；未切换项明确保留。</standard>
          <status>blocked</status>
          <reason>远程推送按用户决定暂缓；本地 gitlink 与锁文件已固定，三个 Go 入口、两个 Python 兼容入口和视觉保留项已核对，待推送后复核远程组合。</reason>
          <evidenceList>
            <evidence>
              <title>安装状态核对</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/receipts/installation-state.json</file>
              <hash>661124df0e479c451a890fe948583962ce1a1665f2474f755075b90efcb0e006</hash>
            </evidence>
            <evidence>
              <title>页面部署回执</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/receipts/web-install.json</file>
              <hash>16ef2c0db5c81d51ea0128f61f46ca062216abc8c5aa84f4cc9f7c3423e27864</hash>
            </evidence>
            <evidence>
              <title>版本与推送回执</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/receipts/pin-receipt.json</file>
              <hash>38a79e4822b7b6ae13f10e7875e9a0a106417270d33e8f47f796c5f5fa0692eb</hash>
            </evidence>
          </evidenceList>
        </result>
      </results>
      <cases>
        <case>
          <id>core-standard-models</id>
          <criterionId>models</criterionId>
          <title>标准模型接入与未知结果不重提</title>
          <status>passed</status>
          <role>本机所有者</role>
          <device>macOS arm64</device>
          <steps>
            <step>
              <text>运行 Go/Python 标准模型、任务恢复与媒体回归</text>
              <expected>全部通过，未知结果不自动重提</expected>
              <actual>Go 全量与 Python 330 项通过；截图见报告</actual>
            </step>
          </steps>
          <evidenceList>
            <evidence>
              <title>模型选择器</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/picker-light-1440.png</file>
            </evidence>
          </evidenceList>
        </case>
        <case>
          <id>core-standard-agents</id>
          <criterionId>agents</criterionId>
          <title>ACP/A2A 接入与续接回执</title>
          <status>passed</status>
          <role>本机所有者</role>
          <device>macOS arm64</device>
          <steps>
            <step>
              <text>运行 ACP 端到端、A2A 等待/续发与工具权限测试</text>
              <expected>权限、任务状态和续接回执保留</expected>
              <actual>自动化通过；智能体回执截图见报告</actual>
            </step>
          </steps>
          <evidenceList>
            <evidence>
              <title>智能体结果</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-agent-result.jpg</file>
            </evidence>
          </evidenceList>
        </case>
        <case>
          <id>core-standard-retirement</id>
          <criterionId>retirement</criterionId>
          <title>旧入口退役与数据保全</title>
          <status>passed</status>
          <role>本机所有者</role>
          <device>macOS arm64</device>
          <steps>
            <step>
              <text>运行退役拦截、原视频只读与本地 TTS 保全测试</text>
              <expected>不再主动执行，历史与模型文件保留</expected>
              <actual>自动化通过</actual>
            </step>
          </steps>
          <evidenceList>
            <evidence>
              <title>连接层回归</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/connector-final.log</file>
            </evidence>
          </evidenceList>
        </case>
        <case>
          <id>core-standard-consumers</id>
          <criterionId>consumers</criterionId>
          <title>公开契约与调用方同步</title>
          <status>passed</status>
          <role>本机所有者</role>
          <device>macOS arm64</device>
          <steps>
            <step>
              <text>生成契约并运行消费者、类型检查与品牌构建</text>
              <expected>公开接口和前端配置同步</expected>
              <actual>构建与类型检查通过</actual>
            </step>
          </steps>
          <evidenceList>
            <evidence>
              <title>前端构建</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/build-final.log</file>
            </evidence>
          </evidenceList>
        </case>
        <case>
          <id>core-standard-studio</id>
          <criterionId>studio</criterionId>
          <title>第 2 套工作台页面核对</title>
          <status>passed</status>
          <role>本机所有者</role>
          <device>macOS arm64 / Chrome</device>
          <steps>
            <step>
              <text>打开安装后的思绪工坊模型工作台，切换浅色/深色与 1440/390</text>
              <expected>布局可用，无页面脚本错误</expected>
              <actual>四组截图无 pageerror；媒体预览、草稿与未知回执证据见报告</actual>
            </step>
          </steps>
          <evidenceList>
            <evidence>
              <title>安装后深色 1440</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-dark-1440.png</file>
            </evidence>
          </evidenceList>
        </case>
        <case>
          <id>core-standard-installation</id>
          <criterionId>installation</criterionId>
          <title>入口安装状态与版本组合</title>
          <status>blocked</status>
          <reason>远程推送暂缓；本地组合与安装已核对，推送后需复核远程提交。</reason>
          <role>本机所有者</role>
          <device>macOS arm64</device>
          <steps>
            <step>
              <text>核对三个 Go 入口、两个 Python 入口与视觉保留项，并检出隔离组合</text>
              <expected>入口页面与回执一致，组合可构建</expected>
              <actual>三个 Go 入口 ready 且指纹一致；两个 Python 入口页面已更新；视觉保留；隔离组合构建通过；远程未推送</actual>
            </step>
          </steps>
          <evidenceList>
            <evidence>
              <title>安装状态</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/receipts/installation-state.json</file>
            </evidence>
          </evidenceList>
        </case>
      </cases>
      <snapshot></snapshot>
      <bundle>
        <root>.agent-workbench/evidence/core-standard-protocol/core-standard-protocol-delivery-20261209-3b8fd6e2e8b09dc6</root>
        <files>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/build-final.log</file>
            <hash>1084d2fceceaca5431017dbdd75f3422a20bbee523f4c8deef7e4b44a898edb9</hash>
            <size>9304</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/connector-final.log</file>
            <hash>67b5ec2f921ef5e3c9a96d833569b04a4ecbbf1f3f589c70bb831c795b3068d2</hash>
            <size>10914</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/editor-update-tests-final.log</file>
            <hash>dc96b1784a628ea18049adc4f85e0b34cf1b8b4b5469d5adbfb9039c5d6323ef</hash>
            <size>2614</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/embedded-studio-bridge-final.log</file>
            <hash>a0885ba7486855312b28f171dd5fbe8b10adf194447fb816bd12582bb4b2d49c</hash>
            <size>6131</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/go-final.log</file>
            <hash>de7af15a2d96fb3016e42708ecd93567ea555cc3ea6f5df158eac24fbb45046f</hash>
            <size>5203</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/isolated-combination-build.log</file>
            <hash>b6d5526d9258d015bc0464d11b30cb6afc612c391208246100ddcfcfec32ce22</hash>
            <size>171</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/prepare-combination.log</file>
            <hash>f35d2cf2442a7506127d27acd441eb8d302f7a47ab4e395488f6634d8e60d6a3</hash>
            <size>1608</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/python-final.log</file>
            <hash>726e896909f842533cffaaa887222b1b94c93aba774f65150ed169db284012ca</hash>
            <size>919</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/studio-and-editor-tests.log</file>
            <hash>88ffc978936c1ff1b6472005fc8a8a0b8214160cc65c334df5ff3e8c9decc5e8</hash>
            <size>1475</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/studio-draft-tests.log</file>
            <hash>e13e0707f2225bd2a81e3a606e562e41afa5eaa7d1c6a768934e7111e3748ac9</hash>
            <size>346</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/studio-typecheck.log</file>
            <hash>e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855</hash>
            <size>0</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/typecheck-final.log</file>
            <hash>8366207267355d3e3d5bf3bf6e8c94c5f93f6078c34f08973fa2b38cdda6cc92</hash>
            <size>15</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/receipts/installation-state.json</file>
            <hash>661124df0e479c451a890fe948583962ce1a1665f2474f755075b90efcb0e006</hash>
            <size>3463</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/receipts/isolated-combination-revisions.json</file>
            <hash>fc4bd181b45f2f9142b02a7d78524dd913450c21c7ae1e79e1cae06808ef22a3</hash>
            <size>514</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/receipts/native-install.json</file>
            <hash>ab65adbff3873b9fcea6b67d4317f5585ce0f8eaaeac31b034ea4b06423ce00b</hash>
            <size>421</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/receipts/pin-receipt.json</file>
            <hash>38a79e4822b7b6ae13f10e7875e9a0a106417270d33e8f47f796c5f5fa0692eb</hash>
            <size>1601</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/receipts/web-install.json</file>
            <hash>16ef2c0db5c81d51ea0128f61f46ca062216abc8c5aa84f4cc9f7c3423e27864</hash>
            <size>1260</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/report.html</file>
            <hash>53fe6107056baf2dab3cb3d92dd2c82a805e81c06a19f8522822defb4ffff858</hash>
            <size>7553</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-dark-1440.png</file>
            <hash>12141d86104dbcad7fc459ab5b7ccf4a43333bbedc20a7148f1f3ecd63e27ebf</hash>
            <size>99317</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-dark-390.png</file>
            <hash>0fc09f9ecd1ca03e499623828cdbfb717d699f102b0840426f97548a3d398bef</hash>
            <size>57136</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-light-1440.png</file>
            <hash>fbca565dc536149a097b063eba6273b31c145474c5d0dae2ecebda79ceefdea7</hash>
            <size>97667</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-light-390.png</file>
            <hash>98aa828dc8614f4c78f486d5c2ab1b7b5607845c1426dfe70a54d6fd28f03c9e</hash>
            <size>54937</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/picker-dark-390.png</file>
            <hash>ba7cd1cf9fe82e620957bf6c371ea49731e3a78bf4bd36aa2b6beac4b5d194d8</hash>
            <size>59407</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/picker-light-1440.png</file>
            <hash>bcfdfaa73581d6c631ad1b2f069e59de33ab25e49f1d6bc5488ebe66a1a4789a</hash>
            <size>92340</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-agent-receipt-after-reload.jpg</file>
            <hash>acafaf8d0645233c81c0d7375e17782f343aca7bdf1ec9e33f05e9375ceb2418</hash>
            <size>65945</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-agent-result.jpg</file>
            <hash>9c4aee25aa82ba9d75cd093d7b57df150386b229a79402bd30efde522eea6a64</hash>
            <size>63492</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-dark-desktop-final.jpg</file>
            <hash>231994e6ea1be7c75edf7df14a1231b453b673b873bd9ae39ac4b23245e5659d</hash>
            <size>188381</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-dark-mobile-final.jpg</file>
            <hash>3a7e3aafea334d07ba842d8ec26f4e7d68adf3e1740a7d8b0ac2e91317feb656</hash>
            <size>40166</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-data-update.jpg</file>
            <hash>004dc4f85680abebfae985aed9fb91ff1a46fad143f9bb157dd00740de30a3ae</hash>
            <size>66604</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-input-comparison-final.jpg</file>
            <hash>12ce19502c03e2fd0763c4c6152b8b0efa733df56438cefbab43236f7a11baeb</hash>
            <size>78220</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-light-desktop-final.jpg</file>
            <hash>d8bd7f2f94eab5dc6f10a8baf04726dd50ba63e1840186c249471dd8be5c6148</hash>
            <size>191209</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-light-mobile-final.jpg</file>
            <hash>514f0b80e886a6e61fa8c0ac6e44ac0ac80eeb0d994b07ca76535da5c28ac81a</hash>
            <size>41235</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-pending-agent-final.jpg</file>
            <hash>814281d91cadc36806cd863c1f73dc65516906255a31ca9d8ef85e3678ba97ee</hash>
            <size>64837</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-pending-result-final.jpg</file>
            <hash>4e8530e0fd53fdd1b8d3698a12c29c6a5f48deb1d1247234ae79002581bc75ae</hash>
            <size>69735</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-receipt-after-reload.jpg</file>
            <hash>81ada0ededd0f54c38cac4677ac89a7fa84df030cc871819e251b87cbf245f92</hash>
            <size>123432</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-reference-comparison-final.jpg</file>
            <hash>f13fdfdd568e116ed8350db6ec93393e4ef14daf5877e59168224224263db367</hash>
            <size>375256</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-version-update.jpg</file>
            <hash>c4e350f9ba8146082c27d74fd8d098d01eeb47f9ae62605da0ae1b1c7d377251</hash>
            <size>65007</size>
          </asset>
        </files>
      </bundle>
    </run>
    <run>
      <id>core-standard-protocol-delivery-final-20261209</id>
      <at>2026-12-09T12:35:00+08:00</at>
      <version>0.5.0-standard-studio-delivery</version>
      <branch>main</branch>
      <environment>macOS arm64；Go 1.27.4；Python 3.13.15；Node 24；Chrome。本机原账号与隔离夹具，未调用真实付费模型。</environment>
      <preparation>补充本轮显式源码来源与完整用例证据；上一轮保留不改。重建共享 Core UI 与六工坊候选页面，五个已安装入口就地部署；视觉仅构建候选未切换；隔离组合自本地提供方检出并构建。</preparation>
      <reportRoot>.local/core-standard-protocol-20261209/report-delivery</reportRoot>
      <reportFile>.local/core-standard-protocol-20261209/report-delivery/report.html</reportFile>
      <sources>
        <source>
          <file>protocol/execution.go</file>
          <hash>8755c84f059464d68f9d847da21db9af4a87332afd2df43baa7939315d7c6932</hash>
        </source>
        <source>
          <file>client/execution.go</file>
          <hash>cbdb6c62e1ee58b93643f4ae498f804e4584d713627976b5d604df44f743c13e</hash>
        </source>
        <source>
          <file>internal/execution/standard_sdk.go</file>
          <hash>87eb2da93b2f1f9c637422ce53d24c5f613c54f27a3a7a05d3fb0292b09370cc</hash>
        </source>
        <source>
          <file>internal/execution/standard_video.go</file>
          <hash>d1dc63c44a5f921dda3a1475bcf8ca60fe4856df5f184edc40ee083979b86192</hash>
        </source>
        <source>
          <file>internal/execution/a2a_sdk.go</file>
          <hash>b07365b86ea9f3d3ad380d9b317fe28095dd21d5b74eec78273284a53863d2f8</hash>
        </source>
        <source>
          <file>internal/execution/agent_continue.go</file>
          <hash>06fb71b6fb3f19593f7ccab053a31612d519235ee3b7147d07df52f1d4ba0760</hash>
        </source>
        <source>
          <file>internal/catalog/standard_retirement.go</file>
          <hash>f165dcfa45de21583a8dd617c94b9a0fcb747a5b6070d8f37dabc4d00137d796</hash>
        </source>
        <source>
          <file>engines/agent/fpl_agent_engine/host/agent_execution/cli/acp_sdk.py</file>
          <hash>e32464aeb4a7e5cf7dd56c4daf865d971d4a44ed204ce25d98bd551fccd798a1</hash>
        </source>
        <source>
          <file>engines/agent/fpl_agent_engine/host/agent_execution/cli/standard_acp.py</file>
          <hash>bae4e4312e0e51c940fe7c76f91fd76f68f38444aa1e37f18128376024422967</hash>
        </source>
        <source>
          <file>python/dsh_core_worker/standard_retirement.py</file>
          <hash>34bb584308df9624d67aa0b1d2a0e8d6a90cbb16baf0878603b57fae9d7480f7</hash>
        </source>
        <source>
          <file>web/src/features/models/conversation/ModelTestPage.tsx</file>
          <hash>7c099c1fca6b276d671b410aac54085f800a68a1e073a4d16c65375e0de0793d</hash>
        </source>
        <source>
          <file>web/src/features/code-agents/AgentTest.tsx</file>
          <hash>dc40ad56f69449f7533ee8b7eea35f7ecb821f4da6c2072ea049d1c4fe66874a</hash>
        </source>
        <source>
          <file>apphost/core_tasks.go</file>
          <hash>a12d2c34a3829b508d4e22bd6e423c9a77e8367cf81f60a53805c69d0070cd29</hash>
        </source>
        <source>
          <file>apphost/core_media.go</file>
          <hash>6e0b879c34fc85c2dfc50f2bd3eb77bd1baaecfd6a23d5eb02050c57d0194c6d</hash>
        </source>
        <source>
          <file>internal/httpapi/rpc.go</file>
          <hash>fecdfbbd1af0541c21ae368cfaec34d758886edced62c897f32d872355c30ddb</hash>
        </source>
        <source>
          <file>packages/js/design/editor-session/src/sessionController.ts</file>
          <hash>be11d010a9856ea3854f5ae44968de98c8758de7e2631236a0554e16719eddc1</hash>
        </source>
        <source>
          <file>packages/js/design/editor-session/src/applicationUpdates.ts</file>
          <hash>2a0796860ba0685a88d12ffe9e6bb61dd854337a0fd1affc67cbb9253cc19e64</hash>
        </source>
        <source>
          <file>tests/integration/workshops.lock.json</file>
          <hash>bb00072039e896af578af748be7244fafbae85d99d6cd5a9e4ade4fb42b0f481</hash>
        </source>
      </sources>
      <results>
        <result>
          <criterionId>models</criterionId>
          <standard>标准模型接入支持文本、图像、音频、视频及资源输入输出，未知结果不自动重提。</standard>
          <status>passed</status>
          <evidenceList>
            <evidence>
              <title>Go 全量回归</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/go-final.log</file>
              <hash>de7af15a2d96fb3016e42708ecd93567ea555cc3ea6f5df158eac24fbb45046f</hash>
            </evidence>
            <evidence>
              <title>模型选择器（已安装入口）</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/picker-light-1440.png</file>
              <hash>bcfdfaa73581d6c631ad1b2f069e59de33ab25e49f1d6bc5488ebe66a1a4789a</hash>
            </evidence>
          </evidenceList>
        </result>
        <result>
          <criterionId>agents</criterionId>
          <standard>本机 ACP 和远程 A2A 通过现成 SDK 接入，保留权限、任务状态和续接回执。</standard>
          <status>passed</status>
          <evidenceList>
            <evidence>
              <title>Python 全量回归</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/python-final.log</file>
              <hash>726e896909f842533cffaaa887222b1b94c93aba774f65150ed169db284012ca</hash>
            </evidence>
            <evidence>
              <title>智能体结果与回执恢复</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-agent-result.jpg</file>
              <hash>9c4aee25aa82ba9d75cd093d7b57df150386b229a79402bd30efde522eea6a64</hash>
            </evidence>
          </evidenceList>
        </result>
        <result>
          <criterionId>retirement</criterionId>
          <standard>旧不兼容路由、实时通话和内置本地 TTS 不再主动执行，模型文件、原任务和历史结果保留。</standard>
          <status>passed</status>
          <evidenceList>
            <evidence>
              <title>退役与连接层回归</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/connector-final.log</file>
              <hash>67b5ec2f921ef5e3c9a96d833569b04a4ecbbf1f3f589c70bb831c795b3068d2</hash>
            </evidence>
          </evidenceList>
        </result>
        <result>
          <criterionId>consumers</criterionId>
          <standard>公开 SDK、契约和 Core 前端配置同步，完成适用构建与隔离验证。</standard>
          <status>passed</status>
          <evidenceList>
            <evidence>
              <title>契约与前端构建</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/build-final.log</file>
              <hash>1084d2fceceaca5431017dbdd75f3422a20bbee523f4c8deef7e4b44a898edb9</hash>
            </evidence>
            <evidence>
              <title>类型检查</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/typecheck-final.log</file>
              <hash>8366207267355d3e3d5bf3bf6e8c94c5f93f6078c34f08973fa2b38cdda6cc92</hash>
            </evidence>
          </evidenceList>
        </result>
        <result>
          <criterionId>studio</criterionId>
          <standard>采用用户选定第 2 套工作台，核对宽窄屏明暗主题、媒体预览、草稿和未知回执恢复。</standard>
          <status>passed</status>
          <evidenceList>
            <evidence>
              <title>安装后工作台 · 浅色 1440</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-light-1440.png</file>
              <hash>fbca565dc536149a097b063eba6273b31c145474c5d0dae2ecebda79ceefdea7</hash>
            </evidence>
            <evidence>
              <title>安装后工作台 · 深色 1440</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-dark-1440.png</file>
              <hash>12141d86104dbcad7fc459ab5b7ccf4a43333bbedc20a7148f1f3ecd63e27ebf</hash>
            </evidence>
            <evidence>
              <title>安装后工作台 · 浅色 390</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-light-390.png</file>
              <hash>98aa828dc8614f4c78f486d5c2ab1b7b5607845c1426dfe70a54d6fd28f03c9e</hash>
            </evidence>
            <evidence>
              <title>安装后工作台 · 深色 390</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-dark-390.png</file>
              <hash>0fc09f9ecd1ca03e499623828cdbfb717d699f102b0840426f97548a3d398bef</hash>
            </evidence>
            <evidence>
              <title>媒体与参考素材预览</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-reference-comparison-final.jpg</file>
              <hash>f13fdfdd568e116ed8350db6ec93393e4ef14daf5877e59168224224263db367</hash>
            </evidence>
            <evidence>
              <title>未知回执恢复</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-receipt-after-reload.jpg</file>
              <hash>81ada0ededd0f54c38cac4677ac89a7fa84df030cc871819e251b87cbf245f92</hash>
            </evidence>
            <evidence>
              <title>草稿与编辑器测试</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/studio-draft-tests.log</file>
              <hash>e13e0707f2225bd2a81e3a606e562e41afa5eaa7d1c6a768934e7111e3748ac9</hash>
            </evidence>
          </evidenceList>
        </result>
        <result>
          <criterionId>installation</criterionId>
          <standard>固定远程 Core 与六工坊版本组合，核对正式入口更新、原账号连续及实际安装状态；未切换项明确保留。</standard>
          <status>blocked</status>
          <reason>远程推送按用户决定暂缓；本地 gitlink 与锁文件已固定，三个 Go 入口、两个 Python 兼容入口和视觉保留项已核对，待推送后复核远程组合。</reason>
          <evidenceList>
            <evidence>
              <title>安装状态核对</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/receipts/installation-state.json</file>
              <hash>661124df0e479c451a890fe948583962ce1a1665f2474f755075b90efcb0e006</hash>
            </evidence>
            <evidence>
              <title>页面部署回执</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/receipts/web-install.json</file>
              <hash>16ef2c0db5c81d51ea0128f61f46ca062216abc8c5aa84f4cc9f7c3423e27864</hash>
            </evidence>
            <evidence>
              <title>版本与推送回执</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/receipts/pin-receipt.json</file>
              <hash>38a79e4822b7b6ae13f10e7875e9a0a106417270d33e8f47f796c5f5fa0692eb</hash>
            </evidence>
          </evidenceList>
        </result>
      </results>
      <cases>
        <case>
          <id>core-standard-models</id>
          <criterionId>models</criterionId>
          <title>标准模型接入与未知结果不重提</title>
          <status>passed</status>
          <role>本机所有者</role>
          <device>macOS arm64</device>
          <steps>
            <step>
              <text>运行 Go/Python 标准模型、任务恢复与媒体回归</text>
              <expected>全部通过，未知结果不自动重提</expected>
              <actual>Go 全量与 Python 330 项通过；截图见报告</actual>
            </step>
          </steps>
          <evidenceList>
            <evidence>
              <title>模型选择器</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/picker-light-1440.png</file>
            </evidence>
          </evidenceList>
        </case>
        <case>
          <id>core-standard-agents</id>
          <criterionId>agents</criterionId>
          <title>ACP/A2A 接入与续接回执</title>
          <status>passed</status>
          <role>本机所有者</role>
          <device>macOS arm64</device>
          <steps>
            <step>
              <text>运行 ACP 端到端、A2A 等待/续发与工具权限测试</text>
              <expected>权限、任务状态和续接回执保留</expected>
              <actual>自动化通过；智能体回执截图见报告</actual>
            </step>
          </steps>
          <evidenceList>
            <evidence>
              <title>智能体结果</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-agent-result.jpg</file>
            </evidence>
          </evidenceList>
        </case>
        <case>
          <id>core-standard-retirement</id>
          <criterionId>retirement</criterionId>
          <title>旧入口退役与数据保全</title>
          <status>passed</status>
          <role>本机所有者</role>
          <device>macOS arm64</device>
          <steps>
            <step>
              <text>运行退役拦截、原视频只读与本地 TTS 保全测试</text>
              <expected>不再主动执行，历史与模型文件保留</expected>
              <actual>自动化通过</actual>
            </step>
          </steps>
          <evidenceList>
            <evidence>
              <title>连接层回归</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/connector-final.log</file>
            </evidence>
          </evidenceList>
        </case>
        <case>
          <id>core-standard-consumers</id>
          <criterionId>consumers</criterionId>
          <title>公开契约与调用方同步</title>
          <status>passed</status>
          <role>本机所有者</role>
          <device>macOS arm64</device>
          <steps>
            <step>
              <text>生成契约并运行消费者、类型检查与品牌构建</text>
              <expected>公开接口和前端配置同步</expected>
              <actual>构建与类型检查通过</actual>
            </step>
          </steps>
          <evidenceList>
            <evidence>
              <title>前端构建</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/logs/build-final.log</file>
            </evidence>
          </evidenceList>
        </case>
        <case>
          <id>core-standard-studio</id>
          <criterionId>studio</criterionId>
          <title>第 2 套工作台页面核对</title>
          <status>passed</status>
          <role>本机所有者</role>
          <device>macOS arm64 / Chrome</device>
          <steps>
            <step>
              <text>打开安装后的思绪工坊模型工作台，切换浅色/深色与 1440/390</text>
              <expected>布局可用，无页面脚本错误</expected>
              <actual>四组截图无 pageerror；媒体预览、草稿与未知回执证据见报告</actual>
            </step>
          </steps>
          <evidenceList>
            <evidence>
              <title>安装后深色 1440</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-dark-1440.png</file>
            </evidence>
          </evidenceList>
        </case>
        <case>
          <id>core-standard-installation</id>
          <criterionId>installation</criterionId>
          <title>入口安装状态与版本组合</title>
          <status>blocked</status>
          <reason>远程推送暂缓；本地组合与安装已核对，推送后需复核远程提交。</reason>
          <role>本机所有者</role>
          <device>macOS arm64</device>
          <steps>
            <step>
              <text>核对三个 Go 入口、两个 Python 入口与视觉保留项，并检出隔离组合</text>
              <expected>入口页面与回执一致，组合可构建</expected>
              <actual>三个 Go 入口 ready 且指纹一致；两个 Python 入口页面已更新；视觉保留；隔离组合构建通过；远程未推送</actual>
            </step>
          </steps>
          <evidenceList>
            <evidence>
              <title>安装状态</title>
              <file>.local/core-standard-protocol-20261209/report-delivery/receipts/installation-state.json</file>
            </evidence>
          </evidenceList>
        </case>
      </cases>
      <snapshot></snapshot>
      <bundle>
        <root>.agent-workbench/evidence/core-standard-protocol/core-standard-protocol-delivery-final-20261209-3b8fd6e2e8b09dc6</root>
        <files>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/build-final.log</file>
            <hash>1084d2fceceaca5431017dbdd75f3422a20bbee523f4c8deef7e4b44a898edb9</hash>
            <size>9304</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/connector-final.log</file>
            <hash>67b5ec2f921ef5e3c9a96d833569b04a4ecbbf1f3f589c70bb831c795b3068d2</hash>
            <size>10914</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/editor-update-tests-final.log</file>
            <hash>dc96b1784a628ea18049adc4f85e0b34cf1b8b4b5469d5adbfb9039c5d6323ef</hash>
            <size>2614</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/embedded-studio-bridge-final.log</file>
            <hash>a0885ba7486855312b28f171dd5fbe8b10adf194447fb816bd12582bb4b2d49c</hash>
            <size>6131</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/go-final.log</file>
            <hash>de7af15a2d96fb3016e42708ecd93567ea555cc3ea6f5df158eac24fbb45046f</hash>
            <size>5203</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/isolated-combination-build.log</file>
            <hash>b6d5526d9258d015bc0464d11b30cb6afc612c391208246100ddcfcfec32ce22</hash>
            <size>171</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/prepare-combination.log</file>
            <hash>f35d2cf2442a7506127d27acd441eb8d302f7a47ab4e395488f6634d8e60d6a3</hash>
            <size>1608</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/python-final.log</file>
            <hash>726e896909f842533cffaaa887222b1b94c93aba774f65150ed169db284012ca</hash>
            <size>919</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/studio-and-editor-tests.log</file>
            <hash>88ffc978936c1ff1b6472005fc8a8a0b8214160cc65c334df5ff3e8c9decc5e8</hash>
            <size>1475</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/studio-draft-tests.log</file>
            <hash>e13e0707f2225bd2a81e3a606e562e41afa5eaa7d1c6a768934e7111e3748ac9</hash>
            <size>346</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/studio-typecheck.log</file>
            <hash>e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855</hash>
            <size>0</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/logs/typecheck-final.log</file>
            <hash>8366207267355d3e3d5bf3bf6e8c94c5f93f6078c34f08973fa2b38cdda6cc92</hash>
            <size>15</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/receipts/installation-state.json</file>
            <hash>661124df0e479c451a890fe948583962ce1a1665f2474f755075b90efcb0e006</hash>
            <size>3463</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/receipts/isolated-combination-revisions.json</file>
            <hash>fc4bd181b45f2f9142b02a7d78524dd913450c21c7ae1e79e1cae06808ef22a3</hash>
            <size>514</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/receipts/native-install.json</file>
            <hash>ab65adbff3873b9fcea6b67d4317f5585ce0f8eaaeac31b034ea4b06423ce00b</hash>
            <size>421</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/receipts/pin-receipt.json</file>
            <hash>38a79e4822b7b6ae13f10e7875e9a0a106417270d33e8f47f796c5f5fa0692eb</hash>
            <size>1601</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/receipts/web-install.json</file>
            <hash>16ef2c0db5c81d51ea0128f61f46ca062216abc8c5aa84f4cc9f7c3423e27864</hash>
            <size>1260</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/report.html</file>
            <hash>53fe6107056baf2dab3cb3d92dd2c82a805e81c06a19f8522822defb4ffff858</hash>
            <size>7553</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-dark-1440.png</file>
            <hash>12141d86104dbcad7fc459ab5b7ccf4a43333bbedc20a7148f1f3ecd63e27ebf</hash>
            <size>99317</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-dark-390.png</file>
            <hash>0fc09f9ecd1ca03e499623828cdbfb717d699f102b0840426f97548a3d398bef</hash>
            <size>57136</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-light-1440.png</file>
            <hash>fbca565dc536149a097b063eba6273b31c145474c5d0dae2ecebda79ceefdea7</hash>
            <size>97667</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/installed-light-390.png</file>
            <hash>98aa828dc8614f4c78f486d5c2ab1b7b5607845c1426dfe70a54d6fd28f03c9e</hash>
            <size>54937</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/picker-dark-390.png</file>
            <hash>ba7cd1cf9fe82e620957bf6c371ea49731e3a78bf4bd36aa2b6beac4b5d194d8</hash>
            <size>59407</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/picker-light-1440.png</file>
            <hash>bcfdfaa73581d6c631ad1b2f069e59de33ab25e49f1d6bc5488ebe66a1a4789a</hash>
            <size>92340</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-agent-receipt-after-reload.jpg</file>
            <hash>acafaf8d0645233c81c0d7375e17782f343aca7bdf1ec9e33f05e9375ceb2418</hash>
            <size>65945</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-agent-result.jpg</file>
            <hash>9c4aee25aa82ba9d75cd093d7b57df150386b229a79402bd30efde522eea6a64</hash>
            <size>63492</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-dark-desktop-final.jpg</file>
            <hash>231994e6ea1be7c75edf7df14a1231b453b673b873bd9ae39ac4b23245e5659d</hash>
            <size>188381</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-dark-mobile-final.jpg</file>
            <hash>3a7e3aafea334d07ba842d8ec26f4e7d68adf3e1740a7d8b0ac2e91317feb656</hash>
            <size>40166</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-data-update.jpg</file>
            <hash>004dc4f85680abebfae985aed9fb91ff1a46fad143f9bb157dd00740de30a3ae</hash>
            <size>66604</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-input-comparison-final.jpg</file>
            <hash>12ce19502c03e2fd0763c4c6152b8b0efa733df56438cefbab43236f7a11baeb</hash>
            <size>78220</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-light-desktop-final.jpg</file>
            <hash>d8bd7f2f94eab5dc6f10a8baf04726dd50ba63e1840186c249471dd8be5c6148</hash>
            <size>191209</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-light-mobile-final.jpg</file>
            <hash>514f0b80e886a6e61fa8c0ac6e44ac0ac80eeb0d994b07ca76535da5c28ac81a</hash>
            <size>41235</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-pending-agent-final.jpg</file>
            <hash>814281d91cadc36806cd863c1f73dc65516906255a31ca9d8ef85e3678ba97ee</hash>
            <size>64837</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-pending-result-final.jpg</file>
            <hash>4e8530e0fd53fdd1b8d3698a12c29c6a5f48deb1d1247234ae79002581bc75ae</hash>
            <size>69735</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-receipt-after-reload.jpg</file>
            <hash>81ada0ededd0f54c38cac4677ac89a7fa84df030cc871819e251b87cbf245f92</hash>
            <size>123432</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-reference-comparison-final.jpg</file>
            <hash>f13fdfdd568e116ed8350db6ec93393e4ef14daf5877e59168224224263db367</hash>
            <size>375256</size>
          </asset>
          <asset>
            <file>.local/core-standard-protocol-20261209/report-delivery/screenshots/studio-version-update.jpg</file>
            <hash>c4e350f9ba8146082c27d74fd8d098d01eeb47f9ae62605da0ae1b1c7d377251</hash>
            <size>65007</size>
          </asset>
        </files>
      </bundle>
    </run>
  </runs>
  <reviewHistory>
    <entry>
      <status>pending</status>
      <at>2026-12-08T17:45:53.763Z</at>
    </entry>
    <entry>
      <status>passed</status>
      <version>0.5.0-working-tree</version>
      <reviewer>Codex（自审）</reviewer>
      <summary>核对授权与重试边界、原任务绑定、媒体完整性、退役与文件保全；相关隔离测试及源码检查通过。未将真实模型、正式工坊安装或独立中转项目写作已验证。</summary>
      <at>2026-12-09T03:51:22.373Z</at>
    </entry>
    <entry>
      <status>pending</status>
      <at>2026-12-09T04:22:15.222Z</at>
    </entry>
  </reviewHistory>
  <operations>
    <operation>
      <id>core-standard-protocol-build-20261209</id>
      <digest>4011d418144a0531620ce63a0a15e17b6b0053b3397cbce7d32e9e19d679fbe9</digest>
    </operation>
    <operation>
      <id>verify-core-standard-protocol-20261209-final</id>
      <digest>8ea4001cc68fe5ab648b554fbccc19f455aab65ea87a2b4c25320c2b0d7adfe0</digest>
    </operation>
    <operation>
      <id>complete-core-standard-build-20261209</id>
      <digest>39fd1c86c44c194528d510beed82ef271fe2f7e63d28a8fd0b7a16510c0a8840</digest>
    </operation>
    <operation>
      <id>extend-core-standard-studio-delivery-20261209</id>
      <digest>693ccef1ab7c4f8dfee50c09e797cbfa8d3bd54694dacdd160826fb219944c37</digest>
    </operation>
    <operation>
      <id>complete-core-standard-delivery-20261209</id>
      <digest>9cfd9f7cc5363cf411de12a17f7baad29c45d7c67a551737ea029ac9a606eb06</digest>
    </operation>
    <operation>
      <id>append-core-standard-delivery-run-20261209</id>
      <digest>42517495ceb939991645ab5b1df30293f00f7f5ea26789dc3ff35ea22cc4d8fc</digest>
    </operation>
    <operation>
      <id>adjust-core-standard-scope-20261209</id>
      <digest>995d9a723d436dc6d6497f7b2e0fa4e093eabeebbe1b02f7402c6db06ee8dfe3</digest>
    </operation>
    <operation>
      <id>append-core-standard-delivery-final-20261209</id>
      <digest>aad2def69b87514cc310895b920227d08f47d744eca661535400f85529fbd280</digest>
    </operation>
  </operations>
</acceptance>
```
</details>
<!-- awb-acceptance:end -->
