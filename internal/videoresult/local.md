# Source 本地语音原件

`Stager.BindLocalOriginal` 核对服务端固定的绝对私有 worker 输出根、唯一相对叶子 `speech.wav`、调用方已持有 FD 和 `LocalExpected`。它重新持有独立只读 FD/目录句柄，核验文件身份、版本、完整 SHA、大小和 WAV PCM16 RIFF 结构；绑定原 task/application 与本 Stager marker。`LocalOriginal` 不可 JSON 序列化，格式化不显示路径；`Close` 仅撤销本能力的句柄，不关闭调用方 FD，不删除来源或暂存原件。

此端口只能由已授权的本地 worker/模型 Driver 调用；`rootAbs` 与 `relative` 不是 HTTP 字段或 worker stdout 返回的可选路径。`LocalExpected` 固定为 `speech.wav`、`audio/wav`、非空且不超过原资源 256 MiB 上限、规范完整 SHA256。它没有创建任务、执行 Python、安装模型、网络请求或获取新授权的能力。调用者先停止对输出文件的写入并记录真实 engine 结果；绑定目录本身并不代替 ModelAuthority。

`MaterializeLocal` 以 `task.media` EXCL 暂存，逐块 fresh auth，保完整 SHA/字节/RIFF 校验，fsync 后记录完整事实，再调用本包唯一 `publish`。持久策略为 `local_wav_pcm16_v1` / `source_local_speech_v1`，保存 root device/inode+path 的摘要、固定 relative 摘要与期望内容，不保存来源路径。新字段 `local_original` 为可选字段；既有 URL/inline 记录仍按原规则解释。

晚撤权或 observer 失败不抹去已经完整核实并 fsync 的字节与 private receipt，也不向调用方交付资源。中途取消、源路径替换、文件内容/身份变化或写入失败保留 partial，不能自动补写。已有任何主回执禁重新复制；unknown `Put` 只核对同 ID 的实际资源回执，不能重 Put。`Recover` / `RecoverIfPresent` 重启后只读本次已暂存原件，重新做内容与权限验证；没有回源、重新下载或重跑 engine 的参数。普通 URL/inline 入口不能收养 local policy。

测试包含真实资源库、Source 独立 Qwen worker 的执行合同（合成 MLX/numpy、wave 支撑的 soundfile 边界）、真实 Python 标准库 PCM16 WAV，以及损坏格式/错 SHA/错绑定/越权/源文件替换/传输中变更/晚撤权/observer 失败/unknown Put/重启/多能力并发。Source worker 对照不是实际 libsndfile 或 MLX 推理验收；没有下载或加载权重，也没有解除本地 runtime attestation blocker。
