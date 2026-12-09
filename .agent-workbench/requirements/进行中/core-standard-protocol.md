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

## 代码审核

待审核

## 交付与后续

已推送标准协议、SDK 与第 2 套工作台首版。继续补齐正式工坊 HTTP 接口、按需窗口登记、版本/数据更新提示及六工坊组合。5 个静态入口已更新；3 个 Go 后端正常切换执行中；视觉旧后端保留未知任务，尚未完成切换。Galgame/录音仍为显式 Python 兼容入口，不能视为完整 ACP/A2A 验收。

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
    <status>pending</status>
  </review>
  <delivery>已推送标准协议、SDK 与第 2 套工作台首版。继续补齐正式工坊 HTTP 接口、按需窗口登记、版本/数据更新提示及六工坊组合。5 个静态入口已更新；3 个 Go 后端正常切换执行中；视觉旧后端保留未知任务，尚未完成切换。Galgame/录音仍为显式 Python 兼容入口，不能视为完整 ACP/A2A 验收。</delivery>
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
  </reviewHistory>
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
        <hash>0080a0d3366182f4f0d00b1da3f4ab967c9e080b599fe03d9d1d8adfc335fc8c</hash>
      </document>
    </documents>
    <planning>
      <status>recorded</status>
      <file>docs/standard-model-protocols.md</file>
      <hash>0080a0d3366182f4f0d00b1da3f4ab967c9e080b599fe03d9d1d8adfc335fc8c</hash>
    </planning>
    <cleanup>
      <status>pending</status>
      <summary>交付与原运行实例核对尚在进行；不改写历史实测轮次。</summary>
    </cleanup>
  </closure>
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
  </operations>
</acceptance>
```
</details>
<!-- awb-acceptance:end -->
