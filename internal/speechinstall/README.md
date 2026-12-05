# 离线语音安装基础

当前批次提供固定来源文件、持久 intent 与受限 tar.gz 解包。没有命令执行、环境发布、安装自检、Installed/Verify 成功证明、在线下载、业务配置或 HTTP 入口。解包成功仅证明归档原件和展开清单已核对，不代表模型已安装。

`Initialize(path)` 只在已初始化私有父目录中独占创建新根；既有空目录亦不收养。`Open` 只读原 marker，不补目录。`Begin(ctx,Request,Scope)` 绑定原 task UUID/request ID、model/action、ExpectedConfigRevision 和精确 `localspeech.MaintenanceContract` 摘要；先 fsync intent，再观察、创建 operation，只有这一调用获得活的 Operation。业务提供方的 `Scope.Check` 必须核管理员授权、原配置 revision 和运行时维护锁/idle；本包不复制 enabled 状态。

本批 `CheckGate` 对任何 intent 阻塞。`Inspect` 只返回 pending、阶段和摘要；相同 request 重试、重启、丢失 observer、损坏 marker/intent/Source 合同均不铸造新的写入能力。Close 只关本次 FD，不删除、复原、补写或释放 gate。执行与 owner commit/reconcile 将在后续批次另行接入；此时没有 Complete/Release 接口。

`ArtifactSource.Open(ctx,Artifact)` 由已批准来源提供一个归调用者所有的 FD。`OpenBundle(root)` 是本批实际离线提供方：文件按完整小写 SHA256 命名，根须私有且无链接，文件 NOFOLLOW 打开。`Operation.StageArtifact(role,source,scope)` 的 role 仅允许固定 `python`、`uv`、`source` 或精确 `weight:<manifest path>`；实际 URL/size/SHA 只能取 Source 合同。repair 不取得权重，uninstall 不取得安装原件。SHA 命名不是已验声明：读取后仍全量流式 SHA、精确字节数、前后 FD inode/mtime/ctime/size、独占私有副本与 fsync receipt。错误、取消和已有 partial 都不覆盖；晚失败可以同时返回真实 VerifiedArtifact，能力仍不授权执行或发布。

`Operation.ExtractTar` 仅接同 Operation 的完整归档能力。双遍读取前全 SHA；第一遍有界核每个路径/类型/长度/内容摘要与完整 gzip 校验，再开始独占解包。内部相对 symlink 和指向已列普通文件的 hardlink 可以保留；链式解析在处理 `..` 前先解析 link 前缀，拒越根、循环、绝对链接、通过链接写子项、设备/FIFO、重复名、大小写或 Unicode 规范化别名。文件 EXCL，目录0700，普通文件0600、可执行文件0700；所有操作在 held os.Root 内，完成后重新验证完整清单和未知文件、SHA、链接/FD、fsync 目录及私有提取回执。没有 RemoveAll 或失败清理；唯一原件和部分输出始终保留。

明确限额：单普通 artifact ≤8 GiB；runtime/source 压缩归档 ≤256 MiB；展开文件合计 ≤2 GiB；tar headers ≤50,000；包含隐式目录的节点 ≤100,000；名称/链接文本合计 ≤8 MiB；单路径/链接 ≤4096 字节；链接链 ≤64；提取清单回执 ≤32 MiB。文件流每块256 KiB；未知目录遍历每批128项。这些是归档输入政策，不是推理资源或安装后环境的大小政策。

测试使用真实 Go tar/gzip、FD、fsync 和文件系统，私有测试入口注入固定合成 Artifact；生产 Begin 只使用当前 Source 合同。覆盖 intent 崩溃/重启/并发、原件 SHA/链接/变更、取消/晚观察失败、内部链接、逃逸/别名/CRC/截断/容量、未知文件与 root 替换。没有读取真实权重、执行模型、下载或写正式目标。
