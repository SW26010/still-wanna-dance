# Windows Portable 打包

构建需要 [go.mod](../go.mod) 指定的 Go 工具链、Node.js（CI 使用 22）、Git 和 PowerShell 7.3+。用户只需要 Windows x64。面板构建还需要 MSVC x64、Windows SDK、CMake 3.24+ 和 Ninja。使用 VR 面板时，本机需要 SteamVR 和 WebView2 Runtime。脚本禁用自动工具链下载，打包前请按[开发说明](development.md#windows-环境)检查 PATH 中的 Go 版本。

```powershell
./scripts/package-portable.ps1 -Version dev-local
./scripts/package-portable.ps1 -Version dev-local -WithMihomo
./scripts/test-portable.ps1 -Zip artifacts/still-wanna-dance-dev-local-windows-amd64-portable.zip

# 一次构建两个发行包。此命令要求已有本地标签，仅在本机生成产物。
./scripts/package-portable.ps1 -ReleaseTag v1.2.3
```

开发包先运行依赖无关的前端源码/资源清单校验（`scripts/check-webui.mjs`），再通过 `scripts/go-patches.mjs` 对 `./cmd/... ./internal/...` 执行带 `no_easytier` 标签的 Go test 和 vet，失败即停止；独立干净检出可用 `-AllPackages` 扩展至 `./...`。正式包只负责交付构建与检查，业务和工具测试在 `scripts/release-preflight.ps1` 及 Actions 门禁中各执行一次，不在打包内部重复运行；它仍在独立干净检出中构建，排除原目录中被 Git 忽略的额外代码/嵌入资源。构建使用 `GOOS=windows GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0`、`-tags=no_easytier -trimpath -mod=readonly -ldflags '-s -w -H=windowsgui'`；不继承外部 GOFLAGS、工作区覆盖或 Go 实验配置，不自动下载工具链。

默认版以 `-windows-amd64-portable.zip` 结尾，支持直连和外部 SOCKS5。内置版以 `-windows-amd64-portable-with-mihomo.zip` 结尾，另加 `with_mihomo` 构建标签，包含内置核心与 zashboard。开发打包用 `-WithMihomo` 选内置版，正式打包用 `-ReleaseTag` 同时生成两版。两个 ZIP 的内部布局相同。

```text
SWD/
  SWD.exe
  runtime/steamvr/SWD-VR.exe
  licenses/
    openvr-license.txt
    OpenWebView2Loader-LICENSE.md
    JsonCpp-LICENSE.txt
    WebView2-LICENSE.txt
    WebView2-NOTICE.txt
    LICENSE
    LICENSE-MIT
    LICENSING.md
    THIRD-PARTY-NOTICES.txt
    SOURCE.txt
    SOURCE.json
```

不交付 config.json、data、videos、logs、work、本机 hosts 或空用户目录。精确交付白名单由 `scripts/portable-files.json` 和[面板文件清单](../cmd/swd-vr/portable-files.json)组成。使用说明在内置「使用帮助」中；完整条款由 `internal/legal/TERMS.txt` 嵌入，在应用内查看、保存纯文本，也可用 `SWD.exe -show-terms` 导出。ZIP 不再交付 README、条款副本或构建信息 JSON。默认布局、可选位置、生命周期及备份范围以[统一存储](storage.md)为准。

开发产物暂存于 `artifacts/<ZIP 文件名去掉 .zip>/SWD/`，ZIP 和 SHA-256 文件位于 artifacts 根。默认沿当前分支第一父提交历史选取最近的版本标签，无版本标签时采用 `dev`；`-OutputDir` 可指定输出目录。遇到同名产物报错，不覆盖已有包。

「关于」、启动日志和 `SWD.exe -build-info` 的 JSON 输出共用 EXE 内的包类型、内核标记、版本、提交 SHA、dirty 状态、UTC 构建时间、Go 版本及目标平台。机器出口在读取配置、选举实例、创建数据目录或启动服务之前返回；GUI 子系统 EXE 在 PowerShell 中可用 `& ./SWD.exe -build-info | Out-String` 读取。开发/正式构建共用 `scripts/build-info.mjs` 注入版本与时间，revision/dirty 来自实际 Go VCS 标记；缺失或 dirty 不显示为正式发行。对应源码重建独立标为 rebuild 并记录源码清单的提交，不冒充官方发行。`-Version dev-* / ci-*` 允许本地未提交代码，类型明确为 development，正式源码入口只在发行构建中提供。本地可以用 `-Version v1.2.3`，也可以省略版本并用 `-Suffix beta.1` 替换标签后缀。两种方式均生成 development 构建。

两版共用一份 `*-corresponding-source.tar.gz` 及 SHA256、`*-release.json` 和可用作 Release 正文的 `*-release-notes.md`。完整源码不放进 Portable。`licenses/SOURCE.txt` 给出该 tag 的准确源码附件 URL、提交、校验及构建入口。`SOURCE.json` 将 EXE 哈希与源码哈希绑定，发行清单 v4 在各自的 `assets` 条目中记录 ZIP、主程序与共用面板的哈希、`withMihomo`、实际模块和 `sourceRebuild` 结果。历史 v1–v3 清单仍可用于校验和升级。仅在读取 v1 单包清单时接受早期预发行沿用的 `formal` 标记。详见[完整对应源码](corresponding-source.md)。

打包时从最终源码附件重建两版。Go 重新从包内 `file:` 代理读取模块，只复用本次打包产生的临时编译缓存。逐一核对构建标签、实际链接模块及程序自报的版本能力，拒绝重复的 ZIP 或 EXE。各包通过启动检查后，再用解压得到的两个程序和临时配置验证内置版导入、默认版拒绝不可用上游、明确修复后的保存和换回内置版的解密与启动。全部成功才复制到输出目录。缺少 notices、源码、构建脚本、错误 tag/commit、dirty 或版本/哈希不符均失败。`go-lzo` 版本选项已由上游澄清，依据见[许可审计](issue-30-license-audit.md)；新发行的 `acceptedRisks` 为空，旧发行的准确历史记录仍可验证。Mihomo 已接入桌面，实际覆盖版本见[开发验证记录](validation/issue-14-validation.md)；原 LA-034/035/036 已按[验证机制](live-acceptance-process.md)分流为开发、浏览器和 Windows 环境检查，只有实际播放器接入兼容性留在 LA-025。发行链验证不能替代这些不同范围的证据。

可在具备上述 Windows 构建工具的机器上独立验证 v4 产物。其他平台运行 `verify` 时，`PATH` 中名为 `tar` 的命令须能列出并解压便携 ZIP，例如 bsdtar。若当前使用 GNU tar，请先让 `tar` 指向 bsdtar。验证成功后，结果中的 `panelRebuilt: false` 表示本机已核对面板哈希与 SDK 并重建 Go 主程序，面板本身仅在 Windows 上重建。

```powershell
node scripts/release.mjs verify --manifest artifacts/still-wanna-dance-v1.2.3-release.json
```

同一个 GitHub Release 提供两个便携包、一份完整对应源码、三个 SHA256 校验文件和一份发行清单。默认正文说明两版区别、各自的下载入口和解压运行方式，并在下载旁保留对应源码和许可链接。发布后、对外宣布前，从无凭据公共 URL 检查实际附件：

```powershell
node scripts/release.mjs verify-published --manifest artifacts/still-wanna-dance-v1.2.3-release.json
```

此命令下载并核对所有公开附件，检查对应关系并独立重建两版；任一附件 404/403/内容不符都会失败。构建前附件尚未发布，不能把本地校验当作公开可用性通过。若公开检查失败，先停止提供受影响的二进制下载，修正源码交付再重新核验。镜像需同等、免费、持续地提供匹配源码并保留声明；离线再分发默认同时附完整对应源码，不能只依赖在线链接。GitHub 自动源码快照不替代本附件。

`licenses/LICENSE` 为 GPLv3 全文，`licenses/LICENSE-MIT` 保留历史 MIT 授权与版权；自有新贡献采用 GPL-3.0-only，第三方许可不改写。`licenses/THIRD-PARTY-NOTICES.txt` 包含直接/间接依赖及内嵌组件许可全文；打包追加实际 Go 工具链声明。脚本从 EXE 模块版本校验声明覆盖，未登记版本或 replacement 会阻止打包。更新依赖需核对实际许可，不能只改声明中的版本号。单独分发 EXE 也应附带必要许可。

用户双击 SWD.exe 显示托盘，默认打开 WebUI；已确认条款时可按设置关闭启动打开，未确认当前条款时仍打开确认入口。自动加速默认关闭，首次确认后由用户点击「开始加速」；启动行为以[配置生命周期](settings-lifecycle.md)为准。同一实际 EXE 和配置重复启动才打开已有实例，不同安装或配置显示冲突及归属。无需 CMD / PS1 启动脚本。仅编译可执行 `./scripts/build-desktop.ps1`，默认输出 `bin/SWD.exe`，加 `-WithMihomo` 输出 `bin/SWD-with-mihomo.exe`。

默认配置为 EXE 旁的 `config.json`，首次成功打开即保存 schemaVersion=8。程序日志位于 `logs/`，格式、分片与容量清理统一见[日志说明](logging.md)。首次启动自动准备 `data/database/storage.sqlite` 与 `videos`；已有资料保护和自定义位置的明确新建遵循[配置生命周期](settings-lifecycle.md)。自定义 `-config`、多实例隔离、相对路径及外置库约定见[统一存储](storage.md)。无版本和版本 1～7 测试配置拒绝打开并保留原文件；已有 v8/v9 数据库可明确接入，v8 在实际打开时迁移，不迁移其他数据库格式或自动搬动旧布局。

数据库 v9 在打开受支持的 v8 库时[静默一次性迁移](storage.md#v8-到-v9-的静默迁移)；完成后旧 v8 程序不能打开该库，更早数据库格式仍拒绝，配置版本不变。下文既有覆盖升级检查只证明当时格式，本轮迁移见[v9 开发验证](validation/storage-v9-20261101.md)。

覆盖升级先退出并备份，然后只将 ZIP 的 SWD/ 内交付文件覆盖到原安装目录；不覆盖 config.json、data、videos、logs、work、外置资源或未知文件。ZIP 内层路径不随版本变化，不能将新解压的另一目录当作原实例启动。详见下方[覆盖升级与备份](#覆盖升级与备份)。

`scripts/test-portable.ps1` 解压真实 ZIP，从不同工作目录启动无托盘 EXE，检查固定路径、许可及模块覆盖、默认配置/数据库/视频目录自动准备、未用功能不生成状态或凭据、条款门禁、配置锁、程序日志、重复实例拒绝及强制停止后的重启。首次启动、重启、移动和自定义配置均断言身份 API 中的 SWD 协议、实际 EXE、配置、PID 及 OS 进程创建时间。随后覆盖解压并在原位置启动替换后的 EXE，逐文件比较覆盖前后的用户数据哈希；整目录移动后再启动，并验证同父目录的两个自定义配置并发启动且锁/日志/默认媒体隔离。Go 回归补充确认记录、通道密钥、快照的移动和外置绝对路径；已有资料保护统一见[配置生命周期](settings-lifecycle.md)，持久化版本边界见[存储契约](storage.md#持久化格式与语义)。

验证不主动接受条款、不启动播放网关、不下载歌曲、不改 hosts；真实托盘及 UAC 属于 Windows 环境检查，游戏专属场景按 [VRC 台账](live-acceptance-backlog.md)另行验证。测试退出只终止自己创建的进程，成功或失败均保留隔离目录及其中的日志供检查。默认位置为仓库忽略目录 `artifacts/portable-smoke/Still Wanna Dance smoke <随机标识>`，退出时输出实际路径；可用 `test-portable.ps1 -EvidenceDir <目录>` 指定其他持久位置。正式发布显式使用原仓库的该目录，避免材料随 `TEMP` 包装器或临时检出一起被清理；自定义目录同样应放在这些临时目录之外。

2026-10-19：发布与临时目录定向回归 7/7 通过。使用缺少 EXE 的 ZIP 验证默认位置，以及临时检出配合显式证据目录两种入口：冒烟失败退出后，包装器临时目录已删除，解压材料仍可读取。日志保存在本地忽略目录 `artifacts/windows-test-temp/release-smoke-retention-final.log`；本次未执行完整正式发布构建。

`-PreviousZip <前一版本ZIP>` 可在同一安装目录验证两个不同版本；两包都需匹配的 SHA256 和当前精确白名单，版本和 EXE 字节必须不同。未指定时仍为同包覆盖冒烟，跨版本验收需指定相应的旧包。此脚本保持条款门禁，不生成有效同意；首次启动会自动准备默认数据库和视频目录，但不导入或下载媒体。有内容的持久化数据另由下面的集成检查覆盖，不能用首次空库的覆盖结果代替。

启动正式发行前，先完成[发布前本机 Windows 完整预检](development.md#发布前本机-windows-完整预检)；本节维护产物与公开交付规则。

[`check` 工作流](../.github/workflows/check.yml)按工具与仓库检查 → 产品/race 并行 → 一次正式交付 → 自动发布执行，各验证范围共用本机预检脚本。PR/main 按[日常分流规则](development.md#测试维护与-ci-修复)决定是否运行产品与 race 测试；需要运行时使用代表性浏览器与 race，手动完整检查与正式发行使用完整浏览器及全包 race。产品作业完成真实 Console 联调、Go test/vet/build 和 gofmt。`repository-artifacts` 在分支 push／PR 时独立执行，在手动运行时由 `check` 调用并作为打包门禁；它通过 `-Scope repository` 执行产物策略及其 Node 测试和 Python 测试，工具作业不重复这些测试。Windows 真实 Console 联调使用 Edge，夹具浏览器使用锁定的 Chromium，race 使用固定版本、校验哈希的 w64devkit GCC。同一分支或 PR 的新提交取消过期检查，同一发布 tag 的运行串行且不自动取消。没有发行 tag 时只检查，不再生成重复候选包。

推送版本 tag 只记录提交。发布时在 `check → Run workflow` 选择分支或标签，填写 `release_tag`；已有标签必须指向选中的提交，新标签由 Actions 在发布时创建。留空只运行检查。

Git 标签使用 `v` 前缀和完整的 [SemVer 2.0.0](https://semver.org/lang/zh-CN/) 版本。主、次、修订号和预发布中的纯数字标识符不能有前导零。构建元数据（例如 `+build.7`）保留在标签和程序版本中，不影响排序或发布类型。附件名以 `_` 替代 `+`。

| 标签示例 | 发布类型 | 发布前检查 |
| --- | --- | --- |
| `v1.7.0` | 正式版 | 工具、仓库、完整产品测试、六组 race 和交付检查 |
| `v1.7.0-rc.1` | 候选版，标记为 Pre-release | 与正式版相同 |
| `v1.7.0-beta.1` 等其他预发布标签 | 快速预发布，标记为 Pre-release | 仓库和交付检查，跳过工具、产品和 race |

发布类型由预发布标识决定。候选版使用小写 `rc.N`，其中 N 为数字。预发布保留独立的版本号，不占用正式版标签。

使用本地 `-ReleaseTag` 预演交付时，EXE 与清单标为 `prerelease`。本地桌面构建和开发便携包标为 `development`。

发布者将版本说明写在 `docs/releases/<tag>.md`。打包脚本从标签对应的提交读取该文件，放在下载信息前。下载、运行方式和许可链接由脚本统一生成。Actions 打包时，页脚的「查看发布验证」直达该次 Actions 运行，重试发布后也能看到最终结果。

- **正式版**参考 [v1.6.0](releases/v1.6.0.md)，以「本次更新」开篇，先写最值得关注的新特性，再写影响日常使用的修复。只有本次升级需要额外操作或有重要兼容性变化时，才简短交代。如果版本说明文件缺失或内容为空白，生成的正文直接以「下载」开篇。
- **预发布版**可用一两句话概括值得试用的新功能，也可省略版本说明文件。脚本在下载前提示备份配置和数据库，快速预发布另行提示未做完整测试。

一次发布从同一提交生成两版 ZIP、共用源码、校验文件和清单，保留必要源码输入与许可，完成两版 Go 离线重建、实际 ZIP 冒烟和适用的覆盖升级检查。源码交付范围以[对应源码说明](corresponding-source.md)为准，不增加与 SWD 交付无关的上游重建门槛。正式版和候选版升级验证默认使用 SemVer 低于目标版本的最高公开正式版的默认 ZIP（旧版本为唯一 ZIP），分别覆盖升级到两个新包。快速预发行默认跳过跨版本升级；`previous_tag` 可指定 SemVer 低于目标版本的其他历史版本，通过公开清单与 SHA256 校验后下载，省去同一源码的 ci 候选构建。无历史发行时仍验证本次两版间的配置往返。持久化格式变化仍须补相应旧格式数据迁移验证。

正式版和候选版在本次完整检查通过后进入交付构建。独立发布 job 只取得该次 Actions 已验证的七个正式附件并获得 `contents: write`，上传草稿后核对 GitHub 返回的大小与 SHA256。最终 Release 的附件始终来自 Actions。

仅手动检查且未填写发行标签时可复用业务验证，通过可选 `validation_run_id` 指定本仓库一次成功的完整 `check` 运行。脚本核对工作流、来源、完成状态、产品完整检查以及六个 race 作业的实际成功步骤；普通 main/PR 代表性检查、跳过或失败作业、其他仓库、复用后的运行均不能作为基线。用完整 Git diff（含删除和重命名）按与日常分流相同的分类确认只有非业务交付文件或文档资料变化；前端构建清单中的输入和产物（包括位于 `docs/` 的数据及嵌入许可）、业务代码、业务测试、前端/Go 依赖、构建规则、验证入口和工作流变化一律拒绝复用。`release.mjs` 与 `release-source.mjs` 同时负责生产构建，整体排除在复用清单外，避免构建入口、编译参数或身份规则变更沿用旧业务结果。清单集中在 `scripts/release-validation.mjs`，复用成功后仍执行工具与仓库检查。从对应源码重建两版和 ZIP 冒烟在填写 `release_tag` 的发行运行中执行。`validation_run_id` 留空即运行完整业务检查；不通过校验会立即停止，不静默扩大或缩小范围。初次采用本流程需要建立新的完整成功基线。

| 后续情况 | 最少需要完成的工作 |
| --- | --- |
| 仅文档变化 | 复用仍适用的本机证据；正式发行时执行完整 Actions |
| 仅允许清单内的交付脚本变化 | 本机补工具/交付阶段；正式发行时执行完整 Actions |
| 业务、业务测试、依赖或构建／验证规则变化 | 本机补受影响验证，正式 Actions 完成产品与全量 race |
| 同一次运行的打包或发布失败 | 归因后重跑失败作业；成功测试不重跑，发布复用本次已上传产物。后续复用检查按各产品／race 作业的最新尝试核验，保留先前已通过且未重跑的作业 |
| 产物字节发生变化 | 重新完成受影响交付检查；不能覆盖已公开版本或不同内容的同名附件 |

仓库启用 [GitHub 不可变发布](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases)。工作流先核对草稿附件，再公开发布，不指定 Latest。发布后检查版本类型、锁定状态和标签指向，从公开 URL 无凭据回下载七个附件。签发的构建来源证明覆盖两个 ZIP、各自主程序和共用的 SteamVR 面板。只有公开校验成功才会在 Actions 摘要分别展示两版的 ZIP、主程序与面板哈希、源码提交、来源证明和实际检查范围。打包阶段已从同一源码附件重建两版，公开校验只核对下载内容。单独运行 `verify-published` 仍从空缓存独立重建。

若公开校验失败，工作流标记失败，已发布版本可能仍可下载。网络问题可重跑失败的发布作业，复用本次打包通过的同一套附件。发现已发布版本时只允许核对完全匹配的不可变发布，不会退回草稿、替换附件或重建标签。内容不符时停止发布并排查，需修正内容时使用新版本。已有草稿仍可续传，不能覆盖同名附件。

首次正式发布由 [#5](https://github.com/SW26010/still-wanna-dance/issues/5) 汇总可靠性与公开交付、[#26](https://github.com/SW26010/still-wanna-dance/issues/26) 汇总最终 Portable 与覆盖升级结果。#23/#24/#25/#27/#30 的基础实现和证据按适用范围复用，历史记录中的同源码候选包路径由上面的实际旧版本基线流程替代。开发和 Windows 剩余范围以[非 VRC 验证跟进](validation-followups.md)为准，游戏剩余场景以 [VRC 台账](live-acceptance-backlog.md)为准。历史证据见 [#26 验证记录](validation/issue-26-validation.md)，不以历史包的结果替代最终交付。

## 仓库改名或转移

[仓库信息](../internal/buildinfo/repository.json)中的 `id` 标识上游仓库，`names` 首项是离线构建使用的名称，后续各项保留历史名称。GitHub Actions 仅在仓库 ID 相符时使用当前的 `owner/repo` 生成发布说明、构建内置链接和下载地址。发布前还要核对清单中的仓库 ID、名称和本次工作流。

本地脚本在线查询仓库信息时，仅在 ID 接口返回 404 或 410 时改用登记的首个名称，最终都要核对仓库 ID。每次查询最多跟随三次重定向，目标仅限 `https://api.github.com` 上按本项目 ID 或仓库名查询仓库信息的接口。此限制不适用于发布附件下载。限流时请稍后再试。

### 迁移前验证历史构建来源

改名或转移后，按 ID 查到的仓库名称可能与历史证明中的名称不同。[GitHub CLI](https://cli.github.com/manual/gh_attestation_verify) 验证本地证明包时按证书中记录的名称核对仓库身份，无法判断旧名称是否已被其他仓库复用。

- [ ] 按 [GitHub 离线验证说明](https://docs.github.com/zh/actions/how-tos/secure-your-work/use-artifact-attestations/verify-attestations-offline)保存已签发的历史证明包和验证所需的可信根，按版本记录原仓库全名、工作流路径和源码提交。
- [ ] 逐一验证 `v1.7.0-rc.3` 两版原始 ZIP 和各自的 `SWD.exe`。用 `--bundle` 指定证明包，按原发布记录指定 `--repo` 和 `--signer-workflow`，核对源码提交 `3177112052dcd539f60f7c05788423f1ebb7ee50`。
- [ ] 四个文件均通过后，将证明包获取方式和实测命令补入[下载验证说明](verify-download.md#验证构建来源)。

样本的两份 ZIP 和发行清单已与 GitHub 发布记录核对 SHA256，两个 EXE 的 SHA256 与发行清单相符。签名验证仍待完成。

### 迁移后复核

改名或转移后运行 `node scripts/repository.mjs --sync-links`，检查并提交仓库信息、中英文 README、安全报告入口、下载验证文档和 PR 模板的差异。命令按 ID 查询当前名称，保留旧名称和历史记录。只运行 `node scripts/repository.mjs` 可查看解析结果。离线构建不需要查询 GitHub。

按更新后的下载验证说明复验同一批历史附件，确认旧版验证仍可用。

## 验证下载文件的构建来源

参见[核对下载文件与构建来源](verify-download.md)。Actions 摘要用于快速核对，验证时应确认仓库、版本、源码提交和发布工作流。早期版本的发行清单仍可用于对照哈希。

## 覆盖升级与备份

同版本换包也按以下步骤覆盖。正在使用内置 Mihomo 时优先选内置版。改用默认版时，可提前在「设置 → 网络」改选直连或外部 SOCKS5，也可在启动修复页修改，详见[配置生命周期](settings-lifecycle.md)。

1. 正常退出整个应用。优先备份所选数据库及恢复所需的 SQLite 伴随文件，建议保留主配置；完整视频按需备份。完整媒体库备份才包含全部视频。可重建状态、日志及临时文件无需日常备份；外置资源按各自位置保管。
2. 校验新版 ZIP 的 SHA256，解压到临时位置，将 `SWD/` 内的 `SWD.exe`、`runtime/steamvr/SWD-VR.exe` 和整个 `licenses/` 按原路径复制到原安装目录，覆盖同名文件，保留 config.json、data、videos、logs、work、外置资源与未知文件。从原目录启动，避免误用新目录的空配置。
3. 在「关于 → 介绍」核对版本、版本类型和文件位置。条款不变时，同用户有效确认和凭据应保留；条款变化要求重确认。跨用户/普通跨机器无法解密时保留原密文和其它数据，重新确认或配置，不隐式切换直连。
4. 遇到损坏或未来格式停止并按诊断处理，不手改版本号或删除数据库。无版本及不受支持的旧配置、旧布局不迁移，支持范围以[统一存储契约](storage.md#portable-文件契约与生命周期)为准；首发前的未公开构建须按各自的目录布局核对升级路径，也不自动扫描删除旧文件。

新增或移除交付文件须同步白名单、两条打包入口、验证脚本和说明；未来正式版之间若废弃文件需要清理，单独明确其所有权及安全处理，不按新白名单删除未知文件。停用或卸载前可在「使用帮助」中点击「恢复游戏直连」。若尚未同意新版条款且仍有 SWD 托管映射，也可直接在[条款弹窗](console.md#首次使用与条款确认)中移除。确认已移除 SWD 托管的映射或无需恢复后，正常退出并备份所需数据。退出复用已准备的权限助手，不在退出时申请 UAC；缺少权限、助手故障或强制终止可能中断恢复，按 [hosts 契约](console.md#hosts)处理。删除 Portable 不会自动恢复系统 hosts 或删除外置媒体。

跨版本入口：

```powershell
./scripts/test-portable-upgrade.ps1 -PreviousZip artifacts/previous-portable.zip -Zip artifacts/current-portable.zip
```

`test-portable-upgrade.ps1` 先验证两个真实 ZIP 的门禁、精确白名单、SHA256 和覆盖启动，再在默认目录、外置媒体、自定义配置三种布局上运行两个实际 EXE。集成测试隔离生成当前格式的配置、同用户 DPAPI 测试凭据、通道密钥、任务快照、真实 SQLite 和通过导入入口发布的合成媒体，检查两个进程读取成功、持久文件哈希保持以及日志追加。

测试根据旧 EXE 的 `-show-terms` 输出生成旧版合成回执。条款变化时，新版须先返回 HTTP 428 并提示重新确认，所有持久文件保持不变。测试随后只在隔离目录追加新版合成回执，保留原回执，再重启验证数据。条款不变时，回执文件也须始终保持原哈希。测试不读取个人数据、不接入游戏或修改 hosts。合成回执仅供测试，实际用户仍须自行阅读并确认条款。

开发包与正式包均可加 `-PreviousZip` 在输出前执行此检查；正式流程在独立干净检出中执行，证据输出至原仓库的 `artifacts/portable-upgrade/`。有历史发行时使用其实际公开 ZIP；无前一包时只完成单包验证，不能宣称连续版本已验收。格式迁移范围仍按存储契约验证。历史交付结果见 [#26 验证记录](validation/issue-26-validation.md)。

## 2026-10-11 #23 / #27 本地验收

后续 #24 运行身份收口及便携包验证见 [issue #24 本地验证](validation/issue-24-validation.md)。以下保留当次 #23 / #27 记录。

在 Windows amd64、Go 1.27.1 上验证最终代码 `798df22`（打包时待提交项仅为文档）：

- `go test ./cmd/... ./internal/...` 全部通过，`go vet ./cmd/... ./internal/...` 通过。使用正式包路径排除本地 artifacts 中历史实验 Go 源码；没有将整个含实验产物的工作目录宣称为 `go test ./...` 通过。
- `node --test scripts/*.test.mjs`：128 项通过。打包脚本自身再次执行其中 120 项 UI 测试及完整 Go 包测试/静态检查。
- `package-portable.ps1 -Version issue23-27-final` 成功；本地 ZIP 的 SHA-256 为 `64a51a80fb9847d433250378e43f225f7d4274c75cc65d79e2b83fdf2e0a2c50`。仅本地产物，没有推送、发布或上传。
- `test-portable.ps1` 对该 ZIP 实测通过：固定 SWD/ 交付、按需生成目录、独立工作目录、条款门禁、配置锁、重复实例拒绝、进程终止后重启、同格式覆盖时用户数据哈希保持、整体移动、同父目录自定义配置并发隔离、旧布局拒绝。实际 app.log 的时间为 UTC Z。
- 自动化回归另覆盖固定 SQLite/配置/快照样本、缺表/索引/新增列拒绝、未来/旧版本拒绝、缺失数据库不重建、事务失败回滚、纳秒查询竞争及时间回拨、CurrentUser DPAPI 同用户移动、篡改/未知封套保留、强制代理失败而非直连、显式凭据重配及保存失败不丢原密文。

Windows 受限沙箱中的临时文件重命名曾返回 Access denied；最终结果来自正常用户权限的本地测试，并非忽略那些失败。跨用户/普通跨机器的真实 DPAPI 环境、真实断电/磁盘耗尽、VRChat 音画、托盘交互及 UAC 联合测试本轮未执行。旧试验配置/数据库无迁移，便携覆盖验证针对本次测试的格式；#15 法律凭据防伪及 #24–#26 各自剩余范围仍独立推进。

### Fluent UI 构建检查

界面源码修改后先按开发指南重建并运行浏览器测试。CI 校验完整前端构建一致性并执行浏览器场景，测试范围及最新结果统一见 [UI 验证记录](fluent-ui-migration.md#验证与待验收)；开发包可直接使用已提交资源，只需 Node 做哈希校验。本次产品检查已经比对同一提交的 WebUI 时，交付阶段直接核对清单及文件。快速预发布或单独打包缺少该结果时，在临时检出按锁文件安装依赖并比对一次。源码包收录对应的 npm 原包和必要原稿。Portable 第三方声明包括 `docs/licenses/WEBUI-NOTICES.txt`。`test-portable.ps1` 在未确认条款的隔离进程检查新 bootstrap、JS/CSS 和 API 门禁，仍不自动接受条款或启用游戏链路。
