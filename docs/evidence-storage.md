# 证据与大文件存储约定

本约定说明已按[公开内容边界](README.md)筛选的技术证据如何存放与校验，适用于仓库文件和公开附件。

Git 保存源码、报告、精简统计、纯矢量 SVG 和清单。完整实验轨迹、逐请求记录、图片、压缩文件及构建产物使用版本化附件。必要的二进制测试样本单独登记：`internal/cacheproxy/testdata/storage-v2.sqlite` 至 `storage-v8.sqlite` 冻结保留，v2～v7 覆盖旧格式拒绝，v8 覆盖旧结构及迁移边界；`storage-v9.sqlite` 覆盖当前格式全部 10 张表、重开与备份。v8 原始占位 URL 无法迁移的失败样本保持不变，成功转换使用仅修正 URL 的隔离副本，见[v9 验证](validation/storage-v9-20261101.md)。产品运行所需的 `internal/branding/logo.ico`、`logo-light.ico` 及 EXE 图标资源 `logo_windows_amd64.syso` 另按精确路径、字节数与 SHA256 登记，保证普通离线构建不依赖附件下载。

## 文件归属

曲库离线默认封面位于 `internal/console/assets/webui/category-covers/*.webp`，属于运行必需的产品素材。每张限定 256 KiB 以内，按精确路径、字节数、SHA256 及来源理由登记为 `category-cover`；运行素材合计限定 1 MiB，由 WebUI 构建检查按文件实际大小校验。只允许这一目录的 WebP，不放宽原始截图或调查附件规则。成品为单一运行素材来源，类别映射位于 `webui/src/category-covers.ts`，来源与处理参数见[成品清单](research/category-cover-assets-20261112.json)。原图／无损母版另行归档，作为唯一编辑输入；运行成品采用 320 × 240（4:3）WebP q50，44 张共 215,088 字节，每次从经哈希核对的母版生成，只新增最后一次有损编码，不将无损母版内嵌进 EXE。流程与来源包见[母版归档与受控导出](research/category-cover-sources-20261112.md#母版归档与受控导出)。替换素材时同步来源清单、精确产物登记并重新构建 WebUI；原始截图与高清母版继续留在忽略目录或版本化附件。

| 内容 | 位置 |
| --- | --- |
| 开发验证、实机报告与关键统计 | `docs/validation/`、`docs/acceptance/` 与 `docs/evidence/<batch>/`；历史设计和调查归入 `docs/history/` |
| 绘图输入和真实矢量 SVG | 同一证据目录；禁止将图片用 Base64 包装成文本或 SVG |
| 完整脱敏请求、调度轨迹、原图及原始证据清单 | 同仓库 `evidence-*` Release 的版本化 ZIP 附件 |
| 被测源码身份和对应源码快照 | 附件中的 `_provenance/`；保留实际测量时的提交和文件哈希 |
| 私人日志、原始 ETL/CSV、带凭据输入、运行库及程序 | 本机忽略目录及本地备份；不加入公开证据附件 |

普通构建及单元测试无需下载历史实验附件。复核者可按批次获取完整材料。失败、干扰和中断记录与成功数据一起保留，存储调整不改变实验或实机结论。

## 获取、校验与复算

[索引](evidence/archives.json)保留发布时的地址。在线恢复时，脚本按[仓库 ID](../internal/buildinfo/repository.json)查询当前名称，ID 接口返回 404 或 410 时按登记名称查询并核对 ID。下载使用原发布标签和文件名，随后核对归档大小、SHA256 和成员清单。`--local-dir` 全程离线。

可用 Python 3.10+ 标准库下载和校验归档。

```powershell
python scripts/evidence_archive.py cf-cpu-20261014
python scripts/evidence_archive.py all --verify-only
# 离线使用已下载的同名 ZIP
python scripts/evidence_archive.py all --local-dir D:/evidence-downloads
```

脚本先验证整个包的大小和 SHA256，再验证包内清单的完整覆盖和每个成员的大小、SHA256；拒绝路径越界、重复成员及覆盖不同的本地内容。解压位置为 `artifacts/evidence/<batch>/`，包内保留原仓库相对路径。`--verify-only` 不解压。发布前只能使用 `--local-dir` 验证，不能将此结果表述为公开附件已可访问。

例如原始 CPU 统计与调度轨迹位于 `artifacts/evidence/cf-cpu-20261014/docs/evidence/cf-cpu-20261014/`。原清单位于该目录的 `manifest.json`；历史分析源码在附件的 `experiments/` 下。`_provenance/provenance.json` 记录原提交、树标识、源码快照 ZIP 及逐文件哈希。源码快照仅排除 `docs/evidence/`，完整保留其余跟踪文件；证据本身另由批次归档保存。

绘图需要 Matplotlib。从已校验的完整材料生成当前 CPU 精简绘图输入：

```powershell
python experiments/cf-concurrency/plot_cpu.py artifacts/evidence/cf-cpu-20261014/docs/evidence/cf-cpu-20261014 --prepare
# 与 Git 中 plot-data.json 做 JSON 内容比对后，可直接绘制 Git 中的输入
python experiments/cf-concurrency/plot_cpu.py docs/evidence/cf-cpu-20261014
python experiments/cf-concurrency/report_followup.py --chart-only
```

多 IP 与高并发图可由 `analyze_sweep.chart(summary, destination)` 使用 Git 中的 `summary.json` 重绘。SVG 使用固定 hashsalt 且不写当前日期，同一绘图库版本与输入下可检查重复生成结果；图片字节以指定 Matplotlib 版本及相同输入为准。

## 清单与发布

Git 内文件按 LF Git blob 字节校验；附件成员按实际存档字节校验。每个批次的 schema v2 清单分别列出 `files` 和 `archivedFiles`，并引用固定附件名、URL、大小和 SHA256。原 schema 清单不覆盖丢弃，原样存入附件。分析脚本的历史版本与当前维护版本可能不同；原清单的工具哈希对应附件内恢复的历史源码。

Release 使用 `evidence-YYYYMMDD-<topic>-vN` 标签，明确标注开发证据、设为 pre-release 且不设为 Latest。标签必须指向整理后的干净提交。先在 draft 中上传所有附件，发布后从公开 URL 回下载并核对哈希，再将索引状态记为 `published-verified`。若仓库启用了 immutable releases，应在发布前备齐附件。更正使用新版本，不覆盖原附件。Actions artifacts、聊天附件和临时目录不能作为唯一持久存档。

## Git 历史和防回归

仓库文件整理不要求改写 Git 历史。若另行获准整理尚未推送的提交，已发布历史仍保持不变，并在仓库外保留原始 Git bundle。被测 EXE 的提交 SHA 和文件哈希是历史事实，不能机械替换成整理后的提交。2026-10-14 曾进行的历史整理及源代码子树相等校验见[提交映射](evidence/history-rewrite-20261014.json)；存档中的源码快照保证原身份仍可追溯。

运行检查：

```powershell
node scripts/check-repository-artifacts.mjs
node scripts/check-repository-artifacts.mjs --base origin/main --head HEAD
```

检查最终树以及指定基线后的每个提交，包括中途加入又删除的文件。默认基线固定为首次整理前的远端提交；push/PR 的独立轻量工作流持续运行，无需触发产品打包流程。

新增二进制默认拒绝；固定样本必须匹配登记路径与 SHA256。超过 256 KiB 提醒，超过 1 MiB 必须登记精确例外。例外文件为 `scripts/repository-artifacts-policy.json`，需说明用途；大文本例外须同时匹配路径、字节数与 SHA256，说明不得为空。已发布研究输入和完整许可声明已登记。新增或修改例外需审查，不用修改后缀、Base64 或压缩规避检查。`.gitignore` 只减少误加文件，不能代替历史检查。

Web UI 的 `app.js` 是离线构建所需的生成产物。`pnpm --dir webui build` 对超过登记阈值且未登记的产物输出待审查例外：字节数与 SHA256 以 LF Git blob 字节为准，并核对工作区构建清单的版本和 `app.js` 输出哈希。将输出中 `exception` 追加到策略文件、填写用途说明并审查差异；工具不会修改策略，空说明也不会通过检查。已有同哈希例外但类型、字节数或说明不合规则应修正原记录，不要重复追加。

历史检查仍只检查指定提交范围和最终树，不检查未提交的工作区。漏登的历史 `app.js` 会在错误中提供该产物出现的变更提交及最终树所在提交的清单核对结果；清单不存在、JSON 无法解析、`schemaVersion` 不是 1，或 `outputs` 中的 `app.js` SHA256 缺失、无效或不一致时，不生成可登记的候选，需人工追查。此核对不检查 `inputs` 或其他输出字段，哈希相符只证明该条记录与产物一致；字节数取实际 Git blob。当前源码和全部输出的重建一致性另用 `pnpm --dir webui check` 验证，例外仍须审查。保留历史版本的登记，历史改写后重新检查整个范围，不能只更新最终产物的哈希。

历史扫描按 Git blob 的实际字节数分批读取，避免生成产物随提交积累而耗尽单次输出缓冲；单个大文件仍完整分类，历史中随后删除或替换的文件仍须检查。

`data/media-seed/media-seed.json` 是离线启动所需的产品资源快照，按精确字节数和 SHA256 登记。只包含 MD5、可选大小、歌曲映射及脱敏来源摘要；生成与版本规则见[快照说明](../data/media-seed/README.md)。用户数据库、URL、统计及偏好不得随快照入库。

产品图标例外仅允许 `internal/branding/logo.ico`、`internal/branding/logo-light.ico` 和 `internal/branding/logo_windows_amd64.syso`，仍拒绝其他图片、证据、压缩包和程序文件。同目录 `logo.svg` 是两种主题共用的矢量源，默认浅色、带独立的深色 media 样式；配色与主题选择规则见 [Fluent UI](fluent-ui-migration.md#页面排版)。安装开发依赖 `sharp@0.35.5` 后运行 `node scripts/generate-logo.mjs`，生成深／浅两套 16–256 像素的九档 ICO 并输出字节数及 SHA256；生成器明确选择 media 样式，不依赖构建机器主题。`--check` 只校验 ICO 重建结果，不写文件。随后运行 `go generate ./internal/branding`，由固定版本 `github.com/akavel/rsrc@v0.10.2` 将 `logo.ico` 与 `app.manifest` 封装为 Windows amd64 资源；清单声明 Common Controls v6 与默认 Per-Monitor V2 DPI 感知（旧系统按声明退回 Per-Monitor），不添加执行代码或提权要求。更新例外记录后审查图案与哈希。正常 Go 构建直接嵌入已登记文件，无需运行生成器。重新生成可能受 SVG 渲染库版本影响，不能只改策略哈希而跳过图案核对。

验证范围按[现行机制](live-acceptance-process.md)判断；文件归类本身不产生新的实机验收要求。

## README 展示素材

`docs/images/` 保存中英文 README 直接引用的产品展示素材。`logo-dark.svg` 从 `internal/branding/logo.svg` 生成，只将已有暗色配色固定启用，品牌图形仍以原文件为准。

三个 PNG（`webui-acceleration.png`、`webui-library.png`、`webui-network.png`）是生产 WebUI 在暗色模式下的浏览器截图，曲库使用默认封面视图，以完整一页 50 首歌填满视口。截图中的歌曲按采集时的内置默认分数降序选取，资料来自公开 Udon 清单 `20261028232411`。重新采集时，脚本读取仓库当前的分数、资源映射和大小。更新内置数据时，需按新榜单前 50 首同步 `webui/test-support/readme-songs.json` 的展示字段及清单版本、摘要，确保摘要与 `data/media-seed/media-seed.json` 的 Udon 来源一致。歌曲封面沿用产品的公开来源 `https://aya.kiva.moe/images/small<ID>.jpg`，首次采集下载到忽略目录 `artifacts/readme-refresh/covers/`，后续复用。路径、速度、进度、请求、收藏与本地保存状态等仍为示例。网络图截取「当前连接」整张卡片，三组列表的 IP 选自内置 CF IP 列表，耗时和速度为示例值。不含私人资料，不作为性能或游戏验收证据。为使仓库首页可直接显示，按精确路径、字节数与 SHA256 登记为 `readme-screenshot` 例外；每张不得超过 256 KiB，不放宽其他图片或实验附件的归档规则。已移除的历史页和设置截图只保留历史版本的精确登记，供 Git 历史检查。

加速页截图采用 1440 × 880 视口，展开默认收起的单层时间轴。正式播放行展示歌曲 ID、房间播放进度和本地可用比例，下方三行展示队列歌曲的预加载情况。

安装 `webui` 依赖并确认前端构建产物为当前版本后，从仓库根目录执行（Node.js 22.18+，本机 Edge，18473 端口未被占用）：

```powershell
./scripts/with-test-temp.ps1 node webui/test-support/readme-screenshots.mts
pnpm --package=sharp-cli@5.2.0 dlx sharp -i artifacts/readme-refresh/webui-library.raw.png -o docs/images/webui-library.png --palette --colors 256 --dither 0 --effort 6 --quality 90
```

脚本复用浏览器夹具，输出 Logo、加速页、当前连接卡片及忽略目录 `artifacts/readme-refresh/` 中的曲库原始截图和采集结果；封面返回 404 时沿用产品内置类别封面，不跳过歌曲。第二条命令用固定版本的临时工具将曲库图编码为 256 色 PNG，控制体积，不修改项目依赖。首次采集需联网下载公开歌曲封面及压缩工具，不启动程序、游戏或修改 hosts。更新后人工检查图像及示例数据，追加新截图的精确例外，保留历史版本登记供提交历史检查。

内嵌代理面板的唯一归档例外为 internal/dashboard/assets/zashboard.zip：固定原版发布包供 EXE 离线服务，必须匹配精确路径、字节数、SHA256，并随发行附许可与固定源码/依赖。此产品资源不允许任意 ZIP、实验结果或私人配置借用例外。版本更新须同时审阅 release.json、声明和对应源码输入。
