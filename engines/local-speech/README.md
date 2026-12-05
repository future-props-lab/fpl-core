# 独立本地语音引擎

此目录只承载 Core 已有的 Qwen / ZONOS3 独立推理 worker 及锁定配置。worker 不导入旧 Python 业务服务器、账号库、任务队列或 HTTP 服务。Go `internal/localspeech` 持有调用、进程监督与私有任务原件；最终资源由原公共 publisher 发布。

`scripts/extract-go-local-speech-engine.py` 从本仓维护的 Source 原样提取；`--check` 只读核对。`source-manifest.json` 记录每个源文件/产物大小与完整 SHA。Go 内嵌同一清单，运行时不能以调用方另给的清单替代。manifest 还保留其他本地增强模型的原始定义，但此目录只支持三个语音 model ID；没有启用 RelayVSR/FFmpeg 或任何退役协议。

必须保留两个独立环境：

- Qwen 两个 Base 模型共用独立 `v1` 环境，使用 `qwen/requirements.txt` 的哈希锁；Source 安装合同是固定 Python/uv 档案，`uv pip sync --require-hashes --only-binary :all:`。
- ZONOS3 使用独立环境版本 `a50e14117d99181ba7f28047b451ba03ba1a09a9`，使用 `zonos/requirements.txt`；官方源码档案也由 manifest 固定大小/SHA。Source 在锁定依赖同步后对该已核源码的 `model` 与 `servers/mlx` 包使用 `--no-deps --no-build-isolation`。不启动其附带服务，不与 agent/video/Qwen venv 合并。

解释器与 uv 的档案、模型 revision、各权重文件完整 SHA/size 均按 `manifest.json`。Source 运行平台仅 Apple Silicon、macOS 15 或以上；不据此宣称 Windows/Linux/Intel 或当前设备可运行。没有安装器、自动下载、宿主 Python 搜索或运行时自动修复。原 Source 的 `ready=1` 不构成 Go 的安装证明。

运行方必须给 `localspeech.RuntimeConfig` 的明确环境/解释器分发根和 mandatory `VerifyEnvironment` 回调：回调核对安装方已发布的环境回执、精确运行文件与依赖自检。标准 venv Python symlink 可指向这个明确私有分发根内的精确 SHA 目标，不能指向 Brew/系统/任意宿主 Python。Go 初次 attestation 完整核权重/worker/锁文件/解释器 SHA；后续保留 FD 并核路径、inode、ctime、mtime、size。版本改变拒绝，环境回调不缓存。

Go 启动明确解释器并传 `-I`、本 worker 文件、已验模型目录；仅显式 PATH/LANG/HOME 和 offline/no-user-site 变量，没有继承宿主凭据。offline 环境变量不是 OS 网络沙箱证明。协议保留 Source 单行 JSON、65536 字节帧、单 worker 串行、切模型关闭旧 worker、300 秒 idle 与600 秒请求期限。错误/取消等候 Kit 所持进程组回收，不自动重发未知请求。

本轮正式测试使用实际子进程/stdio、Source 两个 worker、合成 MLX/Torch/模型替身及标准库真实 WAV，再走 Go 实际资源库。它验证工程与协议，不验证真实 MLX、libsndfile、权重加载、性能或硬件容量。真实 runtime attestation 与三模型推理验收仍需独立完成。
