# 工坊源码构建工具

六个工坊选定 Core 源码后使用安装与 Web 构建入口。原生工具生成器可在选源前独立运行。这些入口只依赖 Python 3.11+ 和 Node.js 22.12+ 标准库，构建命令使用工坊与 Core 已声明的依赖。无需发布或安装额外 npm 包，桌面运行时也不加载这些脚本。

## 选择和安装

在工坊根目录运行 `python3 scripts/setup.py`。工坊负责读取 `fpl-core.lock.json`、校验缓存与公开构建入口、选择版本，以及在安装结束前持有本工坊的互斥锁。开发时可以用 `--core-source <目录>` 显式选择本地源码。缺少构建入口的源码会在切换链接前被拒绝。

工坊持锁时通过 `runpy.run_path` 加载已选 Core 的 `packages/js/runtime/workshop-build/install.py`，调用 `install_workshop(root, desktop=False)`，其中 `root` 为工坊绝对路径。安装阶段核对选择，依次冻结安装 Core、构建 Core UI 库、冻结安装工坊、强制刷新 Web 的本地文件依赖，再执行工坊的 Web 构建。传入 `--desktop` 或检测到现有桌面依赖时，才刷新桌面依赖并检查 Electron。任一步失败就停止，已完成的安装步骤不会自动回滚。

多个工坊通过 `--core-source` 使用同一个 Core 时，安装器在首次安装命令前用 `flock` 独占实际 Core 目录，直到工坊构建和可选的桌面依赖刷新结束。即使使用不同的符号链接，后启动的安装器也会等待，避免后一次构建清空前一个工坊正在复制的 UI 产物。不同 Core 目录可以并行。安装完成或抛错都会关闭目录描述符，所选源码树不增加锁文件。此锁仅协调经过该安装器的命令，直接执行构建命令时仍须避开同一 Core 的安装过程。

## 构建

工坊的 `scripts/build-web.mjs` 从 `.runtime/core-source/packages/js/runtime/workshop-build/build-web.mjs` 具名导入 `buildWorkshopWeb`，由宿主声明本机品牌要求：

```js
await buildWorkshopWeb(root, {
  local,
  brand: { mark: "my-workshop-mark.png", requiredFiles: ["my-workshop-cutout.png"] },
});
```

`mark` 是品牌目录内的标识路径，`requiredFiles` 是宿主需要的额外文件，可省略。两者仅接受目录内的相对路径。公共机制不读取工坊包名、不列举业务应用，也不决定哪种编辑器需要剪影。入口支持任意名称的工坊目录和无 Git 元数据的 Core 源码归档。调用方须预先选择源码并准备对应依赖，构建不会自动选源、安装或下载依赖。

- `pnpm build` 使用工坊的 TypeScript、Vite 和应用配置。Vite 负责清空并生成 `.runtime/web`。工坊图标取自 `src/icon.svg`，产物为 `app-icon.svg`。Core 的 `web/public/providers` 同步到 `providers` 和 `core-assets/providers`。
- `pnpm build:local` 额外使用工坊和 Core 各自的 `.runtime/assets/brand`。仅在此模式下检查宿主声明、Amadeus 模型和两张海报、共享加载素材，再复制到 `brand` 和 `core-assets/brand`。缺少声明、资源不可读或声明路径越界时，在编译或 Vite 清空旧产物前停止。公共构建不检查该声明，也不复制私人品牌。

## 本地文件依赖快照

`file:` 依赖在 pnpm 中是安装时的包快照；Core 源码链接指向当前目录，不代表工坊已安装的 `@fpl/core-ui` 也已更新。仅重建 Core UI 或工坊 Web，可能继续使用旧的共享组件。

共享构建入口在编译、清空旧 Web 产物前，将宿主声明的 `@fpl/core-ui` 本地目录包与实际安装包逐文件核对（`package.json` 与 Core UI 的 `files` 清单），通过时输出输入摘要。缺失、新增、删除或内容不同都会停止并提示刷新；检查只读，不下载、安装或重写锁。它核对已编译包的安装快照，不证明 Core 的 `dist` 已由最新源码生成。注册表和不可变 tarball 依赖不受这项本地源码检查约束。

检查面向 Core UI 当前的字面文件／目录清单，保留普通点文件，排除 npm 不打包的软链接、`.DS_Store`、`.git` 与 `node_modules`；允许清单中的可选文件在两端都缺失。不比较清单外自动附带的 README 或安装器元数据。通配符和越界路径会明确拒绝，不将本工具当作通用 npm 打包文件规则实现。

开发中修改共享 UI 后，先在所选 Core 根目录构建库（本机品牌模式使用 `DSH_FPL_INCLUDE_LOCAL_BRAND=1 pnpm --dir web build`；公共模式使用 `pnpm --dir web build`），再在受影响工坊的 `web` 目录显式刷新：

```sh
pnpm install --offline --frozen-lockfile --force
```

然后执行工坊原有的 `node scripts/build-web.mjs --local` 或公共构建入口。刷新重用本机缓存，缺少依赖时失败，不自动联网；不需要每次普通构建都重装。全新环境或需要重新选源时，仍使用已有 `scripts/setup.py` 完整安装入口。共享 Core 的构建与刷新须避免和其他直接构建并发；完整 setup 自带上述目录锁。现有运行中的页面或已经封存的验收夹具不会自动替换为新产物，验收应重新创建隔离夹具。

## 离线生成 DSH 工具

`native_tools.py` 是标准库实现。每个工坊提交与其 Core 锁逐字节一致的 `scripts/generate-native-tools.py`，在新检出的独立仓库也能执行。更改实现时先提交 Core 并更新各工坊的版本锁，再从 Core 根目录同步已锁定的源码。可用 `--application visual-workshop` 限制同步范围。

```sh
python3 tests/integration/scripts/sync_native_tools.py --repos ../
python3 tests/integration/scripts/check_core_pins.py --repos ../
```

在工坊根目录运行 `pnpm tools:generate`，或用 `python3 scripts/generate-native-tools.py --check` 只核对清单。输入是本工坊的 `native-tools.config.json`、`src/operations.json`、`contracts/ownership.json` 和 `contracts/source-openapi.json`，输出为 `src/native-tools.json`。业务工具必须属于工坊公开操作且匹配服务和操作声明。只有明确标为 `assets` 的文件上传与原件读取可使用共享素材操作。目录名不影响准入，生成过程不启动产品或授予调用权限。

## 维护验证

在 Core 根目录运行 `python3 -B tests/integration/tests/test_workshop_build.py` 和 `python3 -B tests/integration/tests/test_core_pins.py`。测试使用临时源码树、合成资源和替代安装命令。组合验收另用 `python3 -B tests/integration/scripts/check_core_pins.py` 核实工坊锁定的实际提交，并在隔离工坊副本运行真实构建。
