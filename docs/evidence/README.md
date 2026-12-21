# 证据目录

存储与复算遵循[证据与大文件约定](../evidence-storage.md)。完整实验附件见[归档索引](archives.json)；各批次清单区分 Git 中的小文件与附件中的完整材料。只有公开下载和哈希回验成功的附件才标为 `published-verified`。

实际开展 VRC 验收时，由 agent 按[实机验收机制](../live-acceptance-process.md)准备简明报告及 `live-YYYYMMDD-NN/` 必要脱敏证据（含 `manifest.json`），在本索引增加入口并更新[台账](../live-acceptance-backlog.md)。同一证据可支持多个场景，不要求逐旧编号重复采集；普通开发检查不套用整轮 LIVE 交付。历史证据保持原样，不补造缺失数据或将历史通过外推到当前构建。下方旧记录中的待验编号按[2026-10-16 分流](../live-acceptance-backlog.md#旧编号去向2026-10-16)解释，不自动恢复为当前游戏要求。

这里保存精简、脱敏后的测试证据，使仓库不依赖旧对话即可理解已验证的结论。索引涵盖原版调查、StepStash 历史构建和 SWD 各阶段的验证。每项列出被测构建与环境，可据此找到对应报告和测量记录。证据文件名和观测内容保留采集时的名称与记录。

Fluent UI 迁移已替代旧引导布局；浏览器验证记录见[UI 验证](../fluent-ui-migration.md#验证与待验收)。游戏报告归入 `docs/acceptance/`，开发报告归入 `docs/validation/`；历史证据清单中的源码路径仍指采样时快照。直接收录报告正文的清单随报告修订更新字节数与 Git blob 内容哈希，移动时同步路径，测量数据、构建身份与结论不变。

## 文件索引

2026-12-22 [旧歌首块迟到时切歌](../acceptance/live-acceptance-20261222-01.md)记录房主从 3690 切到 5220 的实机复测。[时间线](live-20261222-01/timeline.txt) · [清单](live-20261222-01/manifest.json)。

2026-12-20 [设计取舍与消融](../validation/architecture-ablation.md)汇总队列、交接、选路和竞速的日志统计、历史回放、并发模拟、回环 HTTP 和公网测量。[精简数据清单](design-review-20261220/manifest.json) · [复算与提取](../../experiments/design-review/README.md) · [维护记录](../maintenance.md)。本批未新增 VRC 实机场次。

2026-12-21 [全局块调度](../validation/architecture-ablation.md#全局块调度)用[四个受控场景](../../internal/cacheproxy/scheduling_scenarios_test.go)验证单个 Range 的并发与续读、两个读者的块分配、提队和播放中预览。[历史派发统计](design-review-20261220/scheduling.json)保留首次 GET 的启动序列长度分布及满 16 路时的 22 组相对计时。

[公开房里的播放与预览](../validation/architecture-ablation.md#公开房里的播放与预览)按访问统计同步起播、队列变化和预览回调。[分组汇总](design-review-20261220/rooms.json)含仓库首次提交日之前的公开房子集。[8 次访问与网关日志的对照](../../experiments/design-review/README.md#公开房与网关记录的对照)中有两次预览首块能对应到上述 22 组计时。

[双读者覆盖时长](../validation/architecture-ablation.md#用公开房的曲目参数检验分配结果)用 193 组公开房曲目参数、4 种起点和两种登记顺序检验 16 路的分配。[匿名频数与分组结果](design-review-20261220/reader-coverage.json)可用[实际调度器离线复算](../../experiments/design-review/README.md#双读者覆盖时长)。[队列模拟](design-review-20261220/trials.json)在原有 20 个场景中增加按最新队列名次排序的对照。

[双读者交付回放](../validation/architecture-ablation.md#两首歌多久能同时备好)将 [184 组曲目的 MP4 时间戳统计](design-review-20261220/reader-media.json)与 [116 组块首次可读耗时](design-review-20261220/reader-times.json)交叉配对。完整回放保持 GET 有效。另取其中 68 组耗时复算，六种策略都在 GET 首次可能到期前备齐了两首歌的前 20 秒。

2026-12-21 补充[后排块与播放器实际响应](design-review-20261220/queue-delivery.json)、[准备窗口对照](../validation/architecture-ablation.md#500-秒准备窗口)的 [32 组模拟](design-review-20261220/window.json)、[并发首发消融](design-review-20261220/scores.json)和[只保留业务下载的跨日排名](design-review-20261220/history.json)。`138076a8` 已取消直连视频块自动采样。原始传输成绩仍来自当时的混合历史。

[同 IP 并发](../validation/architecture-ablation.md#同一-ip-上并发下载会怎样)补充[同块配对与业务日志汇总](design-review-20261220/ip-concurrency.json)和[取消同 IP 均分假设后的 17 组首发模拟](design-review-20261220/independent.json)，沿用原始观测与扰动种子。

[领先线路退化与重试接手](../validation/route-recovery.md)对照同块公网测量与调试日志，列出可按任务确认的交付和时间唯一匹配的串行链。[分日汇总与相对计时](design-review-20261220/recovery.json) · [八批同步首块的匿名矩阵](design-review-20261220/cold.json)

[1,000 个内置 IPv4 的来源](../research/direct-preset-ipv4.md)说明筛选过程。两批测量、接口结果和入选名单已逐地址核对。[公开附件](design-review-20261220/preset-ipv4.json)仅含筛选汇总、后续业务下载统计及入选名单的 SHA-256 摘要。

2026-12-17 [切歌时提前返回 MP4 响应头的实机对照](../acceptance/live-acceptance-20261217-02.md)记录两次串歌复现、播放器缓存校验和旧歌正文延迟的对照。[时间线](live-20261217-02/timeline.txt)、[解析器](live-20261217-02/resolver.txt)、[构建差异](live-20261217-02/overlay.patch)与[清单](live-20261217-02/manifest.json)

2026-12-17 [切歌后旧歌解析晚到与网关重新接入](../acceptance/live-acceptance-20261217-01.md)核对 4827 与 5220 的解析顺序、实际播放器请求、单次刷新、首次替换 hosts 失败，以及新回环地址上的两首正常播放。[时间线](live-20261217-01/timeline.txt)与[清单](live-20261217-01/manifest.json)

2026-12-12 [非 owner 有声但画面停在歌曲封面](../acceptance/live-acceptance-20261212-01.md)根据日志核对 44 次 AVPro 打开的同步顺序与封面状态，结合部分场次的现场音画反馈，另以 33 次 Unity 提前暂停记录对照。[时间线](live-20261212-01/timeline.txt)与[清单](live-20261212-01/manifest.json)

2026-11-21 [正式播放缺块与房间进度](../acceptance/live-acceptance-20261121-01.md)记录 owner 收到 206 后长时间无正文时的同步进度、卡住后手动刷新，以及非 owner 连续四次收到同一缺块的 504 后自动恢复。[证据清单](live-20261121-01/manifest.json)

2026-11-18 [非 owner 日常播放日志核对](../acceptance/live-acceptance-20261118-01.md)覆盖 9 次播放、13 条同步与 21 次两秒交接。两次片尾同步随后被游戏校正，本场没有入口 504 或 owner 断流样本。[证据清单](live-20261118-01/manifest.json)

2026-11-17 [正常响应头与 owner 手动刷新](../acceptance/live-acceptance-20261117-03.md)及[重复观察／非 owner 三组对照](../acceptance/live-acceptance-20261117-04.md)：[03 清单](live-20261117-03/manifest.json)、[04 清单](live-20261117-04/manifest.json)。保留无 504 仍自动回零、三首 owner 延后刷新成功；非 owner 自动组总卡顿 24 秒，两策略下等 8 秒刷新分别 12／10 秒恢复。另列过早刷新仍落入坏块、缓存绕过、好友操作及旧请求重叠；事实、工程取舍与未来计划分别记录，产品策略未改变。

2026-11-17 [owner 进度模型 A/B 与后半段缺块](../acceptance/live-acceptance-20261117-02.md)：[逐笔记录](live-20261117-02/playback.json)、[构建与清理](live-20261117-02/provenance.json)、[清单](live-20261117-02/manifest.json)。开头配对中 B 的一次提前 504 增加黑屏及回零，起播至结束由 133 秒增至 170 秒；后半段 A、B 均由正式等待超时触发回零，均为 288 秒，B 没有入口主动拒绝。角色独立开关只用于实验；其他错误码未测。

2026-11-17 [文件位置、播放时间与模型余量](../research/issue-51-media-time-map-20261117.md)：[清单](issue-51-media-map-20261117/manifest.json)、[全库汇总](issue-51-media-map-20261117/summary.json)、[独立校验](issue-51-media-map-20261117/independent-check.json)。只读解析 10,197 个视频，10,152 个匹配目录；线性估算存在双向数秒至数十秒偏差。独立解封装确认抽取文件的块时间，同时保留一个文件的同步帧标记差异；正负余量仅离线比较，未改产品参数。

2026-11-17 [可选播放模型实机与入口边界](../acceptance/live-acceptance-20261117-01.md)：[逐笔记录](live-20261117-01/playback.json)、[构建身份](live-20261117-01/provenance.json)、[清单](live-20261117-01/manifest.json)。两首在模型 504 后越过仍不可读块并恢复，两首正常预读按模型放行；临界样本在拒绝边界前约 2.4 秒获准，随后等待来源约 25.4 秒。另保留一笔提前自动加载干扰。2／10 秒交接分段实际生效，但未证明 10 秒的净收益；实验服务已清理。

2026-11-16 [歌曲播放模型候选与 HTTP 特征复核](../research/issue-51-request-admission-proposal.md)：[请求特征](issue-51-playback-model-20261116/request-features.json)、[复算脚本](issue-51-playback-model-20261116/review.mjs)、[清单](issue-51-playback-model-20261116/manifest.json)。离线复核 30 组序列及一笔冷 Seek；解析结束后的短间隔可用于关联，但完整范围请求、是否重叠及解析／播放器组合都不能独自区分新播放与重载。后续可选日志模型完成[历史回放](issue-51-playback-model-20261116/log-model-replay.json)与[隔离引擎检查](issue-51-playback-model-20261116/model-engine-check.json)，验证入口拒绝不新增需求及 2／10 秒交接接入；本条只描述当时非游戏验证，新增实机结果见上条。

2026-11-16 [跨歌曲预读 504 重复观察](../acceptance/live-acceptance-20261116-03.md)：[清单](live-20261116-03/manifest.json)、[四笔记录](live-20261116-03/playback.json)。三首均在正常播放时收到 504，约 22–34 秒后黑屏、约 7 秒后恢复；关闭注入的另一首正常至自然结束。不同歌曲不是严格配对，未测播放器内部缓存；本批服务已清理。

2026-11-16 [一次提前 504 的正式播放观察](../acceptance/live-acceptance-20261116-02.md)：[清单](live-20261116-02/manifest.json)、[八笔记录](live-20261116-02/playback.json)。补齐连续三块、手动刷新与预读观察；该批预读 504 后约 53 秒才报告黑屏，跨歌曲重复结果见上条。本批实验服务已清理。

2026-11-16 [播放器等待、重请求与下载延续观察](../acceptance/live-acceptance-20261116-01.md)：[清单](live-20261116-01/manifest.json)、[真实引擎播放](live-20261116-01/engine-playback.json)、[直接供数](live-20261116-01/direct-playback.json)、[脚本成本](live-20261116-01/scripted-cost.json)。整理两日 issue #51 正式播放实验，分别记录等待头／正文、总速率 1 Mbps、need-by 与读取时钟、单缺块和短故障，以及 owner 回零、非 owner 跟随进度；保留缓存命中、重叠请求、旧进度、提前结束和未测范围。未改产品默认窗口，未发布原始附件。

同批日志的[请求、504 与交接证据复核](../research/issue-51-retry-handoff-followup-20261116.md)：[交接复核](issue-51-followup-20261116/handoff-review.json)、[原始时钟复核](issue-51-followup-20261116/original-clock-review.json)、[清单](issue-51-followup-20261116/manifest.json)。7 笔样本的 8 次约 6 秒空档对应截止 504 与世界错误恢复；另记录预读样本实际默认码率时钟和媒体时长换算的区别。没有新增游戏样本或 2 秒／15 秒交接收益对照。

2026-11-13 [刷新状态对照与加载窗口复现](../acceptance/live-acceptance-20261113-09.md)：[清单](live-20261113-09/manifest.json)、[三段请求与点击证据](live-20261113-09/midbody.json)。刚卡顿与黑屏但已再次起播时点击触发重载，旧请求可重叠；11577 自动重试加载窗口内再次出现点击无回调，不能再仅记偶发。保留前歌重叠、未命中样本和内部条件未归因的边界。

2026-11-13 [正常播放手动刷新对照](../acceptance/live-acceptance-20261113-08.md)：[清单](live-20261113-08/manifest.json)、[按钮、重载与 Range](live-20261113-08/midbody.json)。非 owner 正常播放单击有即时重载回调，Range 回零后前跳，音画与当前进度正常；与加载中点击不同，内部条件未归因。

2026-11-13 [黑屏加载中手动刷新](../acceptance/live-acceptance-20261113-07.md)：[清单](live-20261113-07/manifest.json)、[逐请求与点击时间线](live-20261113-07/midbody.json)。504 后点击只有按钮日志，没有即时重载回调；下一次重试与原自动周期重叠。恢复后追上进度，不归因于按钮单独作用。

2026-11-13 [非 owner 正式播放截止恢复](../acceptance/live-acceptance-20261113-06.md)：[清单](live-20261113-06/manifest.json)、[中途截止与追赶](live-20261113-06/midbody.json)。9760 自动恢复，Range 从 16 MiB 前跳到约 37.5 MB，WD 同步约 126 秒，用户确认追上；与下条 WD owner 重载后重置进度的观察分别记录。

2026-11-13 [正式开播后供数恢复与 WD 进度重置](../acceptance/live-acceptance-20261113-05.md)：[清单](live-20261113-05/manifest.json)、[206 中途截止、Range 与 WD 时钟](live-20261113-05/midbody.json)。8771 缺块截止后非零续读，恢复带宽后完成供数；WD 报错重试后 owner 分支重设时间轴为零。2026-11-15 [复核](../validation/release-functional-diagnosis-20261115.md)未发现 SWD 请求处理缺陷，进度重置按世界播放器行为记录，不作为 SWD 发布阻塞。

2026-11-13 [正式播放与 WD 重试](../acceptance/live-acceptance-20261113-04.md)：[清单](live-20261113-04/manifest.json)、[WD 事件与逐请求 Range](live-20261113-04/formal-retries.json)。2502 正式冷加载中 WD 每约 30 秒重试，WMF 在 SWD 截止后仍从零 Range 重请求；恢复带宽并收到正文后出现非零 Range，正式开播音画正常。尚非已开播中途截止或多人同步样本。

2026-11-13 [GET 主动截止专项](../acceptance/live-acceptance-20261113-03.md)：[清单](live-20261113-03/manifest.json)、[need-by 与 504 时间线](live-20261113-03/deadline.json)。1343 在自身 need-by+30 秒后返回 `504 / expired`，播放器自动再请求；界面没有明确错误提示，解除限速后音画自行恢复。与客户端约 20 秒取消、旧歌曲残留请求分别记录。

2026-11-13 [追加末段拖动验收](../acceptance/live-acceptance-20261113-02.md)：[清单与哈希](live-20261113-02/manifest.json)、[缺块等待与恢复](live-20261113-02/seek.json)。1344 拖动后等待未完成块约 24.250 秒，在仍限速时自行继续且保留后段进度；实际是部分缓存目标，没有 Seek 504。

2026-11-13 [慢网截止恢复验收](../acceptance/live-acceptance-20261113-01.md)：[清单与哈希](live-20261113-01/manifest.json)、[请求与游戏时间线](live-20261113-01/playback.json)。新构建 6254 CF 预览在 GET 截止后自动重请求，解除限速后音画正常，关闭重开正常；准备工具失败、既有 hosts 映射保留及性能边界见报告。

#14 B2 后续定向验证：[热流取消/排空/恢复清单](issue14-directed-20261013/hot/manifest.json)，24 项真实回环检查及通用模型的资源上限和恢复条件，见[报告](../validation/issue-14-directed-validation.md)。仅开发测试，实机结果按游戏批次记录。

同轮[重试/失败反馈清单](issue14-directed-20261013/retry/manifest.json)：19 项受控入口检查、3 包定向回归、初轮反例与沙箱失败；明确本地容量/退役分类仍有接入缺口，不提前决定 B2/C。

收尾复核：[热流会话身份与辅助层修正](issue14-directed-20261013/hot-session/manifest.json)最终 25 项通过，保留实际 WaitGroup panic 和修正后测试；[最终驱动重试复测](issue14-directed-20261013/retry-final/manifest.json)19 项通过。历史轮次未覆盖重写。

| 文件 | 来源与用途 |
| --- | --- |
| [wifi-ip-selection-20261029/manifest.json](wifi-ip-selection-20261029/manifest.json)、[初始窗口清单](upstream-window-20261029/manifest.json) | 329 个 IPv4、固定 1 MiB 块、四路初筛后串行确认和六轮留出：HTTP 优选相对三 DNS 配对中位 3.46–3.86 倍；HTTPS 候选 12/12、DNS 0/18。894 条记录含七次中断，旧观察和多路批次分开；同 IP 协议配对另列。完整脱敏附件及源码快照本地/备份已校验，尚未发布，见[报告](../validation/wifi-ip-selection-20261029.md)与[附件说明](wifi-ip-selection-20261029/README.md) |
| [live-20261029-01/manifest.json](live-20261029-01/manifest.json) | `fc9f4c3e` 加已验证的 UAC 修复，同一 EXE 的 6254 CF 独立冷缓存后台开/关对照：真实 MISS、前后台重叠、两次音画正常，完成 LA-040 剩余场景。保留预定取消及单配对性能边界；hosts 与进程清理已核实，见[报告](../acceptance/live-acceptance-20261029-01.md) |
| [windows-native-20261029/summary.json](windows-native-20261029/summary.json) | 真实 UAC 暴露取消误报，修复后取消/授权、缺权启停、连接提示清除和退出恢复通过；12 项状态/清理断言及两构建指纹，原始私有材料留在本地。开发 ZIP 同包覆盖不代替最终发行，见[本机报告](../validation/windows-native-validation.md#2026-10-29恢复权限原生复测与取消识别修复) |
| [live-20261028-01/manifest.json](live-20261028-01/manifest.json) | `98e39617` 同一干净 EXE 的真实单人及追加多人验收：未缓存慢网 Seek 恢复、2 秒队列接手、离房撤销、API 屏蔽后切歌、中途接入/直连恢复、非 owner 追赶均有用户反馈与关联事件。超时后进度回退保留为倾向播放器重试的观察，不单列 SWD 发布阻塞；未代替 CI 或发行包检查，见[报告](../acceptance/live-acceptance-20261028-01.md) |
| [cf-triad-20261022/manifest.json](cf-triad-20261022/manifest.json) | 协议、候选池与测速预测力统一对照完成两个窗口、4,023 条计划记录：固定/随机各 104 地址池、HTTP/HTTPS 与 Speedtest、冻结选择对独立视频验证；顺序、内容、绑定和指纹复核通过，保留 W1 pilot 偏差、所有失败及未测。单线路、串行研究，未接入产品；本地附件和备份已校验，尚未发布，见[研究报告](../research/issue-21-cf-triad-20261022.md) |
| [cf-selection-observation-20261022/manifest.json](cf-selection-observation-20261022/manifest.json) | 已完成午间复核及晨间/午间会话成本复算：午间 27/27 真实预取成功、27 文件 MD5 复核通过、1,422 个媒体块校验通过；ordinary 的 474 个响应均通过目标主机 TLS 验证，远端为两条 DNS IPv6。两个产品窗中，前置 Monitor 与历史复验的三任务会话总耗时均高于同轮 ordinary。10 项业务优先回归及 22 项分析回归通过；VRC 对照并入下次 LA-040，见[研究结果](../research/issue-21-cf-selection-20261022.md#doc3-会话核算与午间普通路径复核) |
| [cf-family-wifi-20261022/summary.json](cf-family-wifi-20261022/summary.json) | 保留原 DNS 租约的修复、新错误分类和 Wi-Fi 绑定后独立批次；首窗 16 次训练成功，随后因旧租约到期且新合并 TTL 为零停止，0 正式配对、60 次缺测；[停止点证据](cf-family-wifi-20261022/overnight-checks.json)及[报告](../validation/cf-family-wifi-20261022.md)，不与旧方法混算 |
| [vrchaturllogger-20261021/manifest.json](vrchaturllogger-20261021/manifest.json) | #21 v1427 原程序、原 DLL 定向调用与测试机抓包：104 候选通用测速、真实 HTTP 视频六组三轮、80/443 实际转发及 HTTPS 超时对照；保留未提权直连误启动与全部失败，hosts/设置按哈希恢复。仅机制调查，未接入产品，见[报告](../validation/issue-21-vrchaturllogger-20261021.md) |
| [cf-family-paths-20261021/summary.json](cf-family-paths-20261021/summary.json) | 下午、18:46 及用户追加的 22:39 三个四组窗口均因固定候选获取失败停止，缺测 31/18/59 次；[18:46 复核](cf-family-paths-20261021/evening-checks.json)保留一次重试后完成，[22:39 复核](cf-family-paths-20261021/late-evening-checks.json)确认只执行 1 次预热、没有新正式配对。额外 IP 的既有干净配对有收益，完整窗口仍为 0，见[报告](../validation/cf-family-paths-20261021.md) |
| [cf-family-paths-20261021/discovery-summary.json](cf-family-paths-20261021/discovery-summary.json) | 双域名候选失效定位：157 次主动发现及 78 次 HTTP 响应成功；同一视频 DNS 租约过期空档的两次只读空列表与邻近 IPv4/IPv6 TLS 成功；另由夹具复现新短 TTL 提前覆盖旧有效租约。未锁定先前窗口根因，未修改生产逻辑 |
| [cf-block-paths-20261021/summary.json](cf-block-paths-20261021/summary.json) | 当前产品双栈 Monitor 与额外候选的初步两组分块对照；3 资源、12 对正式下载，吞吐中位增益 +26.9%；保留迟滞未选中当轮最快 IPv6 的限制，后续改为独立四组协议，见[报告](../validation/cf-block-paths-20261021.md) |
| [cf-ip-library-20261021/summary.json](cf-ip-library-20261021/summary.json) | cf-speedtester v1.1.2 的回环缺陷复现、18 IP 初筛及独立三轮复测：优选地址相对预检基线约 +26%，保留首次外层限时中断；仅当前网络单资源单连接，见[报告](../validation/cf-ip-library-20261021.md) |
| [live-20261020-01/manifest.json](live-20261020-01/manifest.json) | 手动下一首、自然结束及手动热缓存对照共 9 笔：队首日志首次可读→首 GET 约 0.8 秒，3 秒轮询发现→GET 可为负；保留实际采样边界、播放器缓存条件和原始来源指纹。实验进程已退出，用户选择保留直连，见[报告](../acceptance/live-acceptance-20261020-01.md) |
| [live-20261019-01/manifest.json](live-20261019-01/manifest.json) | #36 独立正文额度与本轮核心实测：正式事件关联供数区间 >768 KiB、≤1 MiB；1 Mbps 截止后真实重试/恢复、零缓存共享/回收、队列滚动与交接、正预算发布及直连恢复。保留预览干扰、冷 Seek 缺口和历史失败；hosts/进程/监听已恢复。完整脱敏附件本地与备份已验证，未发布，见[报告](../acceptance/live-acceptance-20261019-01.md) |
| [live-20261015-02/manifest.json](live-20261015-02/manifest.json) | 新构建日常运行回溯：43 条正式请求/记录一致、37 完成/6 待复查、38 缓存 MD5 正常、37 个队首交接样本；用户整体正常，保留取消、外围游戏错误和退出标记缺口。十项未整项结项；完整逐请求/事件轨迹已归入版本化 ZIP，Git 留摘要和清单，本地/备份及公开下载回验通过，[版本化附件已发布](https://github.com/SW26010/still-wanna-dance/releases/tag/evidence-20261015-live-02-v1)，见[报告](../acceptance/live-acceptance-20261015-02.md) |
| [live-20261015-01/manifest.json](live-20261015-01/manifest.json) | 本轮联合实机已收尾：CF 冷热/队列/续传、两档每连接限速完整播放、存储故障抑制与恢复；保留卡顿/Seek 长等待及错误提示缺口，十项均未整项结项；hosts/权限和进程清理已验证，见[报告](../acceptance/live-acceptance-20261015-01.md) |
| [live-20261014-02/manifest.json](live-20261014-02/manifest.json) | 正式刷新/切节点、预览拖动、同视频双播放器及预览拖动的 1 Mbps/不限速/缓存十二场景；保留旧请求干扰、实际热缓存重分类和反馈缺口。不限速/缓存主要交互正常，限速未恢复；hosts/进程/监听已恢复。[报告](../acceptance/live-acceptance-20261014-02.md)，LA-008/020/037 仍未结 |
| [live-20261014-01/manifest.json](live-20261014-01/manifest.json) | 真实 VRChat GET 限速观测：前四档顺序播放、128 KiB/s 混合探索、256/64 KiB/s 独立正式播放；保留模式不明和切档重连干扰，hosts/进程/监听已恢复。[报告](../acceptance/live-acceptance-20261014-01.md)，LA-008/037 未结项 |
| [cf-cpu-followup-20261014/manifest.json](cf-cpu-followup-20261014/manifest.json) | #20 无 VRC 的等速 CPU 与完整缓存竞争补测：独立本地 TLS 上游、五轮 105 组、零公网流量；含冷/热连接、首读/Seek、内存、取消后关闭、ETW 和 42 组独立 xperf 校核。一次 UAC 的受限助手已退出；见[报告](../validation/issue-20-cf-cpu-followup-20261014.md)。仅实验，默认值未改，LA-037 待验收 |
| [cf-cpu-20261014/manifest.json](cf-cpu-20261014/manifest.json) | #20 单 IP、最高 32 路的 CPU 调度实验：同时启动、每 250 ms 加一路、逐档增加，三轮共 45 组、13,406 个校验通过的请求；包含逐线程/逻辑处理器证据、峰值及独立 xperf 校核，保留流量上限失败和干扰重测历史。见[报告](../validation/issue-20-cf-cpu-20261014.md)；未运行游戏，LA-037 待验收 |
| [cf-high-concurrency-20261014/manifest.json](cf-high-concurrency-20261014/manifest.json) | #20 固定单 IP、新资源 96 MiB 区间的 8/12/16/24/32 路五轮位置平衡对照；26 组、2,401 请求、2,496 MiB，全部保留，见[报告](../validation/issue-20-cf-high-concurrency-20261014.md)。32 路仍有收益，默认并发值还需结合前台等待和 CPU 开销选择；LA-037 待验收 |
| [cf-multi-ip-20261014/manifest.json](cf-multi-ip-20261014/manifest.json) | #20 三个 DNS IPv4 单独及合用的 4/6/8/12 路同总并发对照；三轮共 54 组、1,446 请求、1,620 MiB，全部保留，见[报告](../validation/issue-20-cf-multi-ip-20261014.md)。仅开发实验，默认设置及 LA-037 待验收状态不变 |
| [cf-concurrency-20261014/manifest.json](cf-concurrency-20261014/manifest.json) | #20 固定 CF 资源/直连地址、30 MiB 区间的 1/2/3/4 路及长 Range 对照；保存全部 27 组、607 请求、首轮干扰排除和补测，主分析四个配对。仅上游吞吐开发实验，不改默认、不替代 LA-037，见[报告](../validation/issue-20-cf-concurrency-20261014.md) |
| [issue20-development/development-checks.json](issue20-development/development-checks.json) | #20 最终源码身份、Windows race、构建检查及[同一回环内容的 Range 并发 A/B](issue20-development/benchmark-final.txt)，保留[旧版基线](issue20-development/benchmark-baseline.txt)和[初版等待退化](issue20-development/benchmark-initial-parallel.txt)；边界见[验证记录](../validation/issue-20-validation.md)，真实线路与游戏仍待 LA-037 |
| [issue14-windows-final/manifest.json](issue14-windows-final/manifest.json) | #14 `2ec1b06` 本地 Windows 发行与 race 收尾：全仓 race、五协议 60 秒负载、SQLite 取消泄漏的初轮失败及上游修复回归、实际发行包/完整源码/离线重建；保留修复前证据，仅开发验证，LA-034/035/036、LA-018/012 仍待实机，见[集成记录](../validation/issue-14-b2-integration.md#windows-发行与-race-收尾) |
| [runtime-mihomo-20261013/manifest.json](runtime-mihomo-20261013/manifest.json) | #14 最新要求的完整内嵌 B / 独立进程 C 对照：69 项开发检查、同一 VMess/WS 节点和视频 Range 三轮取样、各 60 秒连续负载、全局状态/故障边界、失败历史及构建身份；无生产切换或实机通过，见[评估与实施设计](../validation/mihomo-runtime-evaluation-20261013.md) |
| [managed-mihomo-20261013/manifest.json](managed-mihomo-20261013/manifest.json) | 完整 Mihomo 独立进程的 31 项开发检查、30 条原生 VMess/WS 加载、前两节点真实 Monitor/播放/视频取样、固定出口与 Windows 进程边界、3 轮性能比较及失败历史；不是生产切换或实机通过，见[报告](../validation/managed-mihomo-validation-20261013.md) |
| [issue14-development/release-validation.json](issue14-development/release-validation.json) | #14 桌面接入后的本地正式构建、实际附件哈希、96 个依赖及完整源码、独立重建和符号证据；仅开发验证，非发布或实机验收，详见[记录](../validation/issue-14-validation.md) |
| [issue14-development/release-validation-final.json](issue14-development/release-validation-final.json) | #14 评审修复后 `acbb673` 的生产 EXE、完整对应源码、全新缓存离线重建及 Portable 隔离验证；最终附件与源码文件哈希复核，仅开发验证，LA-034/035/036 仍待实机，详见[记录](../validation/issue-14-validation.md#最终产品代码的发行链复验) |
| [issue14-development/subscription-import-check.json](issue14-development/subscription-import-check.json) | 用户提供订阅在 `08ae90f` 的导入兼容检查：30 条 VMess/WS 全部超出当前支持范围；未执行节点连接或游戏验证，不包含私人链接或节点参数 |
| [live-acceptance-20261007.json](live-acceptance-20261007.json) | `8b522c5` 联合实机验收：播放、预缓存途中点播/预览、双连接共享下载、故障与桌面生命周期；相对时间及清理前文件校验，结论见[验收报告](../acceptance/live-acceptance-20261007.md) |
| [current-release-live-20260925.json](current-release-live-20260925.json) | 历史构建 `c69e844` portable 联合实机验收：播放、队列、统计、容量淘汰、桌面退出/重启及真实 hosts UAC 操作 |
| [auto-sha-live-20260925.json](auto-sha-live-20260925.json) | 第二次 StepStash 联合测试的阶段性记录：10271 Auto 本地命中、SHA 解析超时与独立 TCP 连接失败 |
| [mvp-acceptance-20260925.json](mvp-acceptance-20260925.json) | StepStash 实网验收：旧库读取、CF/HKG 冷下载、重启、原版回读；不是原版调查阶段数据 |
| [mvp-stream-acceptance-20260925.json](mvp-stream-acceptance-20260925.json) | 冷缓存流式修复后的同矩阵完整实网回归，含实际二进制哈希和首包时间 |
| [mvp-live-20260925.json](mvp-live-20260925.json) | VRChat 联合验收：精简播放/同步事件、服务请求、用户反馈、落盘校验与 hosts 恢复哈希 |
| [hot-http-results.json](hot-http-results.json) | 原版热缓存 HTTP 行为，包括异常 Range |
| [payload-verification.json](payload-verification.json) | 实际响应内容与本地切片的 SHA256 比对 |
| [cold-http-results.json](cold-http-results.json) | 网络修复后的自动完整冷缓存结果 |
| [live-round1-requests.json](live-round1-requests.json) | 第一轮游戏请求，含故障和客户端已有缓存的干扰 |
| [live-round2-requests.json](live-round2-requests.json) | 第二轮实机完整下载及 HKG/Auto 命中 |
| [api-node-behavior.json](api-node-behavior.json) | 原版 API 热/冷缓存对 node 的处理 |
| [candidate-cdn-api.json](candidate-cdn-api.json) | 候选参数试验，界面选项映射另行核对 |
| [sha-endpoint-probe.json](sha-endpoint-probe.json) | SHA IP 入口的独立超时样本 |
| [generated-metadata-1343.json](generated-metadata-1343.json) | 自动冷缓存生成的元数据 |
| [generated-metadata-1344.json](generated-metadata-1344.json) | 实机冷缓存生成的元数据 |
| [cache-integrity.json](cache-integrity.json) | 对实际缓存和原库文件重新计算的大小/哈希 |
| [network-retest-summary.json](network-retest-summary.json) | 从工具输出整理的网络修复前后结果，不是原始抓包 |
| [game-events-round1.txt](game-events-round1.txt) | 第一轮关键游戏事件，带原日志行号 |
| [game-events-round2.txt](game-events-round2.txt) | 第二轮路由/解析/播放/同步事件，带原日志行号 |
| [manifest.json](manifest.json) | 来源文件、脱敏说明和仓库证据文件 SHA256 |

## 脱敏与保留范围

公开资料先按[公开内容边界](../README.md)筛选，再进行脱敏、归档与哈希校验。以下规则适用于已确认需要公开的技术证据。

- Git 内证据只纳入文本记录、脱敏日志摘要、配置差异、文件哈希及由数据绘制的纯矢量 SVG；不携带图片、录像、程序等二进制。完整脱敏材料按存储约定归档并保留可访问链接和校验，不公开完整游戏日志、用户列表、房间实例标识、实际 hosts 文件或备份。
- 移除响应中的 Cloudflare 报告 URL 等非必要遥测字段，保留协议分析需要的响应头。
- 本机绝对路径和用户名以占位符或 `%USERPROFILE%` 替换；公开上游地址、歌曲 ID 和内容校验值保留用于协议复现。
- auth 查询参数替换为 REDACTED。受替换影响的响应路径/Location 无法直接用于重放。
- 原响应体 SHA256 保留为测量值；涉及动态 auth 的响应体本身未携带，不能通过脱敏文本重新计算该哈希。
- 游戏事件只选路由、解析、开始、错误和同步等行，删除颜色标记；不保留用户歌曲队列 JSON。
- 所有计数是观测请求/事件数，不自动等于独立歌曲数或成功播放次数。

## 原始资料位置

在原测试电脑上：

- `<调查工作目录>\investigation`：原版测试脚本、完整原版日志及隔离缓存。
- `<DancingLog目录>\logs\source-vrc-logs`：历史游戏日志；扫描过 68 份，59 份有相关路由记录。
- `%USERPROFILE%\AppData\LocalLow\VRChat\VRChat\output_log_session-070.txt`：实机两轮的游戏日志。

以上路径已使用占位符脱敏；仓库不要求这些目录存在。关键事实已整理为可移植文件；继续调查时才需要访问原资料。

时间已按下述隐私规则转换，不应再按绝对时区时间解释。


## Issue #14 中立增量评估（2026-10-13，开发检查）

[评估报告](../validation/issue-14-incremental-evaluation.md)、[脱敏证据与校验清单](issue14-incremental-20261013/manifest.json)。保留 B2 生命周期、夹具容量失败及对照，不作最终选型；不是 LIVE 实机批次。

## Issue #21：有限候选校准（2026-10-22）

Issue #21 的指定 Wi-Fi 有限候选校准见[研究报告](../research/issue-21-cf-selection-20261022.md)和[清单](cf-selection-20261022/manifest.json)。保留完整首窗、API 523 导致未进入测速的第二窗、失败 smoke、DNS 零 TTL 观察及逐连接绑定核对；与历史两组/四组数据分开解释。

晨间校准、冻结历史预测、实际预取与 trace 修订见[晨间阶段证据清单](cf-selection-continuation-20261022/manifest.json)；该清单中的午间待执行状态保留晨间归档时点的含义。v1 普通直连远端未验证，v2 smoke 只用于诊断，不计入策略性能窗口。

午间独立复核已完成，结果见[午间观测证据清单](cf-selection-observation-20261022/manifest.json)及[报告](../research/issue-21-cf-selection-20261022.md#doc3-会话核算与午间普通路径复核)。晨间与午间各完成 27/27 次实际预取；两个窗口中，两种前置策略的三任务会话总耗时均高于同轮 ordinary。真实播放和后台竞争的体验对照尚未执行，已并入 LA-040。

## Privacy normalization

Personal paths and real media signature parameters are redacted. Exact capture/playback timestamps are replaced by T+seconds relative to the earliest timestamp in each file; clock-only excerpts use a separate per-file clock baseline. Relative times across different files are not directly comparable. Source log filenames use stable session aliases. Calendar dates in document names and development history remain for version tracking. HTTP capture dates are redacted. These historical evidence URLs are not reusable credentials.

Numeric epoch timestamps are relative milliseconds from a separate per-file epoch baseline. Embedded epoch identifiers in local run paths are also normalized. Manifest file hashes describe the sanitized Git blob bytes (LF), not Windows checkout newline conversions.
