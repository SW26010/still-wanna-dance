# 文档导航

公开文档保存使用说明、稳定契约、技术依据和必要的验证结论。开发对话、个人偏好、逐轮操作日志及提交授权记录保留在本地，不纳入仓库或发行附件。

`docs/` 根目录维护现行使用说明、设计和开发约定；按下表选择入口。历史报告记录当时的构建、条件和结果，当前默认值和验收要求以现行文档为准。

[设计取舍](engineering-tradeoffs.md) · [回放与消融](validation/architecture-ablation.md) · [离线复算](../experiments/design-review/README.md) · [维护记录](maintenance.md)

## 使用与现行设计

| 内容 | 入口 |
| --- | --- |
| 使用、兼容范围与排障 | [WebUI 与桌面程序](console.md)、[功能范围](scope.md)、[日志](logging.md)；取舍及验证见[日志调整记录](logging-design.md) |
| 下载架构与运行参数 | [下载需求与资源管理设计](download-resource-design.md)是规则、接口及验证边界的统一依据；[块调度设计](block-scheduler-design.md)解释实现，[运行规则](download-concurrency.md)汇总参数 |
| 下载截止与交接 | [现行交接规则](download-resource-design.md#常规播放交接与同块需求重新接入)、[截止职责与重新准入](download-resource-design.md#单次尝试超时与下载延续截止)；原 N、独立读取等待和统一闭准入交接已落实，验证及历史失败见[开发记录](validation/block-scheduler-validation.md) |
| 视频导入、暂停与恢复 | [固定清单、恢复与源文件清理](video-import.md) |
| 队列与视频保留 | [队列预加载](queue-prefetch.md)、[视频存储预算](cache-retention.md) |
| 歌曲屏蔽与收藏 | [需求准入、队列计时与资源保留规则](download-resource-design.md#8-歌曲屏蔽与收藏)、[偏好表与版本边界](storage.md#歌曲偏好存储) |
| 配置、存储与生命周期 | [配置生命周期](settings-lifecycle.md)、[存储契约](storage.md)、[运行文件生命周期](runtime-lifecycle.md)、[曲库与需求统计](song-catalog-design.md) |
| 数据库 v9 媒体地址与字段整理 | [关系、更新与失败规则](song-catalog-design.md#媒体地址模型)、[地址存储与字段清理](storage.md#媒体地址存储目标)、[v8 静默一次性迁移](storage.md#v8-到-v9-的静默迁移)；[开发验证](validation/storage-v9-20261101.md) |
| 持久化整理目标与迁移 | [职责与边界](persistence-design.md)维护分类原则；[迁移计划](persistence-migration-plan.md)记录实现范围、逐项核对与剩余验证 |
| 网络 | [资源域名规则](resource-domains.md)、[上游通道](upstream-channels.md)、[资源下载的共享 IP 选路](download-upstream-routing.md)、[Mihomo 与 zashboard](mihomo-dashboard.md) |
| WebUI | [WebUI 目标设计](webui-design.md)为页面与交互的 canonical 文档；现有界面见[内容约定](webui-content.md)，组件与验收见 [Fluent UI](fluent-ui-migration.md)、[可访问性](webui-accessibility.md) |
| 开发与分发 | [开发环境](development.md)、[测试维护与 CI 修复](development.md#测试维护与-ci-修复)、[发布前本机 Windows 完整预检](development.md#发布前本机-windows-完整预检)、[核对下载文件与构建来源](verify-download.md)、[Portable 打包](packaging.md)、[对应源码](corresponding-source.md)、[许可资料](licenses/README.md) |

## 验证与历史资料

| 位置 | 用途与边界 |
| --- | --- |
| SteamVR 面板 | [运行规则、构建与验证](../cmd/swd-vr/README.md) · [WebView2 与 OpenVR 原型](research/steamvr-webview2.md) · [连续滚动验证与取舍](validation/steamvr-scroll-20261226.md)对照 WGC 捕获间隔、SteamVR 帧同步、合成镜像、资源开销与 CEF 离屏渲染 |
| 当前直连选路研究重点 | [歌曲清单、播放地址与视频块的直连选路](research/direct-route-selection.md)记录共同决策原则、完整有效结果的计时口径、概率函数与离线对照 |
| 雷神加速器 Windows 版 | [11.3.3.5 各加速模式与网络行为](research/leigod-modes-20261217.md)对照官方用途及实测的虚拟网卡、选路、监听和 hosts 变化 |
| 网易 UU 加速器 Windows 版 | [6.26.0.98 的 VRChat 进程模式与路由模式](research/uu-vrchat-modes-20261217.md)对照 Wintun 与网易 TAP 的选路、hosts、端口、网关启动顺序和退出后的状态 |
| 小黑盒加速器 Windows 版 | [1.1.108.187 的 VRChat 四种模式与模型加载入口](research/heybox-vrchat-modes-20261217.md)对照文件域名选路、IPv6、hosts、网关启动顺序和退出后仍运行的驱动 |
| 迅游加速器 Windows 版 | [9.2.1.28 的 VRChat 自动、进程与路由模式](research/xunyou-vrchat-modes-20261217.md)对照同节点自动与手动选择、Wintun 选路、IPv6、网关启动顺序和退出状态 |
| AK 加速器 Windows 版 | [2.0.3.76 的 VRChat 自动、模式四与模式五](research/ak-vrchat-modes-20261217.md)对照日服和加载异常专用区服的本地转发、Wintun 选路、hosts、网关启停与驱动残留 |
| [验证机制](live-acceptance-process.md)、[VRC 台账](live-acceptance-backlog.md)、[非 VRC 跟进](validation-followups.md) | 当前验证分工和真正剩余的场景；不在其他文档重复维护待验清单 |
| [validation/](validation/) | 开发、浏览器、受控服务与性能验证记录；保留每轮失败、修复和环境限制，阅读现状时回到对应设计 |
| 诊断导出与事务清理 | [事务与导出验证](validation/diagnostic-storage-transactions-20261115.md)记录长读触发提交失败、物理连接遗留事务的复现和修复，以及在线快照隔离与 30 万条真实 ZIP 并发验证 |
| 设置编辑与存储边界 | [模块重构验证](validation/architecture-modules-20261108.md)记录独立设置编辑器、前端控制器及 Store／Server 边界的实现、回归与验证限制 |
| 请求历史读取成本与写入隔离 | [有限近期读取](validation/history-bounded-reads-20261115.md)记录 72 小时／10,000 条、缓存刷新、只保留时间分页及六百万条持续写入验证；[计数与分页验证](validation/request-history-read-cost-20261115.md)保留前序修复；[长读隔离与批次恢复](validation/request-history-write-isolation-20261115.md)记录统一历史 interface、私有索引、复制复用及 600 万条并发／重开验证，附[状态提示与观测同步](validation/request-history-write-isolation-20261115.md#状态提示与观测同步补充)的满队列、取消与导入顺序回归；现行规则见[历史查询范围](webui-design.md#历史查询范围)及[存储契约](storage.md) |
| WebUI 多窗口实时订阅 | [网络订阅修复](validation/network-realtime-20261115.md)保留网络双 SSE 的首次对照；[历史与块订阅修复](validation/webui-realtime-20261115.md)记录六窗口历史／块 SSE 阻塞复现、共用实时 module 和真实 Console／Edge 回归；现行规则见[实时订阅](webui-design.md#实时订阅) |
| 首页块观察成本 | [快照优化验证](validation/block-observation-20261115.md)记录 256／1024／4096 块、共享来源的分配与持锁对照，以及按需详情、快照不可变性、race 和真实双窗口首页验证；现行规则见[按需块观测](block-scheduler-design.md#按需块观测2026-10-20) |
| 批量失败观测成本 | [批量结果验证](validation/batch-results-20261115.md)记录增量进度、摘要状态、完整失败快照和按需分页的复制量及真实 Console／Edge 检查；现行规则见[下载结果边界](download-resource-design.md#5-容量接入准备回补与保留取舍)及[曲库读取](webui-design.md#曲库读取与刷新) |
| 库存维护与决策互斥 | [扫描临界区与增量保留验证](validation/retention-scan-20261112.md)记录扫描锁范围与库存一致性，以及播放消费按资源检查、策略快照失效及性能对照 |
| 临时块读写与内存 | [复用验证](validation/block-read-reuse-20261113.md)记录流读取／合并快照的重复开关复现、当前块句柄与文件引用生命周期、热缓存对照及基线已有的 Range 用例失败。[Windows 临时块对照](research/issue-37-windows-block-cache-20261226.md)记录文件句柄、临时属性与关闭删除的设备写请求和并发读取耗时，以及匿名映射、Go 切片、VirtualAlloc 的工作集与提交量 |
| HEAD 元数据与下载解耦 | [HEAD 验证](validation/head-metadata-20261115.md)记录冷 HEAD 多余回源、容量 503 的复现及元数据路径修复，包含普通／预览响应头和条件请求回归；[瞬态拒绝回退验证](validation/head-transient-refusal-20261213.md)记录 2026-11-15 整包 HEAD 502 的归因与修复（受控复现确认发布重命名窗口机制，与历史失败高度吻合），保留修复前复现 |
| Range 实体条件与测试同步 | [时序验证](validation/range-entity-timing-20261113.md)记录偶发 If-Match 断言的受控复现、冷启动与已建立实体的测试修正，以及整包和 race 通过结果 |
| 视频导入进度保存 | [按项持久化验证](validation/video-import-progress-20261112.md)记录独立状态 SQLite、旧 JSON 迁移、回执和暂停恢复及线性写入检查；现行规则见[视频导入](video-import.md) |
| 曲库封面与图片缓存 | [封面视图验证](validation/song-covers-20261111.md)记录分页加载顺序、四路上限、DNS／代理、缓存落盘及浏览器协作；现行规则见[曲库封面视图](webui-design.md#曲库封面视图)和[存储契约](storage.md) |
| 曲库重复刷新与检测调度 | [开发验证](validation/library-refresh-20261112.md)记录短 DNS 租约导致密集检测、重复观测通知的修复及事务／浏览器回归；现行规则见[上游刷新与交接](upstream-channels.md#刷新与交接)和[曲库读取与刷新](webui-design.md#曲库读取与刷新) |
| 曲库检测的清单解析 | [解析复用验证](validation/catalog-parsing-20261115.md)记录整份清单重复解析与逐首 JSON 转换的基准、结果复用和字段语义回归；现行规则见[清单同步](song-catalog-design.md#清单同步与增改不删) |
| 历史清单补缺 | [补缺验证](validation/catalog-fill-20261115.md)保留旧实现的基准与事务回归。当前歌曲清单已停止写入资源和映射，见[清单同步](song-catalog-design.md#清单同步与增改不删) |
| 曲库查询工作量 | [查询验证](validation/library-query-20261115.md)记录预置 10,471 首的全量构造基线、SQL 候选分页、现有库存复用、新旧结果对照及真实 Console／Edge 回归；保留独立只读目录扫描和动态需求分的计算边界 |
| 曲库空闲后的下载状态 | [下载观察验证](validation/library-idle-download-20261115.md)记录空闲停止观察的复现、统一生命周期版本、短任务与失败恢复、隐藏暂停，以及真实外部 GET 完成后自动更新；现行规则见[曲库读取与刷新](webui-design.md#曲库读取与刷新) |
| RC1 冻结与交付 | [v1.0.0-rc.1 验证](validation/rc1-release-20261105.md)记录本机预检、保留的失败和正式交付状态 |
| RC2 冻结与交付 | [v1.0.0-rc.2 验证](validation/rc2-release-20261108.md)记录业务冻结、测试引用修正及本机和公开交付验证 |
| 故障触发 WebUI | [启动、故障去重与原生兜底验证](validation/fault-webui-20261104.md)；现行规则见[配置生命周期](settings-lifecycle.md) |
| [acceptance/](acceptance/) | 已实际开展的游戏/实网验收报告；新游戏批次使用[报告模板](live-acceptance-report-template.md) |
| [history/](history/) | 原版调查、被替代的设计、阶段审计和旧台账快照；[旧命令行服务手册](history/command-line-service-20261103.md)只适用于移除前版本，文件名中的 `original-` 指原版调查 |
| [research/](research/) | [视频保留收益研究](research/cache-priority.md)、[等权初始表半衰期回测](research/equal-requester-priority-20261026.md)、[媒体元数据研究](research/video-metadata-20261015.md)、[CF 候选收益与搜索成本](research/issue-21-cf-selection-20261022.md)、[HTTP/HTTPS、104 地址与 Speedtest 对照](research/issue-21-cf-triad-20261022.md)、[浏览器 HTTPS 升级与本地 HTTP 服务](research/browser-https-upgrades-20261022.md)及复算数据 |
| 播放器重试与下载交接证据 | [等待与交接实测](acceptance/live-acceptance-20261116-01.md)、[提前 504 与手动刷新](acceptance/live-acceptance-20261116-02.md)、[跨歌曲预读 504 重复观察](acceptance/live-acceptance-20261116-03.md)；[证据复核](research/issue-51-retry-handoff-followup-20261116.md)汇总请求、交接与原始时间线的记录和复算 |
| 正常响应头与刷新观察 | [owner 正常响应头](acceptance/live-acceptance-20261117-03.md)记录无 504 仍回零及手动跳过永久缺块；[重复与非 owner 三组对照](acceptance/live-acceptance-20261117-04.md)区分实测事实、工程推断和未来计划，包含三首 owner 成功样本、过早刷新失败及非 owner 自动／手动恢复比较 |
| 正式播放与请求入口 | [日志模型依据](research/issue-51-request-admission-proposal.md)、[默认播放契约](download-resource-design.md#正式播放需求与-get-入口)与[历史 canary 验证](validation/issue-51-canary.md)；[首轮实机](acceptance/live-acceptance-20261117-01.md)记录受阻恢复、预读放行和临界放行限制；[owner A/B](acceptance/live-acceptance-20261117-02.md)记录提前 504 的回零代价及后半段正式截止对照；[文件位置与模型余量](research/issue-51-media-time-map-20261117.md)分析线性误差和余量代价 |
| 清单内容与使用核对 | [Udon/Kiva/WannaInfo 内容核对](research/catalog-sources-20261029.md)记录固定批次的字段、版本及采样时业务用途，各来源的现行用途见[曲库设计](song-catalog-design.md) |
| 子类别封面来源 | [类别图片与映射核对](research/category-cover-sources-20261112.md)记录 50 类映射、官方来源、原图／母版归档、4:3 受控导出与运行素材体积预算，并保留此前日志、缓存及旧套图调查的边界 |
| 曲库改造决策 | [Udon 曲库与资源映射决策](research/udon-catalog-decision-draft-20261029.md)保存目标、实施边界及验证；现行规则回到[曲库设计](song-catalog-design.md)，预置维护见[资源快照](../data/media-seed/README.md) |
| 上游连接观测 | [三个清单入口的连接与更新排查](validation/kiva-connectivity-20261029.md)汇总各窗口、错误阶段和 Udon HTTPS 后续成功；[10 月 28 日 HTTP 批次](research/upstream-http-20261028.md)保留清单、播放与视频片段的原始结论。均为固定条件下的历史观测，现行协议见[上游通道](upstream-channels.md#业务请求的协议策略) |
| 上游职责与协议实施 | [固定协议验证](validation/fixed-upstream-protocol-20261031.md)、[模块收敛验证](validation/upstream-separation-20261031.md)、[历史 HTTPS 优先验证](validation/upstream-protocol-20261029.md)，现行规则见[上游请求、检测与直连通道](upstream-channels.md) |
| Wi-Fi 上游与 IP 优选 | [初始故障窗口](validation/upstream-window-20261029.md)、[连续观察及多路对照](validation/upstream-wifi-windows-20261029.md)、[329 地址单路优选](validation/wifi-ip-selection-20261029.md)：保留失败、中断和独立六轮验证；同 IP 协议对照单列，未接入产品 |
| [evidence/](evidence/README.md) | 脱敏证据和清单；大附件的下载、校验及保留规则见[证据存储](evidence-storage.md) |

## 仓库文件归属

| 位置 | 内容 |
| --- | --- |
| `cmd/`、`internal/` | 可执行入口、产品实现及同包 Go 测试；固定夹具放包内 `testdata/` |
| `webui/src/`、`webui/e2e/`、`webui/test-support/` | 前端源码、浏览器用例、内存服务器与 Go 联调浏览器驱动 |
| `scripts/` | 构建、发布、检查及维护入口；研究工具按主题放子目录 |
| `patches/` | 已确认问题所需的最小依赖修改、来源和移除条件；经共用构建入口应用，随对应源码交付 |
| `docs/images/` | 中英文 README 展示素材：品牌 Logo 的固定暗色副本与使用示例数据的 WebUI 截图；更新方法见[资源约定](evidence-storage.md#readme-展示素材) |
| `experiments/` | 可复跑的独立实验及工具，不作为普通产品构建的运行依赖 |
| `data/initial-priority/`、`data/media-seed/` | 产品内嵌的初始优先级及版本化资源/映射快照；其余运行数据不入库 |
| `artifacts/`、`test-runs/`、`local/`、`bin/` | 忽略的验证输出、隔离会话、私人材料及构建产物；保留所需证据后再按具体用途清理 |

文档采用小写连字符命名；日期用于固定批次、观测和快照，持续维护的规则不在文件名中加日期。沿用 Go 的下划线及 `_test.go`、浏览器的 `.spec.ts`、Node 的 `.test.mjs` 约定。新增文件放入已有类别，移动时同步相对链接、脚本入口和直接收录它的清单。历史证据中的源码路径与哈希仍指采样时快照，不机械改为当前路径。

许可审计 [issue-30-license-audit.md](issue-30-license-audit.md) 的路径已写入发行清单并参与严格校验，因此保留在原位置，由许可索引引用。

生成的 WebUI、产品图标、研究图表运行副本和许可声明有明确构建或分发用途；以[资源策略](evidence-storage.md#git-历史和防回归)及生成工具为准，不能按同内容或“生成文件”一概删除。
