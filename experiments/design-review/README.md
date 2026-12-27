# 离线复核 SWD 的设计取舍

[阅读结果](../../docs/validation/architecture-ablation.md) · [数据清单](../../docs/evidence/design-review-20261220/manifest.json) · [维护案例](../../docs/maintenance.md)

使用 Git 工作副本。发行源码归档按 `.gitattributes` 排除了实验和证据目录。所有命令在仓库根目录运行，Python 只用标准库，核对环境为 Python 3.12.13、Go 1.27.3、Windows amd64。

```powershell
python -B experiments/design-review/replay.py
```

先核对数据文件的 LF 字节数和 SHA256，再输出清单与播放地址首试、温度与竞速差分、交接分布、同块交付、派发成本和三个窗口的首发回放。最终的 `Historical replay matched.` 表示 3 个窗口 × 5 个策略 × 5 项均值按原来五位小数的精度全部匹配。比较对象来自当时留下的结果文件。程序完成模拟后才读取期望值参与比较。

## 现行行为复核

2026-12-21 在 `138076a8` 上复跑时，93 个原场景、12 个首发追加场景和 8 批同步首块的结果与当时的记录一致。前两组使用固定输入，首块使用历史档案重新评分。此后[修正低速竞速的块尾计时](#并发与资源争用)，沿用原种子复算。历史公网传输未重跑。以下测试直接覆盖现行采样、线路和队列规则。

<details>
<summary>Windows 上的 22 项定向回归</summary>

```powershell
$pattern='^Test(ResourceSamplerDirectManualOnlyAndProxyIdle|ResourceSamplerRotatesSavedAddressesAfterFailure|ManualResourceSampleEndpointUsesSharedWorker|ManualSampleCancellationWhileQueuedAndRunning|RejectedResponseFailsDelivery|MalformedLocationFailsDelivery|TargetedSampleNeverSubstitutesAnotherRoute|SampleRedirectDeadlineAttribution|SampleTimeoutOnSingleKnownIP|ProxySampleIntervalIncludesDownloadsAcrossHosts|DirectSamplingNeedsIdentifiedIPAndAllowsSameRouteRedirect|SampleRedirectRechecksInFlight|SampleFailureSteersPrefetchAndCachedBlockIsStillSampled|ProbeWeightsCombineRelativeSpeeds|SparseProbeHintsPreserveExploration|ProbePlanBorrowsOnlyForUnknownIPs|VideoProbeSpeedsUseLatestFullBlockPerIP|SampleHintsRespectEligibilityAndEvidenceLifetime|BlockQueueOrderAndFiniteHandoff|QueueHeadDepartureKeepsPreparedBlockAndDefersLaterBlock|QueueHeadDepartureRetainsSuccessorSchedule|UnifiedHandoffKeepsRunningWorkWithoutStartingRemainder)$'
node scripts/go-patches.mjs test -tags=no_easytier ./internal/console ./internal/cacheproxy ./internal/blocksched ./internal/upstreamrequest ./internal/upstreamstate -run $pattern -count=1
```

隔离临时目录中两项测试写入条款文件时返回无效句柄，使用 Windows 默认临时目录后同组通过。

</details>

## 能重新执行的决策

[panels.json](../../docs/evidence/design-review-20261220/panels.json) 将 2026-11-20 的 HTTP 测量投影成矩阵。各窗内一列代表同一个匿名候选，每行代表同一块。原输入检查轮内块号一致、每路恰好一次、各路分属不同 IPv4 /24。成功要求 HTTP 206、1 MiB 正文、直连对端与指定地址一致且无错误。清除地址、内容标识、绝对时间和请求细节后，只留下决策所需的量。

- 每格为 `[耗时秒, 废弃字节]`。第二项为 −1 表示完整成功，失败可读到零字节。第一行共同校准，按 `calibrationEnd` 的相对秒数顺序写入历史。后续每行按 `dispatch` 开始，取本轮最早启动与上一轮最晚完成的较晚值。
- 策略看不到当前行的结果，选中后才按该格耗时推进，失败换另一列。各策略共享 1～1,024 号种子和每轮候选乱序，更新各自的历史。去除绝对时间后保留原双精度时钟的 2⁻²² 秒步长。首次直接用相对秒相加，21 路关闭探索的等待为 1.51062 秒，恢复原时钟精度后与历史 1.51063 秒一致。
- [model.py](model.py) 从原试验的 `route_baseline`、`route_trial`、`route_smooth`、`route_trust` 提取这三窗需要的计算。此处串行、无在途负载、无同段邻居、成功记录未过期，基线只需处理退避、近期失败与最后完整耗时。模型保留当时的 1% 探索下限和中性可信度先验。它不承担现行产品选路。
- [expected.json](../../docs/evidence/design-review-20261220/expected.json) 依次给出逾期秒数、总正文 MiB、废弃正文 MiB、尝试数、最终失败比例。只核对此处的两次尝试预算，未恢复长期突变、单次尝试及额外网段背景实验。

[metadata.json](../../docs/evidence/design-review-20261220/metadata.json) 每行是 A、B 两路耗时秒数，空值为清单 30 秒超时。八轮串行交替，轮前结果均已结束且在六分钟窗口内。每轮更新两路观测。幂为 0、1、2 分别代表合格线路等概率、线性或平方权重。只复算首试期望，未模拟第二路错峰竞争。

## 公开房访问

[公开计数](../../docs/evidence/design-review-20261220/rooms.json)来自与[排期回放](../../docs/validation/architecture-ablation.md#500-秒准备窗口)相同的 234 份日志。用本地副本运行[提取程序](rooms/main.go)时，只读取顶层 `output_log_*.txt`，不需要运行游戏。曲号和房间地址仅用于内存匹配。

```powershell
./scripts/with-test-temp.ps1 node scripts/go-patches.mjs run -tags=no_easytier ./experiments/design-review/rooms "<VRC 日志目录>"
```

- **分母**按 WannaDance 成功进房划分，重进另计，离房、切换房间、退出和文件结束都截断观察。`all` 含全部房型。`public` 要求实例地址只有世界、纯数字实例号和地区，排除带群组或访问限制标签的地址，再排除世界标记 `privateInstance = True` 的 2 次访问。`publicWithFlag` 还要求见到 `privateInstance = False`，该标志只在部分访问出现。`publicBeforeFirstCommit` 按进房日早于 2026-09-25（仓库根提交 `aec55cb7`）取样。后两个子集可重叠。
- **计数**中每行依次是总数、涉及的访问数、不同进房日数、不同实例地址数和单次访问最大值。进房日按日志当地日期。地址可能重复使用。234 份文件没有内容完全相同的副本，162 次普通公开房访问的观察时段互不重叠。
- **播放**使用[产品解析器](../../internal/vrclog/playback.go)和[正式播放时间线](../../internal/vrclog/timeline.go)。选歌或同步曲目后取同一正曲号的首次起播，`ownerAlreadyPlaying` 要求该行明确记录跟随正在播放的 owner。重新选歌、正式停止、暂停、错误或主控停止播放会截断当前段。普通停止或结束回调后，如果时间线仍保留同一段正式播放，就继续观察。`ignoredAnonymousStops` 和 `ignoredNamedEnds` 分别统计因此排除的无曲号停止和同曲结束回调。`namedEnds` 只计确有同曲结束且晚于起播的播放段。跟随者校时只认起播之后、正式时间线接受的 `room-sync`，且本地进度至少 1 秒。`forward1/5` 按段内最大目标进度减本地进度是否达到阈值，每段各计一次。
- **异曲预览**在 A 起播后的有效时钟内出现 B 的 `PreviewVideo`，计入 `overlapRequests`。30 秒内、下次预览或房间重新选曲前，B 回调起播且 A 仍是同一段，计入 `overlap`。按 A 的播放段去重得 `roomStartsWithPreview`，分母为 `roomStarts`。之后 A 有同曲结束记录的预览次数为 `overlapWithEnd`。`overlapDelaySeconds[n]` 是匹配间隔为 n 秒的次数，分位数取累计次数首次达到目标比例的秒数。全部预览指令及其匹配数分别为 `preview` 和 `previewStart`。
- **队列**的 `snapshots` 计全部快照。分析变化时同秒保留最后一份，再合并连续相同的曲号序列。只在 `namedEnds` 内统计两种行为。某个队列状态持续至少 10 秒且含至少两首不同的其他曲库歌，计入 `playingAndTwoQueued`。距起播和结束均至少 5 秒，前后队列均不含当前歌曲，另一首歌的名次前移，计入 `advancedWhilePlaying`。各行为每段最多计一次。
- **提队**只匹配前后各出现一次的正曲号。保留歌曲相对次序反转计入 `reorder`，后排升到首位且越过至少一首仍在队中的歌计入 `passToHead`。`quickStarts` 以升到队首为零点，列出原名次、越过的保留歌曲数、出队秒数和起播秒数。要求一直独占队首直到出队，选曲或同步发生在升位当秒或之后，出队至起播间没有重新入队，升位至起播不超过 30 秒。`behindToStart30` 计全部匹配，`thirdToStart30` 和 `passToStart30` 分别限制为原第 3 位及以后、越过保留歌曲。30 秒仅用于关联事件。

### 公开房与网关记录的对照

在本地逐次核对 12 月 1～19 日的公开房访问。以进房至最后一条队列快照或起播记录所在秒为界，核对同一 SWD 会话内的非空队列曲号顺序（同秒或下一秒）和同一服务的正式播放锚点（同曲同秒）。8 次访问各自只有一个同时匹配的服务。前两列在访问内分别按队列序列、曲号与秒数组合去重。后两列是该窗口里的事件数，包含其他读者触发的第 17 路。

| 匹配队列 | 匹配起播 | 完整 Range | 非零起点 | 预览指令 | 16 路升至 17 路 |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 5 | 1 | 1 | 1 | 0 | 0 |
| 8 | 12 | 16 | 10 | 0 | 0 |
| 17 | 21 | 23 | 4 | 2 | 6 |
| 37 | 41 | 45 | 11 | 4 | 0 |
| 38 | 34 | 37 | 8 | 0 | 0 |
| 41 | 23 | 23 | 1 | 0 | 1 |
| 54 | 35 | 35 | 0 | 0 | 0 |
| 56 | 37 | 37 | 2 | 3 | 0 |

完整 Range 采用 [parse_range](queue_delivery.py)，请求和结束均在观察范围内，限 NSPlayer 的完整 206 响应，核对区间、正文和声明长度。[两次满额预览](../../docs/validation/architecture-ablation.md#预览遇到满额预取)所在行有 17 个队列序列和 21 个起播匹配。两次都核对了 VRC 预览指令、同秒同曲加载和随后同曲起播。用同一服务日志中曲号与资源键的一一对应关系，确认首块启动时存在对应 GET，原有 16 块均属于另一首正在预取的队首歌曲。首块与最早释放名额的计时见 [scheduling.json](../../docs/evidence/design-review-20261220/scheduling.json) 的 `at16`。首次向播放器写出正文的时刻以首个 NSPlayer GET 的结束时刻减去 `elapsed`，再加 `first_body_ms` 估算。公开表保留了本地对照结果，原始关联字段不随附。

核对两首歌是否同时占用网络时，按同一服务内的资源键分别跟踪正式歌曲和预览。观察从预览指令开始，到下一条预览、房间选曲或同步换曲为止，最多 30 秒。由 `request_finished` 减去耗时还原 GET 起点，两个 NSPlayer 请求的重叠超过 5 毫秒才计入。块的在途区间从 `started` 到 `finished` 或 `retired`。9 次观察里，3 次有播放器请求重叠，0 次有两首歌的在途块重叠。

## 全局块调度

[分项结果](../../docs/validation/architecture-ablation.md#全局块调度)分别来自当前实现的回环 HTTP、既有配对模拟和历史调试记录。下面四条命令依次检查请求与派发、复算 20 组队列对照、汇总公开计数、用本地原始记录核对计数。只有最后一条需要私有日志。

```powershell
./scripts/with-test-temp.ps1 node scripts/go-patches.mjs test '-tags=no_easytier,swd_experiment' ./internal/cacheproxy -run '^TestScheduling(RangePrefix|TwoReaders|PreviewDuringPlayback|QueuePromotion)$' -v -count=1
./scripts/with-test-temp.ps1 python -B experiments/design-review/trials.py --run '^TestPairedQueue$' --check
python -B experiments/design-review/scheduling.py
python -B experiments/design-review/scheduling.py --logs "<SWD 调试日志目录>"
```

[受控场景](../../internal/cacheproxy/scheduling_scenarios_test.go)在 `3e613100` 的下载实现上验证。清空测试库，关闭持久视频保留。每个上游块的正文独立放行，先检查同批请求的集合，允许 TCP 到达顺序不同。读者位置和共享人数来自调度器快照。单 GET 的 64 个块从偏移 8 MiB 开始，第二次请求与第一次重叠 4 MiB。预览使用曲库的 `ServePreview` 入口和正式播放锚点。提队用 `UpdatePrefetchQueue` 与实际 GET，先登记 C 只用于建立相同的起始状态。

双 GET 先让 16 个队列块占满名额，每个 GET 各读 20 块。等读者都停在各自的第一个缺块、剩余的前台块全部登记后，再放行队列的 16 路。检查不同码率从零开始的 4 + 12、同码率从零开始的 8 + 8，以及同码率时先让 A 实际读完 4 块之后的 6 + 10。每组交换请求进入顺序再测一次，最后放行剩余正文并核对两个完整响应。

[scheduling.py](scheduling.py) 合并 2026-12-01～19 的轮转日志，在同一会话内按时间排序。[scheduling.json](../../docs/evidence/design-review-20261220/scheduling.json) 保存下列计数和相对间隔。

- **首次 GET。** 按服务和资源分组，从 GET 时钟、预加载开始、块启动和 GET 结束四类事件中，选首条为 GET 时钟、请求范围至少相交 16 块的组。遇到下一个同资源的 GET 时钟、预加载开始、GET 结束或记录结束就停止，最多取 16 次启动。核对总大小和标准块长度。`prefixLengths[n]` 是观察到 n 次启动的组数，`orderedNonempty` 要求非空序列从请求起块起逐块递增。零启动组保留在分母内。
- **满额启动。** `aboveOpen` 每行给出当时已开放的普通名额和超过它的启动次数。[调度器](../../internal/blocksched/scheduler.go)先增加在途数，再记录 `started`。核对读者等待标志和同服务的在途块集合。16 路时按块跟踪新任务的首次可读、尾块结束或撤销，以及原来 16 块中最早的执行结束。原任务提前撤销或日志截断时，脚本拒绝推断释放时刻。
- **可读耗时。** `sample` 在执行退出后写出。标准块取其中的 `block_time_ms`，从放行到可读，按整毫秒截断。判断新块提前可读时，在该值上加 1 毫秒仍不晚于原任务首次结束才计入。尾块、撤销及原任务结束按事件相对 `started` 的日志间隔计时。原任务的结束间隔用于判断先后，不能直接换算成节省的等待。[双读者计时回放](../../docs/validation/architecture-ablation.md#两首歌多久能同时备好)采用同一可读耗时字段，分别核对完整矩阵和 GET 截止前的对照。

[真实提队个例](../../docs/validation/architecture-ablation.md#第三首提前播放)单独按队列成员和预加载任务跟踪。用相邻两条 `queue_playback_timing` 核对该曲从第二位到第一位的时刻变化，用同一资源的 `block_schedule`、`prefetch_finished` 和首次 `playback_timing` 核对进度。报告保留相对时间，该个例不参与上述两组计数的复算。

<details>
<summary>2026-12-21 复核记录</summary>

四项实验连续复跑 10 轮通过，20 组队列模拟与归档一致。初版夹具在 C 提前后仍等待 B 的窗外块，并对同批 HTTP 到达顺序作了多余假设。复核版在 C 交付并出队后检查 B 的剩余块，按集合核对同批请求。双读者场景用队列占用初始名额，避免在零保留预算下把手动补齐的持久化失败混入调度结果。

Windows 合并运行竞态检查时，ThreadSanitizer 在第二项遇到地址恢复错误，更换临时目录时另遇夹具和编译器写入权限问题。用同一个 `-race` 测试二进制分别执行单 GET、两种登记顺序、并行预览和两种队列操作，六个独立进程均通过。

补入同码率、已有进度和最新名次组后，四类 HTTP 实验再跑 10 轮通过，93 个场景复算与归档一致。双读者频数表和队列对照通过竞态检查。HTTP 首次分项检查遇到 ThreadSanitizer 地址分配错误（Windows 487），重新编译同一份测试二进制，逐项运行单 GET、三种双读者场景的两种顺序、并行预览和两种队列操作，10 个进程全部通过。

</details>

### 双读者覆盖时长

从[匿名频数表](../../docs/evidence/design-review-20261220/reader-coverage.json)直接运行[调度器对照](rooms/coverage_test.go)，无需私人日志、曲库或网络。

```powershell
./scripts/with-test-temp.ps1 node scripts/go-patches.mjs test '-tags=no_easytier,swd_experiment' ./experiments/design-review/rooms -run '^TestReaderCoverage$' -v -count=1
```

每次[异曲预览起播](#公开房访问)提供一对曲目，重复出现的搭配按出现次数计。时长采用曲库 `end`，大小取关联媒体的 `byte_size`。196 次匹配中有 193 次两边都达到 16 MiB。`pairs` 每行依次给出 A、B 每 MiB 对应的时长和出现次数。时长四舍五入到 0.1 秒，以十分之一秒为单位，134 种组合合计 193 次。

按 [GET 块的时间推算](../../docs/block-scheduler-design.md#用自身数据推导播放与队列期限)，取每组曲目的平均码率构造两条连续读取需求，各登记 16 个新的 1 MiB 块。设 A、B 每块能播放 a、b 秒，A 已备好的时长为 h，B 从零开始。各自第 j 个新块从 0 起算，预计在 `h + j × a` 和 `j × b` 秒时使用。使用 Go 虚拟时钟固定登记时刻，分别让 A、B 先登记一次。先用 16 路后台任务占满普通额度，两边各等待一个缺块，随后同时放行后台，核对调度器新分配的 16 个块都是各自的连续前缀。

设 A 分得 n 个名额，双方共同覆盖的时长为 `min(h + n × a, (16 − n) × b)`。均分取 n = 8。按码率分配取最接近 `16 × b / (a + b)` 的整数，正好居中时向上取整，限制在 1～15。独立枚举全部 15 种分法求最大值，两种登记顺序都必须达到最大值。使用时刻相同时，分配块数可以不同。

`rounded` 是上述公开输入的结果，`original` 使用本地未分组的曲目参数。各行依次为 A 已备好的秒数，均分、按码率、SWD 的平均共同覆盖毫秒数，SWD 严格胜过按码率、均分的次数，以及反转登记顺序后块数分配相同的次数。前两种分法由公式计算，SWD 取实际派发集合。供数速度、解码和播放中断不在这项指标内。

持有本地输入时，以下检查以只读方式打开曲库，核对公开频数表，再按原始参数复算。

```powershell
$env:SWD_COVERAGE_LOGS = (Resolve-Path '<VRC 日志目录>').Path
$env:SWD_COVERAGE_LIBRARY = (Resolve-Path '<曲库 SQLite 文件>').Path
./scripts/with-test-temp.ps1 node scripts/go-patches.mjs test '-tags=no_easytier,swd_experiment' ./experiments/design-review/rooms -run '^TestReaderCoverageSource$' -v -count=1
```

## 后排块与播放器响应

```powershell
python -B experiments/design-review/queue_delivery.py
python -B experiments/design-review/queue_delivery.py --logs "<SWD 调试日志目录>"
```

[queue-delivery.json](../../docs/evidence/design-review-20261220/queue-delivery.json) 只保留计数和相对间隔，第一条命令按分组复算比例。第二条命令另从本地提取 2026-12-01～19 的事件并比对。[队列覆盖结果](../../docs/validation/architecture-ablation.md#后排准备的块后来用上了吗)按如下条件筛选。

1. 在会话内合并轮转文件，按时间排序。以队列监控启停和重置分段。按任务跟踪标识与曲号把 `queue_song_started` 和 `prefetch_started` 连到同一服务内的资源。510 个预加载任务全部可关联。
2. 用 `queue_updated` 保留曲号次序，仅取曲号在队中唯一且位于第 2 位或之后的任务。按[资源、总大小和块号](../../internal/cacheproxy/download_task_key.go)匹配 `block_schedule started` 和 `sample`。排除阻塞启动、机会性启动、排期窗口非 500 秒、执行中升到队首、退出后重入或预加载已结束的情况。25,253 次可读事件中，16,615 次能配对到后排启动，16,235 次一直在后排。
3. 只保留 1 MiB 标准块，剔除同服务同资源已有 GET 的情况。用 `playback_timing` 到达时间和 `request_finished` 结束时间减耗时共同排除，取消的 GET 也算。剩余 15,806 个块次，按观察段、服务、资源、块号去重为 15,802 个。
4. 从响应反查同一观察段中后续 `NSPlayer/` 的 GET。要求状态 206、完成、返回区间与正文长度一致、媒体总大小相同，且单次响应覆盖整个块。若该块在响应结束前重新调度，不把这次供数归给之前的预取。4 次被排除。命中多个响应也只计一次。`hits` 另计至少一个匹配响应标为整请求缓存命中，`delayMedianMs` 为预取完成至首个匹配请求到达的中位毫秒数。
5. `byAhead` 为启动时 `ready_by` 减启动时刻，按秒分桶，上界包含。按启动位置分为 `second` 和 `later`。`bySession` 为无序会话计数对，依次为合格块次和完整覆盖次数。`awayFromUpdates` 只保留完成时距本段最近队列更新超过 3 秒的记录。该观察没有重新执行其他窗口配置。

## 准备窗口回放

```powershell
python -B experiments/design-review/window.py
```

[window.json](../../docs/evidence/design-review-20261220/window.json) 保存本次提取的计数、分位数和 32 组结果。无参数运行核对配对差并输出[窗口对照](../../docs/validation/architecture-ablation.md#500-秒准备窗口)的比例和流量。持有源数据时可用下列命令重新执行模型并与归档逐项比对。曲库按只读方式打开。日志或媒体映射更新都可能改变结果。

```powershell
python -B experiments/design-review/window.py --logs "<VRC 日志目录>" --database "<SWD 曲库 SQLite 文件>"
```

- **提取。** [window.py](window.py) 读取 234 份日志中的队列快照与同房间开播事件，按文件和房间边界分开，时间精确到秒。曲号连续在队期间按首次出现计时。移出前 2 秒至后 30 秒内有同曲 `Started video` 才匹配。738 次未匹配移出及各段房间日志结束时尚在队的 654 项不归为主动删歌。[queue.json](../../docs/evidence/design-review-20261220/queue.json) 中 `initial` 是 233 份日志的初次汇总，`extended` 由产品解析器对这 234 份日志复算。快照数相同，房间选歌与出队开播按不同事件计数。
- **时间。** 曲长取曲库 `songs.end`，文件大小取当前媒体映射的 `byte_size`。下次匹配出队与本次开播之差偏离曲长超过 15 秒即断段。相邻歌曲间隔按 10 秒排期，未知位置用 210 秒占位，重复曲号占多个位置但共用已下载字节。每秒先满足当前曲，再按队列顺序分配固定吞吐。块起始字节对应的线性媒体时刻落入窗口，即可读取这个 1 MiB 块，尾块按实际大小计。模型使用记录的开播时刻定位当前曲，不模拟引擎建钟过程。
- **配对。** `headOnly` 限制可新增下载的队列位置，不清除移到后排的部分内容。`warm` 表示每段首曲已有缓存。对照组为相同吞吐和初始缓存下的 500 秒滚动窗口。`fullOnlyHere` 和 `fullOnlyDefault` 统计仅一方整曲就绪的交接，`segmentsChanged` 为至少一首结果不同的连续段数。同一交接反复用于多组，不能把这些结果相加作为样本数。
- **计数。** `first` 和 `full` 分母为 5,186 次交接。`longFull` 取其中 544 次至少 270 秒的曲目，`promotedFull` 取 21 次出队前 60 秒内曾在另一首歌之后的交接。`behind` 只看 4,727 首有前后交接的歌曲，逐秒检查已读量能否覆盖播放进度，每首至多一次。分位数取排序后从零起算的 `floor((n−1) × p)` 项，队列深度按秒加权。
- **流量。** `downloadedMiB` 为实际分配的模型总量。`removedMiB` 累加段内没有转为当前曲就退出需求的已读量。`pendingMiB` 单列段末待播内容，排除当前曲和已知即将接手的最后一首。未推断段末离房或其后缓存命中。差额按 MiB 原值相减再换算为 GiB。公开汇总不含原始队列和逐曲轨迹。

## 并发与资源争用

[结果与取舍](../../docs/validation/architecture-ablation.md#并发对照) · [试验判据](protocol.md) · [配对汇总](../../docs/evidence/design-review-20261220/trials.json) · [回环测量](../../docs/evidence/design-review-20261220/loopback.json)

在仓库根目录运行。Go 和 Node 版本见[开发说明](../../docs/development.md#windows-环境)，Python 使用 3.12。构建依赖沿用仓库补丁入口，实验本身不需要游戏、外部上游或用户配置。

```powershell
./scripts/with-test-temp.ps1 python -B experiments/design-review/trials.py --check
./scripts/with-test-temp.ps1 node scripts/go-patches.mjs test '-tags=no_easytier,swd_experiment' ./internal/cacheproxy -run '^Test(InitialOccupancyControls|LinkAllocation|RouteLoopback|PromotionLoopback)$' -count=1 -v
python -B -m unittest discover -s experiments/design-review
```

[trials.py](trials.py) 按场景和种子配对。每个场景记录各组均值，`*_delta` 依次为替代组减现行的平均差、近似 95% 区间下界和上界。区间按整场差值的样本标准差除以场数平方根，再乘 1.96。相关场景复用随机输入，区间只在场景内解释。两组都未观察到失败时的零差值不能排除低频失败。指定 `--run TestPairedQueue` 等名称可只检查一项。固定输入对照可逐项核对。回环 HTTP 的实际时长受机器负载影响，单独保留两轮观测，不要求数值复现。

- [首发](../../internal/cacheproxy/concurrent_ablation_test.go)使用真实候选过滤、首发抽签、在途预留和失败记录，虚拟时钟按下一次传输结束推进。每场 32 块，分四批同时派发八块，`sixteen` 分两批，上一批全部结束才启动下一批。余量交替取零秒和两秒，首败最多换一路。每块逾期评分封顶 30 秒，两次均未交付计满。模拟未实现生产环境的[单次尝试时限](../../docs/download-upstream-routing.md#单次尝试时限)，传输超过 30 秒仍会继续占用线路，直到模型给出成功或失败结果。八路输入沿用下节生成器。千路输入用 1,020 个对数正态基准耗时，取本地完整块快照的约 3.65 秒中位数、对数标准差 0.43，截断至 0.15～15 秒，再独立扰动 ±25%。`stale` 在校准后打乱基准排名。原始压力测试中，9 个场景将每个请求的速率上限除以该 IP 的在途数，3 个带 `independent` 的场景跳过这一步。另见[全部取消同 IP 限速的对照](#并发时拆开首发评分)。总下行 4 MiB/s，`tight` 为 1 MiB/s。种子从 3001 开始。报告毫秒、每块废弃 KiB、同 IP 首发重叠率、重试率和失败率（百分数）。`shock` 是第 9～16 个请求平均逾期，`complete_p50_p95` 是成功交付耗时的合并分位数。
- [探测](../../internal/upstreamstate/probe_ablation_test.go)每场 1,020 个未知 IP，直接运行清单探测计划和并发执行器。上限 16 次尝试、四路并发、目标三次有效。为每个 IP 抽取均匀排名 r，有效条件为 r 小于 0.65，稀缺组小于 0.08。有效耗时 0.25 + 2.5r 秒，失败耗时 1 + 10r 秒，按产品超时截断。视频速度提示按同一、独立或反向排名生成，稀疏组只保留约 5%。各组使用相同的指数抽签。种子从 2001 开始。`wait` 为首个有效结果耗时，无有效结果取整段观察窗。`drain` 为最后一个在途探测结束时间。`fail`、`short` 分别为没有一次有效、未满三次有效的场次百分比。
- [连续读取](measure/race_ablation_test.go)使用 10 毫秒步长，块大小 1 MiB，旧路在阻塞时已完成 5%～85%。旧路和普通连接的速率上限各为 0.5～1.1 MiB/s，备选为 0.7～1.3 MiB/s，启动耗时 80～320 毫秒。所有连接按最大最小公平原则分配共享下行。`normal` 不降速，`stall` 让旧路停住，`trickle` 将旧路速率上限降至正常值的 8%，`shared` 将共享下行降至 18%，后三种扰动持续 1.6～5.59 秒。两路独立有 5% 概率在部分正文后失败。后面四个块先开两个，完成后补位，播放器每读完一块消耗 0.6～1.39 秒才请求下一块。每场最多两次紧急尝试，未交付按 60 秒计。
  - **低速竞速修正。** 旧版先截断到块尾再乘 8%，临近完成时每步只传剩余量的 8%。现先按降速后的速率算出 10 毫秒内的可传量，再用剩余字节数封顶。用原种子复算后，10 个 `trickle` 场景已更新，其余 83 个场景的汇总不变。种子 4058 在 100 Mbps、另有 8 块并发时，单路首块用时从 3,790 毫秒修正为 1,980 毫秒。
  - 场景名依次为共享下行、其他活动块数和扰动。原组 `1`、`4` 的单位是 MiB/s，补充组 `50Mbps`、`100Mbps`、`200Mbps` 按十进制 Mbps 除以 8.388608 换算为 MiB/s。其他块包括已经在途的两块后续读取。各场景复用种子 4001～4064。
  - `first`、`follow`、`overlap` 为当前等待、后续等待、双路重叠毫秒。`extra` 是旧路仍在时启动备选的场次比例，`limited` 是首块交付前至少一个步长内所有连接的总需求超过共享下行上限的场次比例，均为百分数。
- [调度](measure/queue_ablation_test.go)在 Go 虚拟时钟内调用产品调度器。房间事件和链路由夹具生成。四首候选，每首 12 个 1 MiB 块，读完一个块再播放一秒。首次出队前准备 1.5 秒，出队至 GET 相隔半秒，运行中的块保留两秒，十秒后按播放锚点更新队列。每 50 毫秒分配带宽，单块速率为 0.55～1.4 MiB/s。播放三首后离房，跳过、删除和未播放的预取正文计入本场未消费量。种子从 5001 开始。
  - 原场景普通并发上限为 4，后缀 `-limit16` 使用默认上限 16。`current/head` 按实际期限排序并逐步扩容，`paced/paced-head` 按三级排序并逐步扩容，`fixed/simple` 按三级排序并固定额度。每对前者预取全队，后者只预取队首。各组使用同一读者优先例外。`paced-head` 和 16 路场景为首轮后的补测。
  - 第七组 `ranked` 逐步扩容、预取全队，和 `current` 仅排序键不同。用已经入窗的时刻编码名次，当前播放为 0，其余按最新队列从 1 开始。队列变化时更新名次，相同名次按登记顺序。`wait_equal` 为同种子两组全场阻塞时长完全相同的次数，按每个场景的 64 次计算。
  - `first` 为每首首块平均等待，`handoff` 为首块在途接手次数。`used/unused/prefetch/bytes` 为全场 MiB，`repeat` 为中断后重复读取的 KiB，`waste` 为每首平均未消费 KiB。
- [实际回环](../../internal/cacheproxy/loopback_ablation_test.go)使用本机 HTTP 服务器，每批八个请求全部到达后再放行。第 i 条逻辑路径服务时间为 50 + 18i 毫秒，i 从 0 到 7。各批重建观测，随机交换组别执行次序。另用真实缓存代理接入等待中的预取，改变备选可用时刻，检查一次交付、两次请求和旧路退出。没有对用户的 SWD 实例发请求。

[重叠统计](../../docs/evidence/design-review-20261220/overlap.json)可用 `python -B experiments/design-review/overlap.py <日志目录>` 重新提取。仅取带 IP 和会话的 download 尝试，以结束时刻减记录耗时还原起点。跨轮转文件按会话与主机归组，同 IP 按相邻、互不复用进行匹配，先匹配再判断交付状态。已知日志可能缺行，部分取消不会产生活动记录。数组 `concurrent` 和 `candidates` 依次为样本数、中位数、P90、P95、P99。失败数按空闲、繁忙排列，耗时差为繁忙减空闲。

### 同一 IP 的并发测量

```powershell
python -B experiments/design-review/ip_concurrency.py
```

- [分组汇总](../../docs/evidence/design-review-20261220/ip-concurrency.json)中，`ranges` 来自三批已完成的固定路径实测。沿用[四轮 1～4 路](../../docs/validation/issue-20-cf-concurrency-20261014.md)、[三轮单 IP 与三 IP](../../docs/validation/issue-20-cf-multi-ip-20261014.md)、[五轮 8～32 路](../../docs/validation/issue-20-cf-high-concurrency-20261014.md)各自的有效轮次。脚本核对原汇总的吞吐、峰值并发、远端 IP、206、内容长度和逐块哈希。各档均按轮和偏移匹配。`vsOne` 和 `vsEight` 分别以 1 路和 8 路为分母。`singleVsThree` 以三 IP 组为分母，按该请求的实际目标 IP 选同轮、同总并发的单 IP 请求为分子。
- `median` 和 `byRound` 为各档全部配对与每轮配对的耗时比中位数，依次为整块和扣除首字节等待后的计时。`elapsedMS` 先列分子组、再列分母组，分别列出整块毫秒中位数和按序号向上取整的 P95。`bothReused` 和 `reusedMedian` 限双方均复用连接。`active` 与 `reading` 依次比较请求全程、首字节至完成两个区间的同 IP 并发数。逐请求累加同 IP 各区间与本区间的重叠时长，含自身，除以本区间长度，再分别对分子组、分母组取中位数。整批吞吐另用[公开汇总](../../docs/evidence/cf-multi-ip-20261014/summary.json)计算每轮三 IP 合用相对三个单 IP 中位数的增幅。
- `history` 复用重叠统计的业务记录，截至 2026-12-19。先按会话与主机分组，同 IP 只计严格早于当前起点且尚未结束的尝试。完整成功按结束先后更新均值，结束时间等于当前起点的记录暂不纳入。`soloHistory` 只用全程无同 IP 重叠的记录更新。计时误差单位为毫秒，`ratio` 为实测耗时除以未加乘数的均值后取中位数，`closer` 为不乘时误差较小的次数。
- `comparisons` 以毫秒为配对间隔上限。按起点排序，在较早请求发出前冻结两路历史与在途数，向后找第一条两路均有记录且在途数不同的未使用请求。每个间隔独立配对，先配对再看结果。估值相同时取前者。`changed` 只计改判，`scored` 再要求双方完整成功或明确失败，`full` 限双方完整成功。`failures` 和 `trialMs` 依次为纯均值与乘在途数组在 `scored` 中选中失败的次数和首试平均代价，失败计 30 秒，成功最多计 30 秒。
- 无参数时复算整批吞吐增幅，读取配对与日志汇总。原档持有者可追加 `--ranges "<固定 IP 原档目录>"` 或 `--logs "<SWD 日志目录>"`，从原始记录提取后逐项比对。前者读取 `run-01.json`、`run-02.json`、`sweep-01.json`、`high-01.json`。仅保留分组统计。

### 公网观测的离线复算

```powershell
python -B experiments/design-review/field.py
```

[匿名实测](../../docs/evidence/design-review-20261220/field.json)保留批内序号和耗时毫秒。清单和播放地址各取两组八路候选，每组同一列指向同一路径，先做完一项业务再测另一项。使用 SWD 内置直连池、公开清单和播放地址查询，调用 `ReadValidatedCatalog` 和 `ProbePlayback`，四路一波。清单超时为 `null`。两批独立选池，候选乱序使用 PCG(20261220, 23) 和 PCG(20261220, 24)，未保留实际地址。

把目标业务视作未知，另一项业务成功耗时的倒数作为提示。首波四个位置按剩余权重无放回抽取，与独立指数抽签排序同分布。两批中任取四条，都至少有一条在 7.5 秒前成功，早于任何失败释放探测位的时刻。可直接枚举首波，使用最早成功时间。计时按同批原实测固定，无法还原更换同波组合带来的带宽反馈。

视频块实测使用同时指定 `swd_live` 与 `swd_experiment` 标签的[首发入口](../../internal/cacheproxy/field_dispatch_test.go)和[传输夹具](../../internal/cacheproxy/field_transfer_test.go)。普通测试与上述离线复算均不触发这些公网请求。每批重新取得播放地址和八条候选，先同时读取块 0 校准。三组从相同的成功观测独立预留，按校准成功路数并发读取块 1 至 8 或 1 至 7。每组的 `slots` 是所选候选在本批校准数组的零起始序号。按块序号交替分配零秒与两秒余量。每次都经 `SampleBlockOnIP` 校验范围和完整长度，不保存内容，不重试。零值代表未交付，评分块未交付按 30 秒计逾期。每批交换顺序，不用评分块结果更新下一轮首发。公开数据按毫秒取整，统计从这份数据复算。

按余量复算时，每轮从第一个块重新交替分配 0 秒和 2 秒，七块的一轮分别有四个零余量块和三个两秒余量块。分组使用原先派发的余量。事后按组汇总，每块逾期取完整交付耗时减余量与零的较大值，未交付仍计 30 秒。

### 跨日对照

```powershell
python -B experiments/design-review/history.py
```

从[公开汇总](../../docs/evidence/design-review-20261220/history.json)复算每日排名稳定性、日均首试代价和分轮公网计时，无需日志或网络。原始观测未公开。三部分共用部分日期，不能当作三批独立人群。

- `daily` 逐日按主机和 IP 计算完整成功耗时的 EWMA，当天第一笔为初值，之后新记录占一半。只比至少有十条共同线路的相邻自然日。Spearman 系数用交集重排名，前十与第一名则各自在当天全部已观测成功线路中排名。原记录合并 `download` 和 `sample`，另一组 `downloadsOnly` 只保留业务下载。两组均取 2026-12-01 至 19 日，按原字段筛选有 IP、`network_failure=false`、1 MiB 的观测。重算历史排名时排除全部独立采样，原始业务首发、次日代价和公网测量不变。用本地输入重新提取可运行 `python -B experiments/design-review/history.py --logs "<SWD 日志目录>" --month 2026-12 --through 2026-12-19`，追加 `--downloads-only` 查看仅业务组。
- `next` 用[跨日首试回放](../../internal/cacheproxy/field_history_test.go)逐日读同一资源主机的数据。按 UTC+8 的次日零点计算现行首发概率。取前一天有完整成功、次日有完整成功或明确失败的候选，按次日第一条符合条件的结束事件计分。旧日志缺少 `discarded_bytes` 时按当时记录的 `bytes` 计。数组依次为现行、EWMA 加 5% 探索和纯 EWMA。`cost` 是首试逾期毫秒，超时或失败最多按 30 秒计，`failure` 为首试失败概率百分数。各日期对等权。没有在途请求时给均值乘在途系数不会改变排序。按 0.1 毫秒取整再汇总。
- `nextDownloads`、`nextMixed` 取相同的前日有完整业务下载、次日有业务结果的 IP。首组只读业务历史，次组在前日历史加入独立采样。次日计分只看业务记录。两组均重新计算历史概率，保留原组 `next` 作为校验。各自按余量移除绝对差最大的一对，报告其余日期对的平均差。
- `transfers` 来自[两批公网传输](../../internal/cacheproxy/field_transfer_test.go)。当前候选与前一日有完整测量的 IP 取交集。两组每轮重建观测，依序预留后并发读取。第一批读取块 1～8，第二批 9～16。每轮交换零秒与两秒余量，第一批执行顺序为 AB、BA、BA、AB，第二批反向。A 为现行，B 为计入在途的 EWMA。`AgeHours` 按整小时向下取整，`PriorMS` 是选中 IP 上次完整成功的整毫秒数，`Distinct` 统计不同首发 IP。`MS` 每块一组，负数代表失败，绝对值为耗时毫秒，首败最多换一路。每次使用独立的定向 Range 校验，沿用采样的十秒超时。首轮预留用同一份历史，测量结果不写回下一轮。
- 本地历史回放 `TestNextDayFirst` 和真实上游传输 `TestHistoryTransfer` 需要同时指定 `swd_experiment,swd_live` 和本地 `SWD_HISTORY_LOGS` 目录。前者只读本地文件，后者会请求真实上游。日志只提供历史成绩，地址必须来自当日直连候选。正常测试和上述复算不运行公网传输。

`trials.json` 中的 `route/grid-M-S` 用 64 个新种子（7001～7064），按随机顺序将 M% 的校准记录循环移到另一候选，后续记录逐格不变。单连接速率除数为 1 加同 IP 的其他在途数乘 S/100。主对照为 `current` 和 `load`。另列不计在途的 `EWMA` 和计入在途但不强制探索的 `load0`。每格的请求数、重试和 4 MiB/s 总下行与原千路实验一致。[结果表](../../docs/validation/architecture-ablation.md#同一-ip-部分共享带宽)

持有原始日志时，以下命令重算三组跨日首试。测试标签用于读取实验夹具，命令只选离线的 `TestNextDayFirst`。

```powershell
$env:SWD_HISTORY_LOGS = (Resolve-Path '<SWD 日志目录>').Path
./scripts/with-test-temp.ps1 node scripts/go-patches.mjs test '-tags=no_easytier,swd_experiment,swd_live' ./internal/cacheproxy -run '^TestNextDayFirst$' -count=1 -v | python -B experiments/design-review/history.py --check
```

### 从首发到块可读

```powershell
python -B experiments/design-review/recovery.py
```

[回放程序](recovery.py)从 [recovery.json](../../docs/evidence/design-review-20261220/recovery.json) 核对按日计数与尝试次数，截断三个案例并重排 [panels.json](../../docs/evidence/design-review-20261220/panels.json) 的实测格子。[结果与判读](../../docs/validation/route-recovery.md)列出同块同步请求、实际接手和固定顺序回放各自能回答的问题。

- `previous_leaders` 每行依次为 12 月起始日、当日第一名的完整观测数和 EWMA 毫秒、次日完整观测数、次日首次完整毫秒和最终排名。沿用上面的跨日口径。`lowest` 以日志列出的最低损失 IP 为准，`majority` 另要求派发概率至少 0.5。`majority_pairs` 只取同会话同主机同 IP 先前有完整下载、此次也完整且块可读的记录。
- `delays` 是样本数、中位数、P95，单位毫秒，按排序后向上取整的位次取值。`first_seconds` 取最接近的整秒。`prior_ten_cases` 收录前日排前十且本次首败的完整串行链，`prior` 为排名、完整观测数、EWMA 毫秒。`attempts` 每行是相对派发的起止毫秒和结果，−1 为网络失败，0 为未交付且未标网络失败，1 为读完整块。`trial` 来自 24 轮同步对照，耗时依次对应当时的基线、减半距离归一、直接按 Δ/W 三组。
- 初次核对使用截至 2026-12-19 的 SWD 调试日志与原试验的 `leaders-live.jsonl`。持有同一快照时可为上述命令追加 `--logs "<日志目录>" --through 2026-12-19`、`--leaders "<试验文件>"` 分别重新提取并比对。公开数据保留汇总和相对时间示例，不含原日志、请求标识或地址。完整记录的关联需要原始输入。

按会话合并轮转文件，按时间处理。任务由 `block_schedule started` 起算，遇到撤回、完成、同块重新开始或服务与块键不符即停止关联。首发记录给出资源和块号。将同会话、主机和 IP 的 `download` 结束时刻减去持续时间，要求推算起点落在首发前 0.2 毫秒至后 10 毫秒，且正反方向唯一。允许微小负差以容纳墙钟与计时精度。反查排除其他首发和备选竞速。首路完整、无竞速且有可读记录的 13,419 次里，13,347 次在尝试结束后 10 毫秒内看到对应块可读。

串行链只取无竞速、首路明确网络失败、同次执行有可读记录的块。每一跳都要求同主机只有一个后继、反查只有一个未完成前驱，且后继没有其他派发标记。中间遇到零字节且未标失败的结果，只有同块明确记录重试才允许继续。末次必须完整读到 1 MiB，在其后窗口内与该块可读记录双向唯一对应。不同链不能复用一次尝试。2 与 25 毫秒复核同时改变派发、接手和可读窗口的上限。偏移检查将所有首发时刻后移 100 毫秒，只查同线路起点，不用反查条件。

### 同步首块对照

```powershell
python -B experiments/design-review/cold.py
```

[脚本](cold.py)从 [cold.json](../../docs/evidence/design-review-20261220/cold.json) 直接复算[逐块期望与剔除检查](../../docs/validation/route-recovery.md#同块实测中选哪条路)。默认按块等权，另列八批等权结果。逐批剔除时，每次统计其余七批的全部可比块。逐个剔除超时块时，只在 5 个超时块中计算，每次剩 4 块。另从 157 个可比块中去掉一个超时块，重算其余 156 块的均值。去掉的是纯 EWMA 相对现行增加逾期最多的一块。前列均分是看到一次相近快线超时后追加的诊断，10% 沿用已有重试比较的量级，均匀抽签是这里的试验规则。

- 纳入同时保留派发前快照、选中线路索引和同块传输的八批档案。每个槽位是一首歌的首个 1 MiB。相同槽位同 IP 共用一次结果，排除没有指定 IP 的本机代理组。只剩一路时计入 `single`，不作对照。
- [Go 提取程序](../../internal/cacheproxy/cold_replay_test.go)在批次和原定重置点载入初始历史，同轮各槽位独立按空闲状态评分。上一轮各组已完成的每个不同传输合入共同历史，当轮传输在整轮评分后才加入。时间取原记录的派发时刻，保留主机历史与各 IP 的观测，调用生产 `applyRoutePolicy`，比较两三路实测集合和千路池的覆盖。未重现各组单独学习、同轮在途预留和实际网络竞争。
- `blocks` 按数值排序去掉原始顺序。每行依次为纯 EWMA 选择的列号、两种余量的最低损失列号、千路池 EWMA 第一名是否实测、千路池中所有实测线路的合计概率、前列均分的列号集合、同块实测矩阵。列号从 0 开始，仅在该块内有效。每列是 EWMA 毫秒、带符号耗时毫秒、废弃字节、失败后的重试列号、零余量和两秒余量的现行概率、同样两种余量下按一次尝试估价的概率。负耗时代表超时，−1 重试列号表示无需重试。列号和排序按取整前的值确定，概率取百万分数后重新归一。
- 五次超时均已耗尽 30 秒，重试选路时两种余量都已用完。按同块备选的耗时计入一次串行接手，另列不封顶的总耗时、重试概率和废弃正文。离线复算无需原始日志。重新提取概率需要原试验快照与记录。

持有本地档案时，可在仓库根目录复核。复用历史读取代码需要两项构建标签，以下命令只执行离线测试。

```powershell
$env:SWD_COLD_ARCHIVE = (Resolve-Path '<原试验目录>').Path
./scripts/with-test-temp.ps1 node scripts/go-patches.mjs test '-tags=no_easytier,swd_experiment,swd_live' ./internal/cacheproxy -run '^TestArchivedColdChoices$' -count=1 -v | python -B experiments/design-review/cold.py --check
```

### 验证记录

2026-12-20，四个包 `cacheproxy`、`blocksched`、`upstreamstate`、`upstreamrequest` 的普通完整测试通过。首次在隔离环境遇到硬链接、目录联接、线路历史文件替换失败和响应中断，使用普通 Windows 临时目录后完整复跑通过。试验代码通过 Go vet。

首次重复队列对照发现取消、扩容和完成同刻时存在次序差异。夹具现在等取消退出后再撤下一项，先处理到时扩容再按块序号完成传输。跨协程读取的活动标记改为原子量。Windows ThreadSanitizer 早期整组运行曾在地址恢复时中止，普通临时目录下另有一次 C 编译临时文件权限错误。拆分测试进程后，首发、竞速、探测和五个排期场景的竞态检查分别通过。代理回环夹具另有一次在初始化数据库时耗尽下载期限，现将六秒下载计时移至初始化完成后，三个分支分别复核通过。

## 现行首发对照

在完整工作副本运行下列命令。[试验](../../internal/cacheproxy/route_ablation_test.go)只在指定构建标签下参与测试，直接使用包内的候选资格、记录、派发和串行重试代码。使用 Go 虚拟时钟，不建立网络连接。结果见[首发对照表](../../docs/validation/architecture-ablation.md#现行首发近期均值与均匀随机)。

```powershell
./scripts/with-test-temp.ps1 node scripts/go-patches.mjs test '-tags=no_easytier,swd_experiment' ./internal/cacheproxy -run '^TestRouteAblation$' -count=1 -v
```

- 同一份校准观测分别初始化各组。每一块共享候选乱序和首发随机数，只有实际选择的尝试回写历史。EWMA 以首次成功耗时初始化，每次完整成功给新观测一半权重，优先选近期未失败的快线，5% 概率在合格池中均匀探索。第三组只将首发改为均匀随机。三组均沿用重试退避，首败后最多试一个不同候选。
- 真实窗口按上述矩阵的相对时间派发，每窗 256 组抽签。另跑固定选最低预计损失、无探索的纯 EWMA、前列均分和按一次尝试估价。最后一组仅在首发调用 `applyRoutePolicy` 时关闭备选估价，仍按原顺序重试。纯 EWMA 复用零在途时的 `load0`，前列均分沿用相同退避，按各自历史从距最快 10% 以内的候选中抽签。原三组结果保持不变。新试验用 Go 的时钟和抽签，旧版历史复算继续使用原有 Python 模型。两者的绝对差额不能单独归给某次代码改动。
- 模拟用 128 个场次种子，各场景共享底层扰动。八路名义耗时为 0.45 至 2.55 秒，间隔 0.3 秒，每格独立乘以 0.75 至 1.25 的均匀随机数。校准全部成功。每场 32 次派发，相隔 24 秒，零秒和两秒余量交替。每格独立以 3% 概率在 10 秒失败并废弃 256 KiB。成批失效的三行由固定六路失败替代随机故障。
- `late` 是逐块累计两次尝试后超过需用时刻的等待，未交付按 30 秒计。成功交付分位数包含重试耗时。失败比例、重试比例和平均废弃正文均以全部评分块为分母。模拟按场计算配对平均等待差，区间取均值加减 1.96 倍标准误。五个场景共用种子，分别报告，不能合并成 640 个独立场次。
- 2026-12-20 在 `874fd12c` 加试验文件后重复运行两次，八组输出一致。同期定向回归在隔离环境中写回线路历史时出现无效句柄，改用普通 Windows 临时目录后同组 26 个顶层测试全部通过。

初次重建千路池时，测试程序直接读取了缺少观测的线路状态，导致空指针中止。提取程序改用空观测参与评分，保留未知线路，复跑八批并核对脱敏矩阵通过。

### 并发时拆开首发评分

```powershell
./scripts/with-test-temp.ps1 python -B experiments/design-review/trials.py --run '^TestScoreAblation$' --check
./scripts/with-test-temp.ps1 python -B experiments/design-review/trials.py --run '^TestIndependentRoutes$' --check
```

[并发首发消融](../../docs/validation/architecture-ablation.md#并发首发的单项对照)在 `f7b1d88b` 上复用 [12 个场景](../../internal/cacheproxy/concurrent_ablation_test.go)的输入与虚拟时钟。每组只改首发，串行重试仍走生产排序。`single-price` 去掉首发中的备选估价，`minimum` 固定选最低损失，`maximum` 固定选最终概率最高的线路，`load0` 用近期均值乘在途数加一且不强制探索。输出为各组每块平均逾期毫秒，表格取各组减 `current`。这是对原试验的追加分析，单独运行，保留原 `trials.json` 的分组。[scores.json](../../docs/evidence/design-review-20261220/scores.json) 保存 `138076a8` 的复核结果。第一条命令先将 12 个场景的 `current` 和输入数与原始 `trials.json` 逐项核对，再比对其余四组。640 组输入已包含在原先的 6,976 组内。

[无同 IP 限速对照](../../docs/validation/architecture-ablation.md#同一-ip-各请求独立传输)使用同一批种子。九个 `independent/` 场景只保留总下行限制，八个 `uncapped/` 场景再取消总下行限制，此时 `tight` 与 `stable` 重合，只运行后者。分别为 512、448 组配对输入。复核脚本会将三个已有独立传输场景的六个共同策略与 [trials.json](../../docs/evidence/design-review-20261220/trials.json) 和 [scores.json](../../docs/evidence/design-review-20261220/scores.json) 逐项比较。

[九组结果](../../docs/evidence/design-review-20261220/independent.json)中，`plain` 固定选均值最低的线路，`near` 在相差 10% 以内的线路间均分，`load0` 保留乘数。这三组都不强制探索。`EWMA` 与 `load` 分别给 `plain` 与 `load0` 加上相同的 5% 均匀探索。`load0` 的 `*_vs_plain`、`load` 的 `*_vs_ewma` 分别在两种探索设置下只比较有无乘数。`no-active` 在首发评分中把在途数设为零，同时影响交付与探索权重、空闲复核资格，实际请求预留和串行重试照旧。其余三组为现行、去掉备选估价和固定最高概率。

需要检查配对区间、未交付和同 IP 在途时，在仓库根目录执行以下命令。`wait_delta` 和 `fail_delta` 依次为均值差和近似 95% 区间的两个端点，单位分别为毫秒和百分点。`same` 为首发选中已有在途请求的 IP 的百分比。

```powershell
$code = @'
import sys
sys.path.insert(0, 'experiments/design-review')
from trials import collect, summarize
for name, scene in sorted(collect('^TestIndependentRoutes$').items()):
    for arm, metrics in summarize(scene).items():
        if arm != 'n':
            print(name, arm, metrics['same'], metrics.get('wait_delta'), metrics.get('fail_delta'))
'@
./scripts/with-test-temp.ps1 python -B -c $code
```

`f7b1d88b` 下 93 个场景重新汇总与原记录一致。线路历史升级回读在隔离临时目录失败，使用 Windows 系统临时目录重跑同组 21 项定向测试全部通过，包括交付失败、退避、交接、竞速与首发。

## 能重新汇总的观测

以下输入位于 [design-review-20261220](../../docs/evidence/design-review-20261220/)。数值数据不含可重建的原始请求、玩家名单或会话轨迹。

| 文件 | 单位与范围 |
| --- | --- |
| `delivery-us.json` | 每批、每组 24 个完整交付耗时，微秒，按块位置配对。已核对全部为首试成功、每次 1 MiB、无废弃正文。`current` 指当时的旧选择器，`prefix` 表示加入同网段观测。P95 取排序后第 23 个 |
| `dispatch-ns.json` | 每次派发纳秒数，每组 500 次，五组取中位数。1,000 个候选，`false/true` 为旧选择器与试验策略，`cold/mixed` 为冷启动与混合历史。Ryzen 7 9850X3D，单核，排除网络 |
| `temperature.json` | 后续独立实验中 `current` 为该轮自适应版本。`fixed_neutral/fixed_confident/age` 分别改为温度 1、温度 0.25、加在途年龄。`mc_se` 只表示随机抽样误差，`frozen` 为重复突变情景下的恢复请求数 |
| `race.json` | `traces` 为同块轨迹回放，`simulation` 为共享出口模拟。`keep/all/current/silence` 为单路、立即竞速、旧条件评分、无进度再开。模拟的 `u/b` 为读者等待和普通块耗时秒数，`w` 为废弃 MiB，`h` 为竞速比例，`noncompletion` 为未完成比例。[其他变体](../../docs/research/direct-route-race-stability.md) |
| `queue-lifecycle.json` | 历史引擎回放的计数，按轮询相位 0、1、2 秒排列，检查存续来源的时间是否保持。两批样本和本次 VRC 解析可能重合 |
| `gateway.json`、`queue.json` | 仅导出事件计数、时间分桶与累计字节。`to_…s` 为上界包含、`below…` 为上界不包含的互斥桶，空桶省略。重试到启动按整秒记录。`retained_bytes` 可重复计入同一资源，不能推算净节省流量 |

## 用其他输入独立检查

以下两条提取命令只读取指定目录的顶层文件，输出新的汇总到终端。没有这些日志也能运行前面的公开回放。请在本机使用自己的副本，避免公开原始日志。

```powershell
go run ./experiments/design-review/queue "<VRC 日志目录>"
python -B experiments/design-review/gateway.py "<SWD 日志目录>"
```

这里的 Go 程序使用产品解析器识别 `.txt` 中的房间、队列和播放事件，按日志当地时间读取。`gateway.py` 识别 `.log` 和数字轮换文件里的指定文本事件，依赖这一批的字段、默认块大小和时间格式。旧 JSON 日志不进入计数，文件轮换不跨文件配对。跨文件的任务分析另见[后排块与播放器响应](#后排块与播放器响应)和[串行链匹配](#从首发到块可读)。匹配与排除规则见[报告](../../docs/validation/architecture-ablation.md)。

`gateway.json` 的 `get` 按 HTTP 状态码和[请求结果](../../internal/cacheproxy/server.go)分别计数。`aborted` 和 `incomplete` 各自单列。`race_services` 为竞速启动涉及的会话与服务实例组合数。`active_before_race` 取同一文件、同一会话和服务中，启动竞速前最近一条 `block_schedule` 的 `active`，只计时间差在 0 到 1 秒内的记录。键为活动块数，值为竞速启动次数。活动块可处在准备、传输或清理阶段。

```powershell
python -B -m unittest discover -s experiments/design-review
go test ./experiments/design-review/queue -count=1
python -B experiments/design-review/maintenance.py
```

最后一条依赖完整 Git 标签及提交历史。读取五个快照的 Go 文件行数，按第一父链累计首尾标签间每个模块的实现增删和触及次数。选定提交用 `git diff --no-renames --numstat` 与首个父提交比较，统计 Go 实现、Go 测试及 `docs/` 下 Markdown 的改动文件数，零项省略。结果可与 [maintenance.json](../../docs/evidence/design-review-20261220/maintenance.json) 比对。
