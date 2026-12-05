# 本地语音模型用例

`Driver` 将 `local_qwen_tts`、`local_zonos_tts` 的 `kind=local` / `speech_synthesis` 接到原 ModelOwner Broker。支持定义仍由 `localspeech.Prepare` 的三项固定 Source 模型决定，不启用退役 SenseAudio，不另建任务或安装器。其他连接全部转交 `Fallback`，不要求它们配置本地语音授权或环境端口。

`ValidateContext` 在准入前要求 RuntimeProvider 返回明确模型的 ready 能力，并在参考资源读取前后调用附加 `Authorize(ctx,applicationID)`。Broker 的原凭据/应用准入检查继续是最终权威。引用必须恰好一个，MIME 大类 audio、归当前应用或 core；跨应用资源不读取为推理输入。纯 Prepare 不改变原 Task 请求和 fingerprint。环境或必需端口未核验返回 503，不创建任务目录、不自动安装或启动引擎。

运行方提供两个分开的端口：

- `RuntimeProvider.Resolve(ctx,modelID)` 返回已安装、已验证的 `Runtime`，只核验，不安装。生产可返回 `ConfiguredRuntime{Model,Root,Attestation,Supervisor}`；空 Attestation、空 Supervisor、无效私有 Root 都不能 ready。Attestation 必须来自 `localspeech.Attest` 的完整环境/权重证明；enabled 或目录存在不是证明。监督器由账号运行时持有并负责关闭，Driver 不为每个任务创建监督器。
- `RuntimeProvider.JobRoot(ctx,modelID)` 返回原先初始化的固定私有任务根，供只读恢复使用。不能取请求/worker 的路径，也不能依赖加载权重。恢复不会调用 Resolve。

`Runtime.Run` 接收原任务 Scope、冻结 Prepared 和一次性的 owned Job。结果的 `Observation/Original/Close` 与 `localspeech.Result` 相同；生产适配器直接委托已有 Supervisor。`ExecuteObserved` 只接受 Broker 发出的非 recovery `CurrentModelAuthority`。它先持久 `speech_prepared` 和 `speech_attempt`，然后用每次 fresh authority 的 Scope 调用引擎；每条 `speech_local` 包含原 task/app/JobID/prepared SHA 和小的原件摘要。prompt/参考文本仅在私有冻结记录中，不进入 public result；路径只保留根 SHA，worker 任意路径没有效力。

完整的正向观察与晚失败可以并存。返回结果不能覆盖较新的回收未知观察。明确 worker failed 且无 cleanup unknown 可成为已知失败；中断、部分文件、晚撤权、观察失败、回收未知保留 unknown，不产生不可变的假终态，也不重发引擎。Source 指标按原字段在 `metrics` 对象中公开（包含 `ok:true`），顶层仅 `resources` 与 `metrics`，无费用字段，不生成 fee=0。

`LocalSink` 复用 `videoresult.Stager` 的三个现有端口：`BindLocalOriginal`、`MaterializeLocal`、`RecoverIfPresent`。只接同任务固定 `speech.wav` FD、完整 bytes/SHA/MIME 摘要，再复用 PCM16 校验、私有暂存/回执和唯一发布事务。Driver 不实现另一个文件库或 publisher。返回资源需与原摘要及确定 ResourceID 一致，保留名称 speech.wav/audio/wav。

`RecoverObserved` 仅接受 Broker 的原任务 recovery authority 和可信 ModelEvidence。先验证冻结输入/attempt 与**最后**一条 speech observation：最新 partial 或 cleanup unknown 会阻断，即使较早已有 stager receipt。已确认失败不重跑。仅 completed 可先核已有 stager 原件/资源；found+error 不得回源。精确没有 stager receipt 时，用固定 JobRoot、原根 SHA 和 `localspeech.OpenCompletedJob` 核原 Job marker、JobID、完整 SHA，再交同一 publisher。整个路径不会 Resolve、读取参考音频、启动引擎或创建新 Job。原任务若已经 interrupted/cancelled，成功核对按 TaskStore 原语义保留旧状态并持有 `Outcome.Status=completed`，不改写成重新运行的任务。

Source 依据是 `python/dsh_core_worker/{runtime,local_models,models}.py`、已提取的 local_models DTO 与独立 workers；参数/环境/监督 Source 向量见相邻 `localspeech`。本包回归使用真实 Core Broker/TaskStore/Resources/Stager，以及 Kit StartDuplex 的合成 stdio 子进程和真实 PCM16 WAV。替身不会构造假的 production Attestation。覆盖准入未 ready、应用归属、幂等、已知失败、取消、晚撤权、丢失观察、未知资源提交、重启只读恢复、原件/marker/绑定变化和旧完成状态不能覆盖新 cleanup。

本批不包含 Tenant/HTTP/native catalog 装配、安装器或平台真实推理验收。没有下载权重、启动旧 Python 业务服务、读取真实密钥或修改正式目标。真实安装证明及 Apple Silicon 三模型推理仍须独立验收，合成链路通过不会解除这些 blocker。

`testdata/source_result.py` 只执行实际 Source `LocalModels.execute` 的 AST 方法，以 schema/runtime/resource 替身提取三个模型的返回封装向量，并绑定原文件 SHA；这层验证 resources/metrics 结构，不冒充 DTO 或真实推理验收。
