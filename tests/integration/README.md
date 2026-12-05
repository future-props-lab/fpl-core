# 跨工坊联动验收

本目录维护原工作区的验收脚本、测试、TestWithProof 配置与目录。Core 使用当前检出的已提交版本，其他应用使用 workshops.lock.json 中的提交。旧工作区可继续运行自己的旧版本。

在 Core 根目录运行以下命令准备一个新目录。可选的 `--providers /path/to/repos` 从已有仓库离线检出同一组固定提交。准备过程只复制版本化源代码和验收入口，运行依赖按所选测试安装，测试数据放在新目录。

```sh
python3 tests/integration/prepare.py ../fpl-acceptance
cd ../fpl-acceptance
python3 -m unittest discover -s tests -p test_native_build_inputs.py
python3 scripts/check_go.py --list
```

Go 组合可通过 FPL_GO、GOMODCACHE 和 GOCACHE 指定本机工具链和缓存。执行实际联动场景时，从准备好的目录运行原有 TestWithProof 条目。旧 Python 和桌面场景的外部依赖仍以各应用的正式说明为准。
