# 完整对应源码

正式 Windows amd64 发行必须将两个 Portable ZIP 与一份完整对应源码包放在**同一个 GitHub Release**。GitHub 自动生成的 Source code ZIP/TAR 不含依赖源码，不能替代本包。源码入口、工具链、构建参数和所有依赖固定到同一版本，重建结果按构建参数和模块身份核对，EXE 字节一致性超出此项校验范围。

正式交付使用 `scripts/package-portable.ps1 -ReleaseTag v1.2.3`，它会生成并验证两个便携包，从同一份源码分别重建两个程序；下面的 `create` 是只生成源码的低层命令，发行校验由打包入口完成。完整流程与公开附件检查见[打包说明](packaging.md)。

源码包由干净工作区的版本标签生成：

```powershell
node scripts/release-source.mjs create --tag v1.2.3 --output artifacts
```

脚本拒绝 dirty/untracked、标签不指向 HEAD、源 `go.mod` 中的模块 replacement、尚未支持的符号链接或子模块。使用 `git archive` 导出提交，忽略本地数据、缓存和未跟踪文件；`.gitattributes` 的 `export-ignore` 排除历史 `experiments/` 和 `docs/evidence/`，原文件仍保留在相同提交的仓库中。保留产品源码、测试、许可、构建脚本，以及内置图表的研究聚合数据和绘图脚本。

Windows 使用 PowerShell 7.3+ 自带的 .NET ZIP/TAR 标准库创建、列举和解包源码档案，保留 Unicode 文件名，不依赖系统 `tar.exe` 的代码页转换。TAR 条目以结构化名称和类型接受同一预检，路径穿越、控制字符、重复条目、链接和特殊文件仍在解包前拒绝；其它系统继续使用标准 tar。上游 ZIP 仍先校验固定 SHA256，既不改写归档，也不剔除非 ASCII 文件。

按生产入口分别列出默认版与内置 Mihomo 版的实际编译依赖，取并集后仅下载这些模块的完整 `.zip`，放入本地 Go proxy。同时只查询整个固定模块图的 `.mod`、`.info` 元数据和版本清单，支持只读离线解析，不再下载未使用模块的 ZIP。清单中的 `sourceIncluded` 区分源码与仅图元数据；未取得的未使用模块 ZIP 校验和允许为 `null`，不伪造已交付源码，所有实际交付文件仍记录 SHA256。完整源码模块必须有 Go h1，EXE 引用仅元数据模块时拒绝。没有裁剪原模块 ZIP，保证 Go 校验和和原许可完整。一般用途的 Go、Node.js、tar、编译器/代码生成工具及操作系统不随源码包安装。

2026-10-31 起，Mihomo `v1.19.32` 的 AnyTLS 关闭竞态使用[仓库内补丁](../patches/README.md)。源码仍交付原始完整模块 ZIP，另交付修改文件、来源说明和统一构建入口；`goPatches` 分别记录原模块校验和、原文件哈希和补丁哈希。构建入口核验后在隔离副本上应用，使用临时 `-modfile`，不改共享缓存或交付的 `go.mod/go.sum`。仅内置版的 EXE 元数据保留该替换，发布校验仅接受这一已审查修改；其他替换仍拒绝。离线重建从包内 ZIP 和修改文件重新产生副本，并核对补丁身份。

完整模块 ZIP 也不自动证明“首选修改形式”齐全：SQLite Go 模块省略嵌套的 `vendor_libsqlite3` 生成工具，实际 SQLite C 原稿也需另取。因此 `docs/licenses/source-inputs.json` 固定补充输入的版本、提交、选定路径和哈希：只从 modernc SQLite 固定 Git 提交导出 `vendor_libsqlite3/` 三个文件及 `LICENSE`，另保留对应的 SQLite 3.50.4 原始源码 ZIP。源码包 `upstream/` 保存这两个档案，不再重复交付整个 modernc SQLite 仓库。导出关闭 Git 换行转换，避免 Windows/Linux 生成不同归档。Go 模块 ZIP 内已有 Makefile、生成代码和条件参数；修改 SQLite 原稿时结合补充的生成辅助程序参考这些命令，需另装相应通用 C/Go 生成工具。普通桌面重建使用已交付的 Go 输入，不需要重新生成 SQLite。

内置 Mihomo 版支持桌面节点导入及单一策略组出口。[issue #14 验证记录](validation/issue-14-validation.md#实际桌面发行链)记录了实际桌面 EXE 的依赖、对应源码与离线重建证据，以及后续修复的验证范围。源码清单 v2 的 `productionFlags` 分别记录两版构建参数。默认版使用 `-tags=no_easytier`，内置版使用 `-tags=no_easytier,with_mihomo`。两版都排除 EasyTier 及其 WASM。发行检查同时核对 EXE 的构建标签和模块身份，每次发布仍须按实际版本重新验证。若将来确需启用 EasyTier，仍须另行核实并交付对应源码；指定 Git SHA 不可读取时，仍须单独核对上游源码发布情况。其他内嵌 `.wasm/.syso/.a/.dll` 的原始源码交付仍须复核，见[专项记录](licenses/README.md)。

产物 `still-wanna-dance-v1.2.3-corresponding-source.tar.gz` 解压为：

```text
SWD-source/
  BUILD.txt
  source-manifest.json
  source/                  固定提交受控文件，排除历史实验/验收证据（无 .git）
  proxy/                   编译所需完整模块 ZIP + 全图 Go proxy 元数据
  upstream/                生成/嵌入代码的额外原始源码和脚本
```

清单记录提交、标签、工具链、目标、参数、模块版本及 Go h1 校验、补充原始源码来源，每个文件的字节数与 SHA256。清单不记录自身哈希，整个归档另有 SHA256。原始模块 ZIP 不修改。源码和 EXE 对应检查另读取 EXE 的真实 Go build info；Windows 上还执行无配置副作用的 `-build-info` 和 `-show-terms`，核对内置身份和条款与源码一致。其它系统只覆盖静态 EXE 身份和源码重建，Windows 运行出口由 Windows 构建环境验证。校验不接受只写在外部 JSON 的版本声明；EXE 中的模块必须有实际完整 ZIP，只有元数据不够。

安装 BUILD.txt 中记录的 Go 版本、Node.js 22+、固定 pnpm，以及 Windows 上的 PowerShell 7.3+（其它系统为 tar）后，从解压目录执行：

```powershell
node source/scripts/release-source.mjs rebuild --bundle . --output ../SWD-rebuilt.exe
node source/scripts/release-source.mjs rebuild --bundle . --variant portable-with-mihomo --output ../SWD-with-mihomo.exe
```

第一条命令重建默认版，第二条重建内置 Mihomo 版。历史单包源码按其自带的 `BUILD.txt` 操作。发布校验使用独立于原始构建的全新缓存，在同一次离线前端校验后分别重建两版并比对各自的模块。

重建使用全新模块/编译缓存，`GOPROXY=file:...` 且没有联网 fallback，禁止自动下载工具链、Go workspace 覆盖和外部隐式 Go 构建参数；以 Windows amd64、CGO=0 和生产参数构建。没有 `.git`，因此显式关闭 VCS 自动标记，并由共用构建参数注入清单版本和提交；程序明确显示为「对应源码重建」，构建时间取本次重建时间。重建后核对模块版本、校验和、工具链与目标，确认输入没有被修改。若缺少依赖、必要输入或校验失败则停止。与原 EXE 比较时允许 VCS 标记及构建时间等差异，不要求 EXE SHA256 相同。

许可证依据见[许可审计](issue-30-license-audit.md)。上游已明确 `go-lzo` 为 GPL-2.0-or-later，澄清记录与固定模块原文一同保留在对应源码中；缺少源码、声明或对应关系仍会失败。

源码生成和独立重建属于交付工具验证，不改变应用运行行为，无需新增实机台账项。原 LA-033 已按[验证机制](live-acceptance-process.md)分流：网页门禁与条款展示用浏览器/集成验证，条款变更后的实际重新确认及跨用户凭据边界见[非 VRC 验证跟进](validation-followups.md#确实依赖-windows-环境的部分)。

## Fluent UI 前端源码

源码包增加 `frontend-store/`：由固定 pnpm 的 `fetch --ignore-scripts` 按锁文件收集完整 npm 包（含许可、JS/TS、source maps 和构建依赖），不把带符号链接的 node_modules 打包。支持 Windows/Linux/macOS 的 x64/arm64 构建依赖，所需包的原始内容由 pnpm integrity 和总文件清单共同校验。Go、Node、固定 pnpm 和 Windows PowerShell 属于另行安装的通用工具。

正式源码生成前检查已提交前端与源码一致。独立重建先在临时副本使用该存储执行 `pnpm install --offline --frozen-lockfile --ignore-scripts`，再执行类型检查和 esbuild 重建，比对 JS、CSS、第三方声明的实际字节，然后才构建 Go。原归档及其存储保持只读，缺包、缺资源、版本不符或字节不一致都停止。前端原稿、锁文件、构建脚本与存储随同一源码清单交付，运行 Portable 不需要 Node 或 pnpm。

pnpm v11 的 `projects/` 仅保存构建机项目链接，归档前清除；包内容与索引保留。离线安装在临时存储副本执行，避免向原源码包写入新的项目链接。此清理有 junction 目标保留测试，实际清理后的存储已完成离线安装和重建比对。

前端收集使用独立注册表缓存，并在 `fetch` 时启用 pnpm 的 `no-downgrade` 信任检查，收集每个锁定包的完整注册表元数据。默认发布时间检查可能借助在线证明服务，单独 `fetch` 留下的缓存不足以离线校验。`frontend-store/registry-cache/v11/` 随源码清单交付，只保存元数据输入，不包含构建机的 `lockfile-verified.jsonl` 校验结果缓存。每次离线重建明确使用包内缓存副本，重新执行供应链检查，避免构建机热缓存掩盖缺失材料；不关闭发布时间、完整性或信任检查。

## zashboard 静态面板

只有内置版嵌入面板。共用源码包另含 dashboard/source（完整固定上游源码）与 dashboard/store（冻结锁的完整 npm 包及注册表元数据）。收集时仅在临时 fetch 副本声明 Windows/Linux/macOS 的 x64/arm64（Linux glibc 和 musl），不修改随包保存的上游源码或锁。版本、源码/发行包摘要和重建 pnpm 版本由 internal/dashboard/release.json 固定；scripts/dashboard-source.mjs 在收集和清单验证中执行检查。安装禁用生命周期脚本，保留 no-downgrade；两项精确旧版本的 provenance 例外依据见 [核对记录](licenses/zashboard/dependency-trust.md)，不放宽其他包。

上游 `package.json` 声明 pnpm 11.20.0，而本发行的 `rebuildPackageManager` 固定为 11.25.0。收集先检查实际 pnpm 版本，并显式让 pnpm 不按上游声明下载或切换版本；使用 Corepack 时也禁用项目版本切换和工具下载，要求事先安装所需版本。该设置对源码收集的子进程生效，不依赖宿主封装器或热缓存。上游源码和锁文件保持原样。

SWD 使用按哈希核对的未修改 no-fonts ZIP，重建 SWD 时直接嵌入该归档。完整固定上游源码、锁文件、npm 包、构建入口和许可仍随源码包提供，供修改面板时按上游流程构建；发行门禁不再额外运行上游 Vite 构建，跨宿主重建直接使用按哈希核对的上游面板归档。字体是独立许可的原样资源，保留成品、来源、哈希及许可，字体直接使用上游成品。更新面板时重新运行 scripts/dashboard-notices.mjs，并审阅运行模块、PWA/CSS、预打包内联代码与字体/纹理声明。
