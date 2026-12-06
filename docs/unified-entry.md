# 统一入口构建候选

Apple Silicon 首版使用一个 Core 桌面入口，通过应用中心按需下载思绪工坊。已接入可信目录和摘要校验、隔离安装、Core 授权、业务备份迁入、自动保存及停止后卸载、保留数据重装读回。代码、运行环境、业务数据和浏览器配置分别保存。

## 构建与测试

可信目录 JSON 的 protocol 为 1，applications 登记思绪的 id、name、manifest_url、manifest_sha256。服务清单使用思绪提供方构建的 service.json，载荷为同源 service.zip。分发要求 HTTPS；隔离回环源须显式启用。

`node scripts/build-hub.mjs` 构建控制模块。`python3 scripts/package-hub.py --catalog /absolute/catalog.json --electron-app /absolute/Electron.app --dmg` 生成本地签名候选；测试目录额外使用 `--allow-loopback`。开发机构建需要 Node、uv 和依赖；安装包自带 Electron、可搬移 Python、Core wheel、生产依赖及网页，用户运行无需手工安装开发工具。思绪首次安装联网取得锁定依赖。

产物位于 `.runtime/hub-build/<desktop版本>/`，不覆盖已存在版本，不携带思绪载荷。包内 `Contents/Resources/build-manifest.json` 记录 wheel、网页、入口脚本、应用目录的摘要。修改源码后须分配新候选版本、重新构建和验收。当前仅为本地签名测试版，未公证；回环下载源不是公开发布地址。

联合验收入口为工作区 `scripts/verify_core_hub_lifecycle.mjs`，通过 TestWithProof 的 unified-hub 功能执行。隔离桌面使用真实公开导出生成业务备份；目标使用打包后的程序和干净 PATH。测试核对知识库、笔记历史、模板、多维表格、附件摘要、重复迁入、两个窗口自动保存，以及卸载重装后的同一文档和附件。源为隔离桌面运行时和当前兼容备份格式，未读取用户正式数据，也不代表所有历史版本均已验证。

## 保存、停止与恢复

卸载先冻结新业务写入，等待所有登记的编辑窗口刷新文档与表格并返回保存回执，再通过思绪提供方公开 `hub-lifecycle` CLI 协调任务与文件事务。Core 的 `application.lifecycle` 仅作用于当前配对应用；排队且尚未发出的任务可取消，其他应用继续运行。取消本地协程不能证明远端请求已结束；远端结果未知、文件事务待确认、窗口失联、CAS 冲突或保存失败都会暂停卸载并恢复编辑入口。

取得 ready 回执后关闭所属窗口、正常停止服务、持久化恢复记录，然后删除该安装版本的程序和安装记录。业务数据库、附件、草稿、浏览器配置和缓存保留。删除阶段被中断时，重启入口依据停止凭证续完移除；重装由提供方清除停止屏障，恢复原授权账号和全部工作器，再读取原业务内容。不会自动重放结果未知的付费请求。

## 运行与迁入

默认状态为 `~/Library/Application Support/Future Props Lab`，含 `data/core`、`data/workshops/dsh-thought-workshop` 及独立 `runtime`。`FPL_HUB_STATE_ROOT` 可指定隔离根，禁止选择旧桌面目录。Core 默认 19310、思绪默认 19363；端口冲突失败，不接管其他实例。

独立思绪桌面先显式导出完整业务备份，在应用中心选择“迁入桌面业务备份”后选取 ZIP。知识库、笔记、历史、模板、表格和引用附件归当前目标账号；旧账号、API Key、模型连接和公共任务全库不迁入。相同备份重复提交复用已发布回执，不重复创建或覆盖目标后续修改。原桌面及备份保持原样。

关闭窗口保留后台服务，退出入口也不会替代业务卸载。隔离验收通过提供方停止命令回收自己创建的实例；不更新本机正式桌面，不发布或公证候选。
