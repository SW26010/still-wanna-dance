# 完整对应源码

在下载便携包的 Release 页面选择 **完整对应源码**（`*-corresponding-source.tar.gz`）。默认版与内置 Mihomo 版共用这一份。便携包的 `licenses/SOURCE.txt` 给出版本、提交、下载地址和 SHA256。GitHub 自动生成的 Source code ZIP/TAR 缺少依赖源码和补充原稿。

[GPLv3 第 1、4、5 和 6(d) 条](https://spdx.org/licenses/GPL-3.0-only.html)是网上分发的依据。保留适用的许可、版权、修改和免责声明，并在程序下载处明确提供同等方式、无额外费用的对应源码。源码包括首选修改形式和所需的构建、安装及运行控制脚本，通用工具由使用者另装。若使用其他服务器，发布者仍须保证对应材料可按要求取得。镜像及离线再分发者应按自己的分发方式履行义务，见[许可说明](../LICENSING.md)。

本项目将材料随版本存档，方便用户一次下载、长期核对，也免去维护跨版本附件索引。归档数量、缓存选择和重建次数属于发布流程的选择。

## 重建程序

解压后进入 `SWD-source/`。按 `BUILD.txt` 安装记录的 Go 版本和 Node.js，Windows 使用 PowerShell 7.3+，其他系统使用 tar。按需选择一条命令，输出放在解压目录外。

```powershell
node source/scripts/release-source.mjs rebuild --bundle . --output ../SWD-rebuilt.exe
node source/scripts/release-source.mjs rebuild --bundle . --variant portable-with-mihomo --output ../SWD-with-mihomo.exe

# 在配有 MSVC x64、Windows SDK、CMake 3.24+ 和 Ninja 的 Windows 上重建两版共用的面板
node source/scripts/release-source.mjs rebuild-panel --bundle . --output ../panel-staging
```

上述命令从空 Go 模块和编译缓存开始，校验文件后直接嵌入已核对的界面资源。Go 只使用包内 `file:` 模块代理，禁用自动下载工具链和外部工作区。重建程序标记为「对应源码重建」，保留原版本与提交，记录本次构建时间。可按模块和构建参数验证对应关系，EXE 的 SHA256 可以不同。

如需修改，在 `source/` 的副本中按[开发说明](development.md)构建。前端开发需要联网安装锁定的工具。完整性校验面向原始解压目录，修改后请使用开发构建入口。

## 源码包内容

| 路径 | 用途 |
| --- | --- |
| `source/` | 标签提交导出的项目源文件、构建脚本、锁文件、许可、补丁、内嵌资源和图表数据。历史实验与验收证据仍可从该提交取得 |
| `proxy/` | 两版实际编译模块的原始 Go ZIP，以及只读解析完整模块图所需的 `.mod`、`.info` 和版本列表 |
| `npm/` | 按包名和版本收集的原始 npm 压缩包，保留源码、带原稿的 source map 和许可。两个前端共用相同版本 |
| `dashboard/source/` | 固定提交的 zashboard 源码、锁文件和构建入口 |
| `native/` | v4 起提供由 `source/cmd/swd-vr/sdk.json` 固定的 OpenVR 源码、WebView2 SDK 原包和 OpenWebView2Loader 源码，供 Windows 离线重建面板 |
| `upstream/` | [补充材料登记](licenses/source-inputs.json)中的原稿、生成脚本和嵌入组件来源 |
| `source-manifest.json` | 提交、标签、目标、工具链、两版参数、模块、补丁、补充材料和逐文件大小与 SHA256。归档另附 SHA256 |

### Go 模块与嵌入组件

默认版使用 `no_easytier`，内置版使用 `no_easytier,with_mihomo`。两版均为 Windows amd64、CGO 关闭。`sourceIncluded` 区分完整模块与仅用于解析的元数据。实际链接的模块必须提供完整 ZIP 和 Go h1 校验。内置版的 [AnyTLS 补丁](../patches/README.md)从原始模块与修改文件在隔离副本中应用，`goPatches` 记录双方身份，原始 ZIP 和共享缓存保持不变。

SQLite 另附 `vendor_libsqlite3` 生成工具、许可和对应 C 原稿，修改时参照模块内的 Makefile。Wintun 保留已核对的源码和签名发行档案。两版都排除 EasyTier WASM，启用前需另行复核源码。新增或升级内嵌二进制和生成代码时，按[许可登记](licenses/README.md)检查原稿与脚本，缺项补入同一份登记。

### Fluent UI 前端源码

`pnpm --dir webui build` 从 esbuild 实际写入产物的输入同时生成 [WebUI 声明](licenses/WEBUI-NOTICES.txt)和[依赖清单](licenses/webui-packages.json)。同一包的不同版本分别保留。每份前端清单记录锁文件摘要和每个原包的 SHA-512，收集时检查版本、摘要、缺项和冲突。原包中有些 TypeScript 原稿保存在 `.map` 的 `sourcesContent` 字段。只有发行代码或缺少生成原稿的依赖另附固定提交的上游快照，如 React 和 Fluent 图标。

修改 SWD 配色时，直接在 [`FluentProvider` 的主题设置](../webui/src/ui.tsx)覆盖所需颜色。常规构建使用锁定的 npm 包。

`@fluentui/tokens@1.0.0-alpha.24` 原包在 `lib/global/colors.js.map` 和四份 `lib/alias/*Color.js.map` 中保留了全局色和主题的 TypeScript。这些文件由上游生成。[上游入口](https://github.com/microsoft/fluentui/blob/b6351802032e9af61bf03033d22cb354b2e2822c/scripts/generators/src/token-pipeline.ts)引用的微软设计 JSON 未能取得。`upstream/` 保留入口脚本和公开转换器供核对，无法据此复原微软的设计流程。

如需修改依赖本身，可在已安装 WebUI 依赖的项目副本里使用 [pnpm 补丁](https://pnpm.io/cli/patch)。以浅色主题为例，从项目根目录执行以下 PowerShell 命令，把原包中的 TypeScript 取到单独的补丁目录。

```powershell
$edit = Join-Path (Resolve-Path ..).Path 'tokens-patch'
pnpm --dir webui patch '@fluentui/tokens@1.0.0-alpha.24' --edit-dir $edit
$js = Join-Path $edit 'lib/alias/lightColor.js'
$ts = [IO.Path]::ChangeExtension($js, 'ts')
$source = (Get-Content -LiteralPath "$js.map" -Raw | ConvertFrom-Json).sourcesContent[0]
[IO.File]::WriteAllText($ts, $source)
```

编辑 `$ts`，再在同一会话中编译并应用补丁。`patch-commit` 会在副本中记录补丁并更新 pnpm 配置和锁文件。

```powershell
pnpm --dir webui exec esbuild $ts --target=es2022 --sourcemap "--outfile=$js"
pnpm --dir webui patch-commit $edit
pnpm --dir webui build
```

### zashboard 静态面板

只有内置版嵌入上游未改动的 no-fonts ZIP。常规发布核对 ZIP、源码提交、上游锁文件、[依赖清单](licenses/zashboard-packages.json)和声明。

更新面板时，按开发说明安装 WebUI 依赖，准备 [release.json](../internal/dashboard/release.json) 指定的 pnpm。在仓库根目录执行 `node scripts/dashboard-notices.mjs`，或在命令后附上已下载的上游源码 ZIP 路径。两种方式均在解压和执行上游代码前核对固定提交地址和 SHA256。Windows 用 PowerShell 解压，其他系统需要 `python3` 和标准库 `zipfile`。脚本冻结安装、禁用安装脚本并按[精确例外](licenses/zashboard/dependency-trust.md)检查供应链策略，运行 Vite 生成清单和声明。复核 worker、PWA、CSS、[预打包代码及字体纹理](licenses/zashboard/README.md)，再重建 WebUI。

如需修改 `tldts@7.4.13` 的后缀树，解开 `upstream/tldts-200a338c.tar.gz`，把 `upstream/publicsuffix-3955e3ec.tar.gz` 根目录中的 `public_suffix_list.dat` 放入其 `publicsuffix/` 子目录。这个版本由 [tldts 的子模块记录](https://github.com/remusao/tldts/tree/200a338cf46f31c27ec2ab16914d683041f8e053)确定。在 tldts 根目录按其锁文件安装依赖后运行 `yarn generate-data`，得到 `packages/tldts/src/data/trie.ts`。避免使用会拉取最新列表的 `yarn update`。

## 发布与验证

自 v3 起，发行清单、源码清单和便携包 `licenses/SOURCE.json` 中的 `repositoryId` 必须与项目的[固定仓库 ID](../internal/buildinfo/repository.json)一致。`repository` 记录发布时的名称，用于核对当时的附件地址和包内 `licenses/SOURCE.json`。v1、v2 清单没有 ID，按登记的仓库名称核对。公开回下载和升级基线下载使用该 ID 对应的当前仓库，仍按原清单验证文件名、大小和 SHA256。详见[仓库改名或转移](packaging.md#仓库改名或转移)。

日常发布使用[打包入口](packaging.md)。仅收集源码时可在干净且标签指向 HEAD 的检出中运行 `node scripts/release-source.mjs create --tag v1.2.3 --output artifacts`。脚本拒绝未审查的模块替换、符号链接和子模块。解包前检查路径、重复项和文件类型，Windows 使用 .NET 处理 Unicode 路径。

1. 同一提交已通过本次产品检查时复用 WebUI 比对结果。快速预发布和单独打包缺少该结果时，在临时检出执行冻结安装、类型检查和实际构建比对。两条路径都核对导出文件的哈希。
2. 用最终归档的模块代理构建两版程序，再从解压源码重建两版。重建使用空模块缓存，只复用此次打包的临时 Go 编译缓存。校验目标、参数、模块、补丁、程序自报身份和条款，检查源文件未被改写。v4 同时从归档的原生 SDK 编译面板，在独立构建目录从解压源码再编译一次，并逐份核对两个 ZIP 内的面板许可。
3. 需要独立复核时使用上方重建命令或[公开发行验证](packaging.md)。清单 v3 起使用 `sourceRebuild` 记录各版结果。历史 v1、v2 的 `independentRebuild` 和 pnpm 离线存储按原格式验证，重建时遵循对应版本的 `BUILD.txt`。
