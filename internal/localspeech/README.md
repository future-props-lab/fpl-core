# 本地语音叶组件

`Prepare` 只接受 Source 两种协议/三个 model ID、恰一个 audio 引用及各自声明参数。Reference 的账号/应用归属仍由 owning driver 核验。Source typed seed/emotion_strength 使用 Kit 的已验证 Pydantic 标量语义；原 Task fingerprint 不改变。Snapshot 是显式私有冻结端口，普通 fmt/JSON 不显示完整请求。

`Attest` 必须得到环境安装方的 `VerifyEnvironment` 能力，没有回调或回调失败就 not-ready。它不安装、下载、执行模型或伪造 ready。配置中解释器分发根与环境根分开，支持已核标准 venv symlink。初次全 SHA、后续 held FD 版本重核；所有路径/配置/attestation 的普通 JSON 与 fmt 均脱敏。

`CreateJob` 从已授权资源 FD 创建私有 parent 下独占 task UUID 目录，复制核验参考到固定 `reference.audio`，保留 `.speech-job.json`。已存在任务目录拒绝收养；错误可返回 partial Job；`Close` 只关本次句柄，不删除原件。`Run` 只允许这个新 Job 句柄一次，先持久 issued 回执，再外发 stdio，任何未知不再 Exchange。此回执是从属原件/协议事实，不替代 Core TaskStore。

`NewSupervisor` 没有启动副作用。Options 默认 Source idle300s/request600s，仅允许缩短。Kit StartDuplex 负责本次进程组；同一 supervisor 串行、同模型复用、换模型先关闭旧进程。fresh 授权在发出前、等待中、响应后执行；环境证明每次控制 IO 重新核验。授权/observer 回调不在 Supervisor 锁中调用，回调调用 Close 不会因等待 Run 本身死锁。Close 取消并等待 owned child；清理未确认单独保留阻塞事实。

`Scope.Observe` 接收小私有 Observation，调用 `PrivateJSON` 交 owning driver 持久化。正向结果与晚撤权/观察失败可以同时返回；事实不因 error 丢失。输出只从这个 Job 固定 `speech.wav` 读取，完全忽略 worker 选择的路径；部分/未知始终保留，不能直接交付。`Result.Original` 仅在已确认 completed、无未确认清理时返回新只读 FD、固定根与 Expected。owning driver 必须 fresh authorize，再调用 `videoresult.BindLocalOriginal` / `MaterializeLocal` 验证 PCM16 并复用唯一资源发布事务。

`OpenCompletedJob` 只读恢复已经完成且被持久观察的同一 Job。调用者必须传同任务**最后一条可信私有状态**，不能从 HTTP 或挑选较早的 completed 记录；当前磁盘 receipt 必须完整相等，较新的 partial/cleanup_unconfirmed 会阻止旧证据覆盖。恢复再验 root/JobID/完整字节SHA/FD版本，句柄永远 used，不能 Exchange。返回 Result 由调用方 Close，不创建/修复/清理任何路径。

本层没有公共 endpoint、Catalog/TaskStore owner、模型安装管理、重启自动推理或历史任务重放。Job 历史保留并不提供重启重发权；显式模型恢复和可信观察读取由 root driver 后续接入。环境证明缺失时保持 runtime blocker，合成子进程通过不代表真实模型验收完成。

98 个 Source 参数向量由 `testdata/source_parameters.py` 在 Python3.13/Pydantic2.14.4 生成，覆盖 Qwen/Zonos 参数 DTO 的选定接受/拒绝/规范化；不是全部 Execution、资源或平台合同覆盖。文件引用、监督、保留与资源发布另有独立测试。
