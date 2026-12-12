# 跨工坊联动验收

本目录维护原工作区的验收脚本、测试、TestWithProof 配置与目录。Core 使用当前检出的已提交版本，其他应用使用 workshops.lock.json 中的提交。当前运行只接受六工坊各自的 Go 与进程内 Core，不提供旧运行时兼容。

在 Core 根目录运行以下命令准备一个新目录。可选的 `--providers /path/to/repos` 从已有仓库离线检出同一组固定提交。准备过程只复制版本化源代码和验收入口，运行依赖按所选测试安装，测试数据放在新目录。

```sh
python3 tests/integration/prepare.py ../fpl-acceptance
cd ../fpl-acceptance
python3 -m unittest discover -s tests -p test_native_build_inputs.py
python3 scripts/check_go.py --list
```

Go 组合可通过 FPL_GO、GOMODCACHE 和 GOCACHE 指定本机工具链和缓存。执行实际联动场景时，从准备好的目录运行原有 TestWithProof 条目。当前组合先运行 `python3 scripts/check_go.py` 与 `python3 scripts/verify_embedded_workshops.py`。全局 Core 配对和 Python 业务服务场景已退役。


三工坊单进程场景由 `three-go-embedded` 条目维护，执行脚本在 `tests/integration/three-go-embedded.spec.mjs`。在组合目录提供私有 `.runtime/go-migration/2026-12-03/three-app-embedded-acceptance/{video,presentation,thought}.json`，使用各提供方公开源码启动器 version 2 配置，并准备明确的应用二进制、已构建前端、Chrome 与既有 Electron 依赖。每次运行建立唯一新测试目录；不指向真实来源根，不启动或停止共享 Core。此场景验证真实文件导入导出配置、并行窗口和退出隔离，不证明原账号迁入完成。

原账号交接单独由 `three-go-source-embedded` 条目维护。此场景只使用已通过公开 `migrate-embedded` 完成切换的三个原应用目录和各仓库私有 `.runtime/local-source.json`，要求 version 2；不会自动迁入或初始化账号。切换前先私有保存三个 `*-pre-embedded-baseline.json`（原账号摘要、模型目录、原项目列表），置于组合目录 `.runtime/go-migration/2026-12-03/three-app-runtime/reports/`。联动场景核对原身份、模型与项目连续、抽样完整原件、全部43个Skills/1018文件闭包、各自端口及三个原生窗口独立退出。与各提供方 `local-source.usable` / `local-source.desktop` 的历史读取、编辑导出及正常重启报告共同审阅；六个结果未知上传不重放。私有配置、原账号数据及凭据不得提交到组合仓库。

`public-source-history` 只沿四工坊当前私有 `local-source.json` 和已经显式激活的 `published-public-history.json` 验收，不自动迁入、初始化或启停来源 Core。用 `FPL_HISTORY_APPS` 明确限制应用；未运行的应用不算通过。逐个核对原执行器类型、全部消息、运行状态、事件与九份附件完整摘要；实际打开历史界面与文件对话框，PNG在文件预览区完成解码并确认关闭后blob URL回收，旧写入与运行请求被拒绝。剪辑、演示和思绪还显式新建独立对话／附件并正常同根重启；视觉重启由其持有者另行协调并保存独立证据。本场景不调用模型，不恢复旧代理登录，不重放未知任务。

更新提供方与工坊的提交后，运行 `python3 tests/integration/scripts/check_core_pins.py --repos ../`，核对六个 `fpl-core.lock.json` 的版本、包路径与公开依赖。校验读取 Git 提交中的元数据，不改动本地开发链接，也不验证远端是否已经推送。
