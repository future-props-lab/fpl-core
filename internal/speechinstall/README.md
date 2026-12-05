# 离线语音安装基础

当前批次提供固定来源文件、持久 intent、受限 tar.gz 解包、内部 owned-child 命令叶组件及完整文件清单。公开 Prepare 执行安装/修复私有准备，OwnerCommit/Lookup 控制发布，Verify 只读核完整安装证据；尚无在线原件下载、生产业务配置适配、或 HTTP 入口。卸载只处理已经发布且有精确清单的本地模型权重。解包成功仅证明归档原件和展开清单已核对，不代表模型已安装。

`Initialize(path)` 只在已初始化私有父目录中独占创建新根；既有空目录亦不收养。`Open` 只读原 marker，不补目录。`Begin(ctx,Request,Scope)` 绑定原 task UUID/request ID、model/action、ExpectedConfigRevision 和精确 `localspeech.MaintenanceContract` 摘要；先 fsync intent，再观察、创建 operation，只有这一调用获得活的 Operation。业务提供方的 `Scope.Check` 必须核原管理入口权限、原配置 revision 和运行时维护锁/idle；本包不复制 enabled 状态。

`CheckGate` 对任何未完成 intent 阻塞。`Inspect` 只返回 pending、阶段和摘要；相同 request 重试、重启、丢失 observer、损坏 marker/intent/Source 合同均不铸造新的写入能力。Close 只关本次 FD，不删除、复原、补写或释放 gate。只有已完成 Prepare、原业务 owner 原子回执和本地发布回执全部确认后，才允许精确清除该 intent；没有人工 Complete/Release 快捷接口。

`ArtifactSource.Open(ctx,Artifact)` 由已批准来源提供一个归调用者所有的 FD。`OpenBundle(root)` 是本批实际离线提供方：文件按完整小写 SHA256 命名，根须私有且无链接，文件 NOFOLLOW 打开。`Operation.StageArtifact(role,source,scope)` 的 role 仅允许固定 `python`、`uv`、`source` 或精确 `weight:<manifest path>`；实际 URL/size/SHA 只能取 Source 合同。repair 不取得权重，uninstall 不取得安装原件。SHA 命名不是已验声明：读取后仍全量流式 SHA、精确字节数、前后 FD inode/mtime/ctime/size、独占私有副本与 fsync receipt。错误、取消和已有 partial 都不覆盖；晚失败可以同时返回真实 VerifiedArtifact，能力仍不授权执行或发布。

`Operation.ExtractTar` 仅接同 Operation 的完整归档能力。双遍读取前全 SHA；第一遍有界核每个路径/类型/长度/内容摘要与完整 gzip 校验，再开始独占解包。内部相对 symlink 和指向已列普通文件的 hardlink 可以保留；链式解析在处理 `..` 前先解析 link 前缀，拒越根、循环、绝对链接、通过链接写子项、设备/FIFO、重复名、大小写或 Unicode 规范化别名。文件 EXCL，目录0700，普通文件0600、可执行文件0700；所有操作在 held os.Root 内，完成后重新验证完整清单和未知文件、SHA、链接/FD、fsync 目录及私有提取回执。没有 RemoveAll 或失败清理；唯一原件和部分输出始终保留。

明确限额：单普通 artifact ≤8 GiB；runtime/source 压缩归档 ≤256 MiB；展开文件合计 ≤2 GiB；tar headers ≤50,000；包含隐式目录的节点 ≤100,000；名称/链接文本合计 ≤8 MiB；单路径/链接 ≤4096 字节；链接链 ≤64；提取清单回执 ≤32 MiB。文件流每块256 KiB；未知目录遍历每批128项。这些是归档输入政策，不是推理资源或安装后环境的大小政策。

测试使用真实 Go tar/gzip、FD、fsync 和文件系统，私有测试入口注入固定合成 Artifact；生产 Begin 只使用当前 Source 合同。覆盖 intent 崩溃/重启/并发、原件 SHA/链接/变更、取消/晚观察失败、内部链接、逃逸/别名/CRC/截断/容量、未知文件与 root 替换。没有读取真实权重、执行模型、下载或写正式目标。

内部命令叶组件只执行调用链选定的固定步骤（venv/dependencies/official_packages/dependency_check/model_check），不公开任意 executable/args 入口。每步先 EXCL issued 回执，再调用 Kit StartDuplex；只传明确 Env，不继承宿主配置或代理。stdout 只留有界摘要（64 KiB），真实 wait/exit 与 owned process group 回收均核对。完整正向退出即使遇晚撤权或观察失败仍保留事实并返回错误，不成为发布许可；超时/取消/断流/失回执均留 gate，原步骤不得重跑。Close 可从授权回调重入并取消、等待 owned child，不持全局锁调用外部回调。

依赖传输必须显式选 `approved_offline_cache` 或 `source_pinned_pypi`；空值拒绝。该枚举不构成网络批准，Scope 仍须核原维护授权。runtime/source/weights 固定归档与 pip 依赖是不同来源：离线模式还需要完整已批准依赖 cache/bundle，缺失就阻塞；不能把仅有 Python/uv/source/weights 四类原件称作完整离线安装。在线依赖模式后续仅固定 PyPI index，不采用宿主 uv/pip 配置。

EngineArtifacts 只投影已维护的嵌入来源清单，不复制维护另一套 SHA。内部 copyEngine 全量核来源代码后独占私有复制；完整 installed inventory 流式 SHA/字节数，最多200,000项/32 MiB清单，链接只准指向同 generation 且已纳入清单的目标。后续版本缓存逐项核 inode/ctime/mtime/size 与完整目录名称，不忽略未知可执行文件。已有 localspeech 子进程显式 `-I -B`，因为 `-I` 会忽略 `PYTHONDONTWRITEBYTECODE` 环境值；其他缓存仍需独立受控私有目录。

本批命令测试真实启动合成工具、观察退出/超时/取消/晚失败及回调 Close；没有模拟自检结果来产生 Installation，没有执行真实模型 load。OwnerCommit、仅 Lookup 的 Reconcile 与只读 Verify 见下。

`Operation.Prepare(ctx, PreparationOptions, ArtifactSource, Scope)` 现将新安装串成真实闭包：平台/磁盘与明确依赖政策预检，独占 prepare-issued，固定 engine、Python、uv、可选 Zonos 官方源码和完整权重，实际 venv → hash-locked pip sync → Zonos 两官方包（no-deps/no-build-isolation）→ 依赖导入 → worker --check。Python 显式 -I -B；模型 load 只存在于这个显式维护步骤。新准备不会启动推理 worker，普通状态/Verify 无隐式 load。所有命令都实际等待退出/回收后才能形成 prepared.json，完整环境、engine、解释器、官方源码和权重 inventory/fsync 均完成后才给私有 Prepared。`Proof` 每次重新核 gate/receipt/版本/未知文件和命令回执，Operation.Close 后失效。晚观察失败可同时返回已完成 Prepared 与 error；不得据正向事实绕过错误发布。

本期离线缓存输入为 `OpenDependencyCache(ctx,root,approvedInventorySHA256,Scope)`：完整实际目录/文件 SHA 与已批准清单摘要比对，8 GiB总量、200,000项，禁止外链/绝对缓存链接；独占复制到 operation 下的 UV cache，原 cache 不写。完整已核输入不等于依赖足够：实际 `uv ... --offline` 仍必须成功，缺任一依赖便停止，无 PyPI 回退。`source_pinned_pypi` 只固定官方 index，与离线 cache 参数互斥；Enum 本身不授权网络，生产须由 root 的原维护任务显式批准。uv/pip config、代理、PATH/PYTHONPATH/Host HOME 不继承，临时/缓存/HF 路径显式属于本 operation。

Prepare 实测使用固定合成 Python/uv 归档中的真实可执行文件，实际进程分别核参数、环境、锁和权重并写 trace；覆盖 Qwen/Zonos 路径、离线完整/不足缓存、真实 exit 和已准备晚失观察、重复请求、未知 executable、私有 JSON/fmt。工具替身不是实际 MLX/权重自检，也没有声称正式模型已安装。install/repair 的准备与发布见下；uninstall 见下，不能拿未知旧目录补出能力。

`Prepared.Commit(ctx,OwnerCommit,Scope)` 先持久 owner-commit-issued，然后只调用一次 owner.Commit。Publication 绑定原 Request（task/request/model/action/expected revision）、RootID/OperationID、完整 PreparedSHA256/ContractSHA256 和前一私有状态摘要。OwnerReceipt 必须返回同一绑定、原 revision + 1 与不透明提供方回执 ID；提供方必须原子写自己的模型配置和请求回执，本包不存 enabled。正向回执与 late error 可并存，但任何未知均保持 gate。`Store.Reconcile(ctx,OwnerCommit,Scope)` 只全量复核原 Prepared 和调用 Lookup，不 Commit、不下载、不重新运行任何命令；观察丢失/进程重启/已写本地 state 未清 intent 均沿原请求完成。owner 的 Scope 在业务 commit 后须能按同一原请求回执继续授权收口，不能把已提交 revision 当原请求失权而另造任务。

state.json 仅记录当前模型权重 generation、Source 共享环境槽和精确已登记 generation 摘要，不是模型 enabled/配置第二来源。Qwen 共用 environments/v1；Zonos 保独立版本槽。物理 generation 永不 rename，避免破坏 venv 的固定解释器链接；每次新准备独占目录。最多256个登记 generation，容量达限拒绝新发布而不自动删除历史原件。只有匹配发布和 owner 回执才登记、清 gate；未知根文件不收养。

`Store.Verify(ctx,modelID,authorize)` 初次全量 SHA/完整 inventory，核原 Source contract/engine/权重、实际命令退出、原 owner 回执和发布绑定，返回私有 Installation；`Installation.Check` 重核完整名称及 inode/ctime/mtime/size，变化失效而不自动收养。RuntimeConfig 返回明确私有根/解释器 SHA 和同一只读 VerifyEnvironment 回调，可交 localspeech.Attest；它不授予原任务执行许可，也不替代 Attest 的平台和 Source 权重检查。所有这些只读端口零网络、零进程、零模型 load。开启任意维护 gate 或当前指针变化立即撤销旧 Installation；Close 只关闭本次 FD。

repair 要求 Begin 前取得同 Store/同模型的 Installation，随后 `PreparationOptions.Existing` 只在本次 repair intent 下核对它。普通 Runtime.Check 依旧被 gate 拦截。旧权重前后完整版本核对并流式 SHA 复制到新 generation，ArtifactSource 从不取得 weight 角色；新环境完成相同依赖/model check 和唯一发布后才更新指针。旧权重和旧环境均保留，不改源、不清未知文件。

组合测试覆盖真实合成工具 Qwen/Zonos 安装、缺离线依赖失败、修复不获取权重且保留旧环境、owner 失 ack 后重启 Lookup、state 已落而 publication 观察丢失、错误 owner 回执/坏命令/坏权重拒绝、Verify 无第二次 self-test、缓存能力/旧 Installation 失效。这里的合成可执行文件不是真实 MLX 推理依赖；没有正式 Installed/Attestation 或在线安装交付。

卸载明确边界：仅原子 disabled 回执确认后，才能按持久 deletion receipt 清理已登记模型权重，保共享环境与已批准 cache；未知/额外文件不删，cleanup_pending 不报 completed。下述端口完成的是精确本地删除闭包，不是只摘当前指针。已失败准备可以用下述精确 RetainFailure 收口；无 durable joined proof 的崩溃或 owner unknown 仍保 gate，不提供通用 release。调用方关闭顺序是 Operation（取消并 join owned child）后 Store；不用 Store.Close 代替 Operation.Close。运行时若出现未列 executable/环境文件（例如依赖自行新建缓存），Verify 会拒绝；不能以忽略未知代码来使其 ready。

权限证据（只读 Source 核对，未改 RBAC）：identity_permissions.py 普通 user 包含 configuration.manage；identity_gateway.py 对 v1/local-models 写入和 RPC local.manage、bridges.py 对 local.manage 有独立 admin gate。但实际 /v1/platform/local-models/{model_id}/actions 未命中该前缀；web_routes.local_models/runtime.invoke 没有第二 role check。UI LocalModelDetails 明写平台管理员维护，attach 则按 canWrite；LocalModelsPanel 默认 allowHostManagement=false，当前 ModelServicePage 未传该开关。此处是原入口/可见性不一致的隔离缺口，不授权新 Go 保留漏检；canonical HTTP/RBAC 由 root 明确决定，本叶 Scope 不硬编码角色，也不把配置权限当下载/进程批准。

失败准备的显式收口：`Operation.RetainFailure(ctx,OwnerCommit,Scope)` 只接受本次活 Operation，先与提交互斥，取消整个 Prepare，并等待其全部文件工作和 owned child 退出，再持久完整保留快照（流式64 GiB总量/原200,000项限制）与 failed-retained 回执。不删除文件、不把环境变成 Installed、不调用 owner.Commit、不改变模型指针/enabled。已登记失败目录仅作为不可执行的私有保留事实；下次安装仍是新的明确请求。未知顶层文件、坏命令回执、cleanup_unconfirmed 均阻塞。

`Store.ReconcileFailure` 在重启后只接受已经落盘的本次 joined/no-owner proof，重新核完整保留快照、命令摘要与原 intent 后续登记/清 gate；不依据‘当前没有 session’推断旧 child 已停。失观察/已登记未清 gate 可按同请求重试。任何 owner-commit-issued 均先 Lookup，且即便 Lookup 暂无回执也不会放行失败收口：没有回执并不能排除晚提交，应沿原发布 reconciliation 或提供方明确终结证据处理。先普通 Close 而未留下 failure proof 的操作不能在重启后自动收养。Runtime/文件验证码不能把 failed 映射为当前模型或环境。

该批合成回归覆盖真实非零退出、完整准备被显式取消并 join、失败原件不改、owner unknown 与 Lookup absent 不释放、重启无 durable cleanup proof 拒绝、失观察重启续收口、未知文件/cleanup 未确认拒绝。没有付费请求、真实 MLX load 或真实来源安装。

`Operation.PrepareUninstall(ctx,existing Installation,Scope)` 在 Begin 前 Verify 的同模型状态上，固定全部尚未删除、已发布 install/repair generation 的精确 weights 文件清单。失败或未登记的目录不成为删除候选。清单绑定原 Prepared SHA、原/剩余完整 inventory SHA、原 dev/inode/size/mtime/ctime/mode；最多256个 generation、200,000个文件、32 MiB计划、16 TiB累计逻辑字节（单 generation 仍限64 GiB）。这不是驻留媒体内存预算，内容始终流式。

`Removal.Commit(ctx,OwnerCommit,Scope)` 先持久 owner-commit-issued，原子 disabled 回执确认前一字节权重都不删。之后逐文件先持久 issued，再用 Kit RemoveFile 的 held-parent/隔离/前后完整 SHA 与身份核对安全删除，成功再落 deleted；无递归删除，空目录保留，原 cache/env/engine/解释器均保持。每一步 fresh Scope；晚撤权、断确认或额外文件只留下 cleanup_pending。最后全部文件确实缺失且完整剩余 inventory 一致，才落 deletion-results、更新本地权重指针并清 gate。LogicalBytes 是已核对删除的文件逻辑字节，不承诺底层磁盘实际回收量。

`Store.ReconcileUninstall` 以及 `Store.Reconcile` 的 uninstall 分派，只 Lookup 原 owner 回执，并核对原计划与进度后继续本地清理；零 pip、取件、自检或推理。未 issued 的缺失文件拒绝。issued 后缺失可据该原请求确认；若 Kit 晚失败已经把原 inode 恢复原名，只有同 dev/inode/size/mtime/mode 且重新全 SHA 的原件才可沿该 issued 请求继续，ctime 变化会被新的 held snapshot 接管并再次严格核对；替换 inode、改内容/权限/mtime、未知 quarantine 或额外文件一律阻塞。恢复不会重放 owner.Commit，末次观察丢失也不新增 publication。

共享环境的后续 Verify 不忽略 tombstone：必须从唯一已登记 publication history 找到相应 uninstall 请求、原 owner 回执、完整计划、全部 deleted 进度与 completed 结果；实际剩余整棵树重新全 SHA 必须等于该精确清单。持有私有回执 FD 后，后续 Check 核 inode/ctime/mtime/size 和完整目录；重新出现原文件或任何新文件都失效。Qwen 大模型卸载后，小模型仍可使用其当前共享环境，但只读取小模型自己的原权重。

卸载正式合成测试覆盖：owner 前零删除、unknown owner/Lookup、首文件删除后失观察重启、实际删除到进度确认之间的崩溃点、全删后 publication 观察丢失、Kit 隔离后撤权恢复原 inode、额外文件/同 SHA 替换拒绝、部分删除后出现未知原件不继续、共享 Qwen 环境的完整证明及复活文件拒绝、并发 Proof 不读可变清理树。来源文件只用固定合成归档/工具；真实模型、真实权重、正式目标和网络调用仍为零。

Zonos 官方包构建使用独立 `build-source` 私有副本：复制前重新流式扫描已核 source 归档，逐项比对提取回执及原提取树，再以 held root/FD 版本与 SHA 复制。原归档、原 `extracted-source`、engine/runtime/weights 在全部命令前后持续固定；只有本次 `official_packages` 的实际 owned child 窗口允许该副本产生修改与派生文件，原根身份不变、退出确认后全量盘点（2 GiB 原源码/派生上限及现有项数/名称限额），链接不得逃出该副本的完整登记闭包。之后依赖检查、模型检查与发布均重核冻结版本，不能用重建 inventory 收养被改的原源码。失败/未知仍保留原件与 gate。

旧 prepared record 没有 `build-source` 时继续按原精确清单读取；新目录只有确实包含在该 record 的 inventory 才可读取，旧目录突然出现这个名字也拒绝。新构建副本最终纳入同一个 prepared/publication/卸载保留环境的完整证明，不新增 Installed 或 enabled 来源。命令超时按 Source `environment.command` 默认900秒，仅 Zonos `pip sync`1800秒；model check300秒仍取固定 Source 合同。

该窄批合成工具实际改写构建副本、生成代码，再验证原提取文件不变；覆盖原归档/原提取树改写、逃逸链接、构建前新增代码及冻结后未知文件拒绝、伪造提取回执、EXCL不覆盖、旧清单无副本兼容。这里未运行真实 uv 构建、未装真实依赖、未下载或加载真实权重，不能据合成通过宣称实际 MLX 安装已验证。
