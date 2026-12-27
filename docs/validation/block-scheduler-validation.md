# 全局块调度开发记录

本页按实现先后记录调度器的开发检查。各节给出构建、负载和可复现的结果，游戏中的卡顿、恢复与音画反馈见对应实机批次。

**现行规则见[下载需求与资源管理设计](../download-resource-design.md)，实现解释及参数见[设计说明](../block-scheduler-design.md)与[运行规则](../download-concurrency.md)。** 当前采用固定 M，已删除动态 T 和暂停／恢复。下文的 T+M、目标并发反推、两秒追赶、500 ms 采样、无收益回退及竞争暂停均为历史阶段。早期同期限任务的 Owner 轮转已由任务登记顺序取代。剩余游戏场景统一见[台账](../live-acceptance-backlog.md)。

第 38 节修正 GET 的覆盖范围并删除固定读取窗口，替代第 27/37 节中“越过起点的块立即到期”“GET 覆盖全部缺块”“当前块及后面两块独立登记”的历史规则。游戏剩余场景及状态以现行[台账](../live-acceptance-backlog.md)为准。

第 72 节的 `E + 2 秒 / N + 2 秒` 是当时策略，已被文件末尾 2026-11-13 的统一交接取代：原 N 不变、关闭普通启动资格，创建事件选定范围与有效期。更早队首 20 秒／N+5 秒及各次游戏结果保留其历史适用范围。

历史版本曾每 10 秒续签普通下载需求的 30 秒租约，相关测试与性能记录只适用于当时的实现。现行[来源生命周期](../download-resource-design.md#1-实时块需求的整合与动态维护)由主动撤销和业务截止控制。

下文根据 GET 估算队首时刻以及队列准备按 `need-by + 30 秒` 到期的记录属于旧实现。现行队列使用[正式播放时钟和滚动准备窗口](../download-resource-design.md#队列预计使用时间)。

## 1. 独立调度核心

`internal/blocksched` 不解释视频、GET、队列或交接来源。每个内容块共享执行任务，各需求独立保存 `Owner / ReadyBy / LeaseUntil / Blocking`；撤销和有限交接在一次事件中完成。过期或关闭句柄不能被迟到更新复活。完成期限只影响排序，租约才决定存亡。

一个事件循环维护任务堆、租约堆和执行额度；等待 channel 或最近租约定时器。网络和收尾在有界执行 goroutine 中完成，收尾返回前不归还额度。同等阻塞按不透明 Owner 轮转，重复块共享任务。排队任务、需求记录有硬上限。

本提交尚未接入产品路径，不改变产品行为，因此不新增实机项。后续接入与并发控制继续更新 LA-037/038/039，并单列新模型验收范围。

自动验证：`go test ./internal/blocksched` 通过；覆盖独立租约、迟到更新、原子交接、重复任务、阻塞公平、正文/进度收尾前不释放、期限迟到不取消以及关闭排空。确定性时序使用 Go 标准库 `testing/synctest`，无需真实网络或游戏。

## 2. 全局并发控制

核心支持逐路开放、已有额度立即复用、空闲复位、最多两路阻塞应急启动。成本估算使用去重剩余字节和绝对期限，迟到使用 2 秒追赶窗口；活跃下载每 500 ms 合并采样，排队/暂停不计执行时间。增路后吞吐无明显收益时降低目标并冷却 5 秒。阻塞持续竞争时可选择性暂停非阻塞块，保留即将完成的小尾部；收尾完成才释放，恢复有冷却且不反复对同一阻塞重新发起。

本批仍未接入产品，不改变产品行为、不新增实机项。自动测试增加增长间隔、额度复用、空闲无积攒、竞争暂停/恢复、成本估算与无收益回退。参数是保守初值，实际 CPU 峰值、吞吐增益和音画效果须在产品接入后集中验收。

## 3. 产品接入及需求转换

`scheduled_download.go` 负责有限窗口、来源、实际 Read 等待与交接；`scheduled_range.go` 执行分块并复用既有部分文件、通道候选、强 ETag 及最终 MD5 边界。首请求与顺序回退也通过同一个调度器。原视频等级、按视频抢占以及固定 3+1 worker 已删除，文件会话只负责初始化/校验/发布和存储边界。参数及未知媒体时长的启发式决定见[当前并发规则](../download-concurrency.md)。

新需求测试覆盖 GET 与实际等缺块时的 Blocking、多读者独立撤销、有限窗口、Seek、取消不续期、队列重排、固定交接与来源互不覆盖。旧 `demand_test`、`playback_grace_test`、`range_resume_startup_test` 的视频等级/固定 worker 断言由上述模型测试和 blocksched 的租约/公平/调度测试替代；原真实响应校验、正文关闭、部分前缀、失败通道、重定向及文件清理回归继续执行。整会话暂停测试改为明确触发暂停，验证存储契约，不再以“抢视频席位”作为前提；Seek 竞争夹具显式维持读取阻塞后再检查让位，不要求瞬时无条件取消。

接入中发现并修正：取得共享流后提前释放需求；执行上下文遗漏下载总期限导致多通道无法分配超时预算；完成块的工作退出事件与最后需求撤销并发时误判无人需要；暂停收尾的存储错误被取消状态遮蔽。新增/保留对应回归。

已执行：核心普通测试与 5 轮 Windows race；块需求、实际 Range/Seek、暂停恢复、实体变化/错误 Range/损坏正文、弱 ETag、候选失败及重定向、关闭清理定向测试通过。四项接入回归连续 3 轮通过；完整 `go test -race ./internal/cacheproxy -count=1 -timeout=120s` 通过（27.249 s）。全仓检查在后续收尾记录中单列。

未启动游戏、未修改 hosts；LA-040 新增，LA-037/038/039 继续积攒。原始本地检查输出保留在忽略目录 `artifacts/block-scheduler/`，不将其当作实机证据。Windows 沙箱首次运行的默认临时目录重命名、硬链接/junction 权限错误属于测试环境限制；改用隔离临时目录并在正常权限下复查，不以修改产品代码绕过这些限制。

## 4. 资源边界与检查收尾

删除 HTTP 预算中的第二套优先级队列，只保留覆盖 Body.Close 的生命周期守卫。调度核心维护活动集合与需求计数，恢复冷却使用索引堆，成本汇总/排序每 500 ms 执行一次；清理变更来源留下的公平性记录。有限 Seek 窗口到期后回收任务，不在一个长连接内积累所有历史位置。资源窗口从已完成前缀向前推进，不再每次复制完整块表。实际执行复用有界分块缓冲；重试丢弃的样本不用于供数增长，顺序回退修正为全文件成本。

暂停检查点最多 32 个、文件长度合计 512 MiB，按最早暂停顺序淘汰；上限独立于正式缓存预算与活动文件。旧读取器仍通过引用计数持有文件。全仓集成检查发现队列取消测试仍要求换队首立刻取消旧视频，现改为确认来源替换/解析不等待交接、释放竞争后新队列完成；让位由块期限和持续竞争决定。同时修复有限交接可能将远期期限提前的问题：在原期限与当前时间的较晚者上一次延后，租约仍只保留退出后 2/20 秒；尚无字节的请求不误认作接近完成的小尾部，持续期限竞争后可以让位。

新增计数/来源清理、任务/需求容量、顺序成本、重试样本及暂停上限/旧读者保护回归。测试夹具中原 HTTP 优先级断言由块调度测试替代，保留请求取消、正文关闭和恰好一次释放的回归。历史可选 CPU 实验仅适配新的调度入口，本轮未重新运行该实验。

本机 Go 1.27.1、Windows amd64，单次需求更新基准（1 秒采样）如下；这是开发开销测量，不是游戏帧时间或真实吞吐结论：

| 排队块数 | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| 16 | 1047 | 233 | 4 |
| 1024 | 1065 | 233 | 4 |
| 4096 | 1047 | 233 | 4 |

检查范围使用受版本控制的 Go 源码根目录 `./cmd/... ./internal/... ./data/... ./experiments/...`，与干净工作区的全仓包范围对应。当前忽略目录 `artifacts/` 中有历史故障探针、旧源码副本和临时构建文件，直接 `./...` 会误编译它们；保留首次失败输出，随后按受控源码范围重跑。脚本测试需在正常权限的隔离目录创建临时 Git 仓库。

已通过 `go vet -tags=no_easytier`、`CGO_ENABLED=0 go build -tags=no_easytier`（上述全部源码目录），及 `node --test scripts/*.test.mjs` 的 246 项测试。全仓普通测试通过（`final-tests.log`）；全仓 Windows race 通过：17 个测试包、1,266 个测试/子测试通过，16 项按条件跳过，无 race 报告；原始记录为忽略目录内的 `final-race.jsonl`。收尾又清除了空闲期间残留的已排空采样累计量，避免它混入下一次启动的吞吐窗口；核心完整 race 追加 5 轮通过。所有游戏、实网吞吐/CPU 对照及发行打包仍延期；未改 hosts、未启动 VRChat、未 push。

来源规则复核：原讨论最后一段补充了 GET 对交接的属性覆盖、队首/普通队列不同撤销行为及撤销原因。本批基础接入尚未完整表达这三项，下一独立变更在需求管理层补齐，不能仅凭上述测试宣布整个来源策略完成。

## 5. 来源规则复核与最小交接状态

需求管理层现在明确区分 GET、队首、普通队列与补齐，独立保存来源和有效期。先应用 GET 对交接的调度属性覆盖，再汇总 Blocking、最早有限 ReadyBy 和存活上限；核心仍不解释来源。交接即使被覆盖，也按自己的 LeaseUntil 到期；有效队列需求仍独立参与。资源计时器按最近的单份租约到期重新汇总，不把摘要的最晚租约误作所有来源的期限。

撤销原因参与转换：GET 取消/关闭保留 2 秒，队首消失保留 20 秒；普通队列删除直接撤销，队首与普通项互换原地更新；读取推进/Seek、块完成和关闭引擎不生成交接。一次块更新先处理全部来源变化，再原子更新调度摘要，避免 GET 已到达时旧交接仍暂时贡献紧迫性。每块活跃来源与交接合计最多 128 份。

交接运行时不保留原始来源。`handoffContribution` 所属集合本身表示 Source=交接，只保存已算好的需求时间和非阻塞属性；来源及原因在转换日志 `block_demand_handoff` 中记录。交接不产生交接、不按原始来源续期。`block_demand` 记录各活跃来源数量、交接覆盖状态、汇总属性和最近到期时间。

队列来源在连续成员关系内保持标识，重排更新属性；移除后重新加入或重置会生成新标识。开始异步地址解析前捕获该标识，迟到结果不能重新登记成新来源。新增回归覆盖 GET 覆盖但不删除/续长交接、独立队列期限、每份租约独立到期、不同来源/撤销原因、队列升降、迟到解析结果和来源容量上限。

定向 race 曾发现首次响应初始化 `ranges` 与撤销判断之间的并发访问；已通过初始化完成 channel 同步访问，保留首次失败日志 `source-final-focused.log`，修复后来源/交接/队列相关测试连续 20 轮通过（`source-final-focused-2.log`）。最终对全部受控 Go 源码目录运行 `go test -tags=no_easytier -race ... -count=1 -timeout=180s -json`：17 个测试包、1,279 个测试/子测试通过，16 项按条件跳过，无 race 报告（`source-final-race.jsonl`）；最终 `go vet` 和 `CGO_ENABLED=0 go build` 同范围通过。命令范围与本地日志存放规则同上一节；脚本未改，沿用已通过的 246 项脚本测试。

本批更新 LA-040 的来源转换、覆盖、固定到期和迟到结果验证步骤及证据要求。开发实现完成；真实游戏、实网吞吐/CPU 对照及发行打包仍待后续安排，没有将自动回归标记为实机通过。

## 6. 完成审计与职责收尾

重新读取原讨论及最新“交接不保存原始来源”的澄清，按当前代码核对以下要求。前三批核心曾提供 `Demand.Close(handoff)`，产品接入后已通过需求层汇总并原子 Update，未使用该分支；本批删除核心的交接参数及自动清除 Blocking 的策略，只保留通用 Close。交接创建、覆盖及转换日志全部归需求管理层，避免两处重复实现规则。队列重排回归还修正了旧字符串键读取零值的问题，现在明确检查来源存在、普通队列变为队首、ReadyBy 精确提前一个位置间隔。

| 要求 | 当前实现与自动验证依据 |
| --- | --- |
| 调度器不解释视频/来源；事件驱动、局部更新 | `scheduler.go` 的单事件循环、索引堆、Watch 通知和有界执行任务；`control.go` 仅按需设定时器与合并采样；`BenchmarkDemandUpdate` 记录更新成本 |
| 完成期限与存活分离、独立撤销、旧更新不能复活 | `TestIndependentLeasesAndLateUpdates`、`TestDeadlineDoesNotCancelAndCloseDrains`；需求管理层按最近独立租约到期重新汇总 |
| Blocking 只表示真实缺块等待；同块共享、多读者独立 | `stream.go` 的 Read 等待登记/释放；`TestBlockDemandFollowsActualWaitAndIndependentReaders`、`TestSharedExecutionFairBlockingAndReleaseAfterCleanup` |
| 来源过滤、最小交接状态与固定时限 | `block_demands.go`、`scheduled_download.go`；`TestSourceFilteringKeepsIndependentLeases`、`TestSourceAndWithdrawalReasonDetermineHandoff`、`TestQueuePromotionDemotionDoesNotCreateHandoff`、`TestReadProgressAndCompletionDoNotProduceHandoff`、`TestHandoffDefersFutureDeadlineWithoutExtendingValidity` |
| 队列只提供顺序，异步旧结果不能复活来源 | `demand.go`、`song_load.go` 的代次校验；`TestBlockQueueOrderAndFiniteHandoff`、`TestQueueSourceIdentityOnlySurvivesContinuousMembership`；时间估计的不确定性在当前规则中明确说明 |
| 有界渐增、额度复用、供数估算与无收益回退 | `control.go`；`TestRampReuseEmergencyAndNoIdleCredit`、`TestDeadlineCostEstimateAndNoGainRollback`、`TestRetriedBytesDoNotInflateSupply` |
| 竞争暂停、收尾后释放、恢复冷却及内容一致性 | `TestContentionPausesProgressWithoutCancelStorm`、`TestFirstReaderWaitYieldsExistingPrefetch`、`TestSeekYieldsAndResumesPartialBlocksOnTheirExistingChannels`、`TestSessionPauseResumesValidatedRanges`、`TestPreemptionDoesNotTrustFullBlockWithoutEOF`；响应校验与完整 MD5 发布仍由资源层执行 |
| 元数据、候选窗口、缓冲与暂停文件有界 | `TestResponseCostDiscoveryAndMetadataCapacity`、`TestBlockSourceMetadataIsBounded`、`TestPausedCheckpointBoundsPreserveReaderReferences`；32 个资源会话和最多 6 份执行缓冲由 Server 固定上限管理 |

本批删除的是产品未使用的核心接口分支，并加强已有回归，不新增产品运行行为；实机范围继续为 LA-040。用户补充的“队首消失至正式开播时长”另以纯文档提交登记 LA-041，区分队列事件、GET 到达与游戏实际开播，并要求报告轮询/日志时间误差。历史验收项与报告保留，没有因开发完成而结项。

审计核对第五批完整 race 日志，表内对应的 26 个测试入口均有通过记录。接口收尾后追加核心完整 race 20 轮通过（`audit-core-race.log`），缓存完整 race 通过（29.238 s，`audit-cache-race.log`），全部受控源码根目录的 `go vet -tags=no_easytier` 与 `CGO_ENABLED=0 go build -tags=no_easytier` 通过。LA-041 文档检查确认 41 个台账编号均唯一；未为文档变更重复运行产品测试。全部提交仅留本地，游戏、hosts、GitHub 远端均未操作。

## 7. 16 路软上限与 Blocking 立即放行

核心配置改为 `SoftLimit`，产品取 16。非阻塞需求仍遵守开放额度、250 ms 缓升和无收益回退；Blocking 队列头直接启动，不检查软上限、开放额度或恢复冷却。超限执行不增加普通请求的开放额度，实际执行数超过开放额度时普通新请求等待回落，已有请求仍按生命周期收尾。移除旧独立后台上限及“最多两路应急”策略，保留任务/需求元数据容量限制与共享去重。

原 HTTP `requestBudget` 改为 `requestActivity`，只统计每次尝试从发起到 Body.Close 完成的生命周期，不再排队或限制并发，避免 Blocking 被第二层额度阻挡。重试与重定向仍在所属块执行内；失败尝试释放计数、部分恢复与响应校验规则保持。复用池最多保留 16 份缓冲；Blocking 超限执行按需分配额外缓冲，归还时不扩大池。历史可选 CPU 探针的并发参数现表示软上限，不把旧 6/4 的实验结论外推到新规则。

新增确定性回归覆盖 20 个 Blocking 在普通额度占满时同一时刻启动、同块重复读者去重、超限结束不留下额外普通额度、普通任务逐路扩至 16、已暂停任务改为 Blocking 不等冷却。真实本地 HTTP 回归由 20 个不同缺块读取和一个重复读取触发请求，确认 HTTP 活动数突破 16，底层没有硬额度。原公平性测试改为验证同等非阻塞期限；Blocking 不再排队争用固定名额。失败候选恢复测试改在下一通道等响应头时暂停，保留不重访已失败通道的断言；最初适配时发现错误包含暂停原因而非排队取消，修正断言后重跑，没有修改产品错误语义。

LA-040 同步更新超过 16 个缺块的立即启动、普通请求恢复、缓冲与 CPU 峰值证据要求；LA-041 的开播空挡观测继续积攒。未启动游戏、未调整 hosts，真实体验仍待集中验收。

自动验证：核心及缓存完整 race 通过（416 个测试/子测试，8 项条件跳过）；全受控源码目录 `go test -tags=no_easytier -race ./cmd/... ./internal/... ./data/... ./experiments/... -count=1 -timeout=180s -json` 通过，17 个测试包、1,283 个测试/子测试通过、16 项条件跳过，无 race 报告（`soft-limit-all-race.jsonl`）。最终边界及 HTTP/候选恢复定向测试连续 10 轮 race 通过（`soft-limit-final-focused.log`），覆盖最后调整的单 Blocking 场景峰值断言；`go vet` 与 `CGO_ENABLED=0 go build` 对同一全部源码范围通过。日志仍仅留忽略目录，自动检查不替代实机验收。

## 8. 完成事件后的初始化复核

核实当前 HEAD 仍会使用首轮初始化快照判断已完成任务；合法的“快照为 false → 206 初始化并完成首块 → 协调器观察 Done”会被当作顺序 200 已发布。将完成任务回收集中到 reapCompleted，并在 Done 之后重新读取初始化完成 channel，确保余块规划、整文件 MD5 与正式发布继续执行。没有新增执行状态或更改顺序 200 的发布流程。

确定性回归先在保留原判定的提取代码上失败（first_range_only 返回 published=true、initialized=false），修复后通过，并确认余块进入计划；顺序 200 对照仍返回已发布。完成判定与 Range/Stream 定向 race 连续 3 轮通过（review-completion-race.log），覆盖响应拒绝发布及读取错误路径。LA-040 增加快速首块、多块完整发布和整段播放的步骤/证据，真实游戏继续待验收。

## 9. 暂停判断读取即时有效进度

当前实现的 200 ms 竞争事件早于下一次 500 ms 供数采样，旧 remaining 的确会误取消小尾部及等待 EOF 的块。Progress 现在独立统计当前尝试的有效接收量；丢弃正文时清零，累计流量和无效样本标记保持原用途。选择暂停对象及同等紧迫性的剩余量比较读取即时值和实际响应大小，供数采样节奏不变。

回归先复现 small_tail、awaiting_eof、retry_tail 三项失败（review-progress-before.log）；修复后核心全部 race 连续 10 轮通过（review-progress-race.log）。另覆盖大尾部、顺序 200 成本发现、重试等待响应头可让位。LA-040 增补采样间快速接收、延迟 EOF、重试/大尾部对照及证据要求；真实播放尚未验收。

## 10. 队列共同时间基准与撤销时的来源

两项队列反馈在当前实现均成立。确定性虚拟时间回归复现运行 75 秒后的第三首旧期限 70 秒优于新队首 85 秒，以及普通项升为队首再消失漏交接、队首降为普通项再消失错误保留交接（review-queue-before.log）。

队列成员对象替代原位置/代次两张表，对象身份代表连续成员关系；实际队列变化统一更新所有成员的期限基准，相同快照不滑动。移除时冻结成员的最终位置和移除时刻，现有块需求通过已有引用完成转换，不建立事件日志队列或全局历史集合。交接以移除时刻计算 20 秒，延迟处理不延期；过期交接立即过滤，转换后仍只保存通用需求，原始来源只写转换日志。旧异步结果仍通过成员身份检查拒绝，移除重加/重置不会复活旧来源。

新回归同时核对未变动第三项重算、重复快照稳定、通知合并后的正反转换、移除时间起算、处理前过期及恰好一次交接。队列来源/升降/新回归及首块完成测试连续 20 轮 race 通过（review-queue-race.log）；缓存完整 race 通过（review-cache-console-race.jsonl）。LA-040 同步增加这些步骤与证据，LA-041 时长观测保留；真实游戏继续待验收。

## 11. 配置说明同步与审查修复收尾

确认 MaxDownloads 现仅用于 localChecks 池。保留兼容参数名，命令行帮助和配置注释明确其为本地文件验证并发；cache_engine_ready 改记 max_local_validations，并分别记录 max_resource_sessions=32、video_request_soft_limit=16。服务文档同步移除旧资源级 3/2 席位及抢占说明，引用当前全局块规则。直接运行 CLI -help 成功（review-cli-help.log），不会启动服务或游戏；LA-040 增补启动参数/日志核对，不新增编号。

首次缓存/控制台联合 race 中，缓存全部通过；控制台的 Portable 迁移测试一次遇到 Windows 临时目录重命名 Access is denied，未涉及队列或下载断言（review-cache-console-race.jsonl）。保留失败输出，未修改该产品路径或测试规避错误；同一测试隔离连续 10 轮 race 通过（review-console-move-recheck.log）。

最终全部受控 Go 源码目录 go test -tags=no_easytier -race ./cmd/... ./internal/... ./data/... ./experiments/... -count=1 -timeout=180s -json 通过：17 个测试包、1,298 个测试/子测试通过、16 项按条件跳过，无 race 报告（review-final-race.jsonl），包含上述 Portable 迁移场景。本轮最终日志也确认三个启动上限字段实际输出正确。全部同范围 go vet 与 CGO_ENABLED=0 go build 通过（review-final-vet.log、review-final-build.log）；脚本及前端未修改，不重复运行其历史已通过的测试。台账 41 项编号唯一，LA-040 更新、LA-041 保留待验收。四批修复均仅本地提交，未 push、未启动游戏或改 hosts。

## 12. 最后一块完成与空计划的交错

当前代码在生成计划前检查完整性，最后一块随后完成会被计划过滤，空计划分支误返回 errPreempted。受控需求上下文仅在测试中设置同步屏障，令真实块执行恰好在计划检查需求时完成；原实现确认 1 MiB 已下载却以 canceled 结束、读取截断且正式文件不存在（last-range-before.log）。同一交错下的损坏正文也被取消分支抢先结束，未进入整文件校验。

完成检查移到计划生成后、撤销块需求前，并重新观察初始化 channel。完整范围先等待执行任务结果收割，再进入原 MD5/发布流程；空计划只有在内容尚未完整且没有有效需求时才退出。未加运行时测试钩子或额外状态。合法正文及等长损坏正文的确定性交错、首块初始化回归、多块请求共享、冷流读取及响应拒绝发布回归，连续 20 轮 race 通过（last-range-race.log）。合法流完整读取并发布；损坏流明确返回完整性错误且无正式文件。LA-040 同步补充最后一块的步骤和证据，真实游戏继续待验收。

## 13. 首次请求的候选游标跨暂停保留

当前首次请求由 openUpstream 每次创建新 resourceAttempts，初始化前暂停后会从头重试。新增回归让次通道连续两次停在响应头等待阶段，原实现的已失败首通道被调用三次，重定向场景也重走三次（initial-open-before.log）。传输失败、503、无效 Range 响应和合法重定向四种前置条件均复现。

资源会话仅在首次响应头尚未被接受时持有 opening 游标；暂停复用现有 resume 规则，保留被暂停的通道及已验证地址，清除旧执行上下文，下一次执行重新绑定自己的上下文/期限。有效响应到达后由原 resourceBody/首块状态承接，会话释放该引用。成功重定向和拒绝的响应头明确消耗原通道，避免恰在转场时暂停又回退。未新增路由排名、独立重试机制或跨会话缓存。

新增首次请求回归及既有候选预算、失败通道跳过、响应头前暂停和 Seek 部分续传回归，连续 20 轮 race 通过（initial-open-race.log）。断言连续两次暂停后失败通道仍只调用一次，当前通道三次，成功重定向一次；首块字节正确，全部 HTTP 活动计数收尾归零。LA-040 联合 LA-038 增加相应步骤及证据要求，实机继续积攒。

两项修复后的最终全受控源码检查通过：go test -tags=no_easytier -race ./cmd/... ./internal/... ./data/... ./experiments/... -count=1 -timeout=180s -json，17 个测试包、1,306 个测试/子测试通过、16 项按条件跳过，无 race 报告（completion-open-final-race.jsonl）。同范围 go vet 与 CGO_ENABLED=0 go build 均通过（completion-open-final-vet.log、completion-open-final-build.log）。台账 41 个编号保持唯一；两项修复分开本地提交，未 push、未启动游戏或修改 hosts，LA-040/041 仍待实机验收。

## 14. 无需求时清除竞争计时

核实当前版本仍会在目标并发归零时提前返回，留下尚未触发的竞争时间。新增真实调度事件循环的虚拟时间回归：后台与 Blocking 需求建立竞争后，两份租约在 100 ms 同时到期；旧实现仍留下 100 ms 后的唤醒，越过原 200 ms 竞争时刻会反复使用过期时间。回归在越过该时刻前检查并明确失败，避免以测试超时替代诊断（`idle-contention-before.log`）。

目标并发归零时同步清除竞争计时，保留活动任务的正常收尾采样。修复后空闲调度器不再安排控制唤醒，跨过原竞争时刻仍保持空闲；核心完整 race 连续 20 轮通过（`idle-contention-race.log`）。LA-040 增补竞争后快速清空的 CPU 与唤醒观测，真实游戏继续待验收。

## 15. GET 交接从来源退出时刻计算

GET 与读取窗口此前只在协调器处理来源消失时计算交接，确实会把处理延迟加到 2 秒窗口。新增虚拟时间回归分别取消上下文或主动关闭 GET/读取器，延迟 1 秒、3 秒再合并需求；旧代码的八个场景全部失败，3 秒延迟处理时仍取得新的 2 秒交接（`get-withdrawal-before.log`）。

原需求和读取游标现在各自保存一次性的退出时刻：退出回调先记录再获取登记表锁，规划先观察到取消时也可记录；读取器 Close 同步释放游标，不依赖异步回调完成。重复清理不改写时刻。协调器据此计算 ReadyBy 和 LeaseUntil，处理前已经过期的交接直接过滤。队列原有移除时刻和来源判断保持；交接仍只保存通用需求，不增加原始来源或退出历史，转换日志增加 withdrawn_at 便于核对处理延迟。

GET 延迟处理、重复关闭、固定到期、队列升降/合并通知、正常读取推进与最后一块完成回归连续 20 轮 race 通过（`get-withdrawal-race.log`）。最后一块的定向交错仍明确触发并通过完整读取/MD5/正式发布及损坏正文拒绝发布断言。LA-040 同步补充退出和处理时刻、固定到期的步骤及证据；LA-041 的队首消失到正式开播观测保留，实机继续积攒。

两项修复后的最终全受控源码检查通过：`go test -tags=no_easytier -race ./cmd/... ./internal/... ./data/... ./experiments/... -count=1 -timeout=180s -json`，17 个测试包、1,316 个测试/子测试通过、16 项按条件跳过，无 race 报告（`idle-exit-final-race.jsonl`）。同范围 `go vet` 与 `CGO_ENABLED=0 go build` 通过（`idle-exit-final-vet.log`、`idle-exit-final-build.log`）。台账 41 个编号保持唯一，两项修复分别本地提交；未 push、未启动游戏或修改 hosts，LA-040/041 仍待实机验收。

## 16. 退出会话在收尾前停止接纳

在资源释放回调中延迟旧会话收尾，206 分块和 200 顺序回退均复现新 GET 附着旧会话、随后读取 0 字节并收到取消错误（flight-exit-before.log）。当前退出标志确实设置过晚。

需求合并先计算全部块的存活情况，再决定是否退出，最后执行任务撤销；空计划的决定在 Server.mu 下核对来源通知代次并设置既有 preempted 标志。新 GET 若已登记，旧快照重新规划；若退出已经确定，则沿用 obtain 的等待路径，收尾后才创建或恢复会话。顺序下载暂停也在正文关闭前停止接纳，退出清理仍保留本地故障优先级。没有新增交接来源字段或并行同资源会话。

新增收尾间隙与空计划后到达的确定性交错回归，并联测 GET 固定交接、队列转换、最后一块发布和完整会话续传，连续 3 轮 race 通过（flight-exit-race.log）。首次普通验证使用沙箱默认临时目录，正式文件重命名被 Windows 拒绝（flight-exit-focused.log）；改用工作区隔离临时目录后上述完整发布断言通过，没有修改产品文件操作规避错误。LA-040 联合 LA-038 增补接纳/等待边界和实际播放证据，实机继续积攒。

## 17. 未到期期限使用真实剩余时间

旧估算把未来不足 2 秒的期限也扩为追赶窗口，回归复现 4 MiB / 1 MiB/s 在剩余 1 秒时被估为 2 路，0.5 秒和 1.5 秒场景也被低估（deadline-horizon-before.log）。现在只对 ReadyBy 已到或已过的任务使用 2 秒追赶窗口，未来期限使用正的真实剩余时间；浮点需求先限于软上限再转整数，避免极近期限/大剩余量溢出后反而低估。

新增七个边界场景覆盖 0.5/1/1.5 秒、恰好到期、已超时、软上限与近零正时间的大剩余量；核心全部 race 连续 20 轮通过（deadline-horizon-race.log）。供数采样、普通请求缓升与无收益回退规则保持，估算目标不冒充吞吐保证。LA-040 补充目标估算与实际开放额度的对照证据，实机继续积攒。

## 18. 顺序暂停保留本地写入错误

新增确定性交错：200 顺序正文在 contextReader 已检查上下文之后触发暂停，等待取消传到请求，再返回字节并使本地文件写入失败。旧实现将写入错误替换为 errPreempted，StorageError 仍为空（sequential-pause-before.log）。

顺序执行现在只把 context.Canceled 或 blocksched.ErrPaused 错误链转换为会话暂停，保留同时发生的存储及完整性错误。原任务收尾的错误优先级与 prepare 的存储分类继续生效，不另建故障分类机制。回归确认原始 os.ErrClosed 和 ErrLocalStorage 同时保留，当前引擎熔断且后续冷下载不再发起上游请求；正常取消对照仍返回暂停，不误熔断，失败正文没有正式文件。新增交错及既有创建/写入/发布/上游/完整性错误分类回归连续 20 轮 race 通过（sequential-pause-race.log）。LA-040 联合 LA-010 补充故障重合、后续请求与实际体验证据，真实游戏继续待验收。

本轮三项修复后的全受控源码检查通过：go test -tags=no_easytier -race ./cmd/... ./internal/... ./data/... ./experiments/... -count=1 -timeout=180s -json，17 个测试包、1,331 个测试/子测试通过、16 项按条件跳过，无 race 报告（flight-deadline-pause-final-race.jsonl）。同范围 go vet 与 CGO_ENABLED=0 go build 通过（flight-deadline-pause-final-vet.log、flight-deadline-pause-final-build.log）。台账 41 个编号保持唯一。三项修复分开本地提交，未 push、未启动游戏或修改 hosts；LA-040 联合 LA-010/038 及原 LA-041 观测继续待实机验收。

## 19. 持续 Blocking 阻止后台补位

核实 dispatch 只检查开放额度，旧后台让位后新后台确实能补位。启用竞争让位时，普通请求准入同时检查是否仍有 Blocking；已有后台保留 200 ms 让位节奏和小尾部保护，Blocking 启动及晋升仍立即放行，最后一份 Blocking 撤销后恢复普通准入。不增加新的计时或竞争状态。

新增产品参数回归：16 路后台和 8 个排队块遇到持续 Blocking，1.2 秒内恰好暂停 6 块、没有启动任何替补后台，总在途降至 11；Blocking 撤销后普通请求恢复。核心全部 race 连续 10 轮通过（blocking-admission-race.log），涵盖 Blocking 突破软上限、晋升绕过冷却与普通渐增。LA-040 增加持续竞争期间的请求时间线和实际播放证据，实机继续积攒。

## 20. 下载末尾完整校验共用本地额度

分块下载完成后的 Seek 与整文件 MD5 现在由 checkDownloadedFile 取得 Server.localChecks 额度，和已缓存文件验证共用 MaxDownloads；校验结束立即归还，正式发布不占校验额度。排队响应上下文取消，成功、Seek 失败及校验失败均通过 defer 释放。

新增完整分块文件的收尾回归：占满全部额度时不能校验/发布，等待超时不能释放别人的额度；释放竞争额度后新会话可校验并发布完整内容，损坏正文拒绝发布且不泄漏额度。联测已有缓存验证取消和最后一块完成竞态，连续 10 轮 race 通过（final-validation-capacity-race-2.log）。提取时遗留未使用 import 的首次编译失败日志保留，移除后重跑通过。LA-040 增加校验并发、排队取消和播放尾段证据，实机仍待验收。

## 21. 完整校验区分上游完整性与本地读取故障

checkDownloadedFile 仅将 errInvalidCache（大小或 MD5 不匹配）标记为上游完整性失败，Seek/Stat/Read 的本地错误和上下文取消原样返回，由 prepare 的统一分类决定存储熔断。避免文件读取故障被 errUpstreamDownload 包装后绕过熔断。

确定性故障上下文在最终校验完成 Seek/Stat 后、第一次文件读取前关闭句柄，确认 os.ErrClosed 和 ErrLocalStorage 保留，StorageError 记录故障且拒绝后续冷下载；另覆盖 Seek 失败、等长损坏正文及读取前取消。全部路径拒绝发布且归还校验额度。联测原顺序暂停、发布健康与存储熔断回归，连续 10 轮 race 通过（final-validation-errors-race.log）。LA-040 联合 LA-010 增补本地故障及完整性对照，实机继续积攒。

## 22. 并行收尾优先保留存储故障

资源会话仍先撤销全部任务，再逐个等待收尾；提取 close 统一处理生命周期，并用同一存储错误判定为最终错误选定优先级。已发现的本地错误不能被后续上游失败或取消覆盖，后到的本地错误可替换上游失败；不把上游标记 Join 回本地错误链，防止调用方错误地允许线路回退。正常取消、超时及核心暂停/关闭均不单独触发存储熔断。

新增确定性错误顺序排列，覆盖本地错误先/后于上游、取消、超时、关闭、暂停和容量错误；另用真实分块读取在取消时保存 64 KiB 前缀，注入文件关闭故障，同时让另一个任务在收尾时返回上游失败。确认两种故障均发生，最终保留 os.ErrClosed、记录 ErrLocalStorage 并拒绝下一个冷下载。联测并行正文关闭、完整校验和顺序暂停故障，连续 10 轮 race 通过（cleanup-error-priority-race.log）。LA-040 联合 LA-010/038 增补重合故障证据，实机继续积攒。

本轮四项修复后的全受控源码检查通过：`go test -tags=no_easytier -race ./cmd/... ./internal/... ./data/... ./experiments/... -count=1 -timeout=180s -json`，17 个测试包、1,341 个测试/子测试通过、16 项按条件跳过，无 race 报告（admission-validation-cleanup-final-race.jsonl）；全部 10 个新增测试/子测试均有通过记录。同范围 `go vet` 与 `CGO_ENABLED=0 go build` 通过（admission-validation-cleanup-final-vet.log、admission-validation-cleanup-final-build.log）。台账仍为 41 个唯一编号，四项修复分别本地提交，未 push、未启动游戏或修改 hosts；LA-040 联合 LA-010/038 与 LA-041 开播空挡观测继续待实机验收。日志只留本地忽略目录。

## 23. 无需求任务有限保留与自动回收

核实原实现仅暂停执行，任务留在 jobs 中直至调用方 Close；租约兜底没有释放 MaxTasks。现在没有有效需求的任务保留 30 秒，包括提交后从未 Add 的任务；保留期内新有效需求取消回收计时，再次归零才开始新的保留期。重复提交、无效需求更新及暂停收尾均不能续期。到期进入退休状态并拒绝新需求，沿用既有收尾协议，执行器返回后关闭 Done/通知 Watch 并释放任务容量；显式 Close 和引擎关闭立即退休。收尾的真实错误优先于取消，未完成的执行器不提前释放容量。

固定期限用标准库链表按进入无需求状态的顺序管理，重接/完成常数时间移除；期限并入原事件循环的单一定时器，不扫描全部任务、不增加任务级 goroutine。处理命令前也检查到期队列，防止命令与定时器同时就绪时迟到重接越过退休边界。该保留只涉及核心元数据，不延长来源租约、交接或上游执行许可，也不增加原始来源字段。

确定性虚拟时间回归覆盖容量为 1 的租约到期/主动撤销/从未添加需求、保留期前后边界、重复提交不续期、Watch 完成通知、旧句柄不能影响同键新任务、有效重接取消旧计时、其他孤儿独立到期、Blocking 与长冷却中的排队/暂停任务回收，以及延迟执行收尾和真实错误保留。核心完整 race 连续 20 轮通过（orphan-retention-core-final-race-2.log）。核心与缓存完整 `go test -tags=no_easytier -race ./internal/blocksched ./internal/cacheproxy -count=1 -timeout=120s -json` 通过，481 个测试/子测试通过、8 项按条件跳过，无 race 报告（orphan-retention-integration-race-2.jsonl）。首次缓存回归的 Windows 硬链接、目录联接和相关子进程受沙箱权限拒绝，失败日志 orphan-retention-integration-race.jsonl 保留，使用正常文件权限重跑同一范围通过，未修改产品行为绕过检查。

全部受控 Go 源码目录的 `go vet -tags=no_easytier` 和 `CGO_ENABLED=0 go build -tags=no_easytier` 通过（orphan-retention-vet.log、orphan-retention-build.log）。台账仍为 41 个唯一编号；本次补充 LA-040 的管理层失联、任务容量回收和实际播放证据，LA-041 观测继续保留。只提交本修复及对应文档，其他研究文件/脚本不属于本次变更；未 push、未启动游戏或修改 hosts，实机继续积攒。

## 24. Blocking 绕过准入，已有下载自然完成

按独立带宽假设，准入统一为 need.Blocking || active < open。删除“有 Blocking 就禁止普通准入”、优先级竞争选择暂停对象、200 ms 竞争计时、500 ms 恢复冷却及其等待堆；产品与实验夹具移除对应配置。Blocking 计入总 active，只有执行器完成正文关闭和全部收尾后才扣减，已经运行的同块继续共享。目标降低仍由供数/期限估算控制，但只影响后续补位；普通排队任务按 ReadyBy 排序。需求归零、租约到期、显式任务关闭及引擎关闭的取消/前缀保存/清理、30 秒孤儿回收继续保留。

新增虚拟时间回归覆盖 open=4、4 路普通加 2 路 Blocking、active=4 不补位/降到 3 才补位、Blocking 存续期间可复用空额度、关闭收尾期间仍计数、排队块晋升立即执行、身份变化共享已有执行、紧迫普通期限不能抢占在途，以及目标下降自然完成。原竞争暂停与小尾部保护断言删除；空闲计时与孤儿回收仍保留，暂停夹具改为需求撤销触发。HTTP 首读和 Seek 回归改为保持 Blocking 超过旧阈值，确认已有部分响应未关闭、没有重复 Range，随后全文件校验和发布正确。取消后的前缀、失败候选、重定向和响应有效性继续由现有会话恢复及首次请求恢复回归覆盖。新策略与关联生命周期定向 race 连续 3 轮通过（natural-admission-focused-race.log）。

LA-040 主项及服务/队列/并发说明同步到新规则；历史竞争暂停要求明确标记由本轮取代，保留历史记录和 LA-041。开发分别本地提交准入策略、完整回归发现的会话取消边界，以及只服务旧暂停选择的冗余统计状态清理。真实网络带宽假设、吞吐与音画效果仍待实机验收；未启动游戏、未修改 hosts 或 push。

## 25. 整会话取消不再返回块级可恢复暂停

移除恢复冷却后的首次全源码 race 回归发现：资源上下文已取消，执行器保存前缀后仍返回 ErrPaused；协调器尚未撤销调度需求时，核心会立即重启该任务。异步传播已取消的资源上下文前，额外 HTTP 尝试可能多读一段前缀。旧会话恢复测试捕获额外字节，另一个夹具随后因重复启动阻塞而超时；原失败日志 natural-admission-final-race.jsonl 保留，无数据竞争报告。

执行入口现在直接拒绝已取消会话；执行退出仅将“块可恢复暂停”转换为已取消会话的终态原因，保留存储错误和保存好的检查点。活跃会话中的块需求撤销仍可恢复。确定性回归刻意保留核心需求，分别在响应头前和首段正文后取消资源，确认执行一次、HTTP 一次、Task.Done 完成、后续迟到执行不发请求，正文检查点准确保存。新回归及原完整会话恢复、候选恢复、顺序本地写入错误、并行收尾错误回归连续 20 轮 race 通过（session-terminal-cancel-race.log）；新增的执行次数断言再连续 20 轮通过（session-terminal-cancel-final-race.log）。

第二次全源码回归中，旧 Seek 测试在所有完整 GET 已关闭后仍要求整文件发布，依赖原竞争暂停促使其他块先完成。尾块读取成功，但剩余交接正常到期后会话退出。测试现在显式再发完整 GET 来持有未完成块需求，校验全文件内容及发布；原共享读者不互相取消的断言保留，连续 10 轮 race 通过（natural-admission-canceled-seek-race.log）。失败输出 natural-admission-final-race-2.jsonl 留档；该夹具修正不改变产品行为。LA-040 联合 LA-038 增补取消边界与实际续播证据，仍待实机验收。

## 26. 清理旧暂停状态与本轮验证范围

移除已没有读者的 Progress.received、job.yielding、Blocking 汇总计数及 hasBlocking；Progress.Add 不再为旧小尾部暂停选择器重复累加原子计数。仍保留网络流量、有效性与剩余量估算、Need.Blocking 准入、Owner 公平排序和容量边界断言。该提交只清理未使用状态，不新增产品行为或实机编号；本轮行为仍按 LA-040 验收，LA-041 观测保留。核心完整 race 连续 20 轮通过（natural-admission-core-race.log）。

第三次共享工作区全源码 race 中，调度核心、缓存及另外 14 个包通过，无 race 报告；唯一失败是另一个并行变更提前写入资源元数据，使 TestLocalStorageFailureStopsConsoleFallback/index 的旧“先下载一次”预期变成零次下载（natural-admission-final-race-3.jsonl）。没有把该变更或其新增 LA-042 纳入本任务提交，也没有修改其文件来绕过测试。最终验证用 Go overlay 将 song_urls.go、storage.go、song_urls_test.go 映射到 7f3cff7 中的版本，并屏蔽其新增 song_url_metadata_test.go；本任务源码及所有其他原有测试原样执行。overlay 和原始日志只留本地忽略目录，工作区文件不被替换。

最终隔离范围检查通过：`go test -overlay=<本地隔离映射> -tags=no_easytier -race ./cmd/... ./internal/... ./data/... ./experiments/... -count=1 -timeout=180s -json`，17 个测试包、1,341 个测试/子测试通过、16 项按条件跳过，无 race 报告（natural-admission-isolated-final-race-2.jsonl）。同范围 overlay 的 `go vet` 与 `CGO_ENABLED=0 go build` 通过（natural-admission-isolated-final-vet.log、natural-admission-isolated-final-build.log）。首次 overlay 调用因 PowerShell 参数未加引号丢失文件扩展名而在加载前退出，改为带引号的绝对路径后通过，初次输出保留。共享工作区无 overlay 的 vet/build 也已通过（natural-admission-final-vet-2.log、natural-admission-final-build-2.log）；共享工作区的另一项改动仍由其自身验证与提交。

本轮三个提交分别承载准入策略、会话取消修复和无用状态清理，均仅在本地。LA-040 当前规则及 LA-041 开播时长观测保留待验收，联合 LA-038/010；未 push、未启动游戏、未修改 hosts。

## 27. GET 按请求到达及媒体比例计算期限

新增只读媒体估算，按 media.byte_size 和与资源 MD5 匹配的清单 end 计算字节/时间比例；直接资源尚无大小记录时可使用已验证 URL.s，不使用路径推断歌曲身份，不把 end 减去 start。只缺一项用 2 Mbps 补足，两项都缺用 45 MiB、210 秒；平均总码率由有效估算对派生，不保存冗余字段。SQL 故障继续进入存储错误分类，估计值不写回数据库。

HTTP 在地址解析前记录的到达时刻随 Range 起点一起传给 GET 需求和读取游标，重试保持原始时刻。块 ReadyBy 使用到达时间加相对媒体偏移，已越过的块立即到期；取消、交接、Blocking 和下载完整性规则保留。测试覆盖版本匹配、共享 MD5、缺失值、无事实回写、Range/后缀/条件 Range、HEAD/无效 Range，以及延迟处理和读取推进不滑动期限。新的计算/期限测试及已有 GET 生命周期、交接、首读/Seek、整会话取消定向 race 连续 3 轮通过（playback-clock-focused-race.log）。首轮媒体夹具的多语句绑定错误已修正并保留失败输出，产品查询没有据此放宽匹配。LA-040 增补对应实机步骤，LA-041 保留，未启动游戏或 push。

## 28. 队列使用 GET 预计结束及逐首时长

队列开始取所有有效 GET 预计结束时刻的最小值，按队列顺序累加本地清单时长，每块再加媒体比例偏移。最后一个 GET 传输退出后保留单一队列时间基准；不保留历史请求集合、不生成新的下载需求。无 GET 时从首次队列到达开始；实际重排、成员退出、元数据更新共用同一基准，重复快照不滑动。负 ID 占位保留典型时长，批量任务不设置播放基准；移除成员仍冻结其最后期限供有限交接使用。

一次只读查询加载队列窗口中的元数据，使用现有歌曲/MD5 映射。URL 解析完成后仅更新仍有效的队列来源，立即重算比例与后续时刻；重复快照可接收清单变化。不从 VRC 时长取值，不增加持久化模型。Debug 增加播放/队列估算输入及结束/开始时刻。

新的虚拟时间回归覆盖两个 GET 的最早结束、关闭后的重新选取、最后退出后保留基准、重复快照稳定及后到 GET 重定时；真实库测试覆盖不同歌曲时长、负 ID 占位、大小补齐、清单缺失、迟到来源不复活。已有重排/合并通知/交接测试改为新期限预期，保留生命周期断言。队列、媒体、GET 定向 race 连续 3 轮通过（queue-playback-clock-race.log）；旧固定参数断言的初次失败输出 queue-clock-initial.log 保留。LA-040 联动 LA-041 更新步骤与证据，实机继续积攒。

缓存与核心完整 race 通过，控制台整合回归暴露队列快照已更新、引擎还在加载元数据时提前派发的竞态，新调用取得空来源并被拒绝（playback-queue-integration-race.jsonl）。派发现在和队列应用共用已有 queueUpdateMu，在等待时仍释放控制台状态锁；显式延迟来源更新的移除、换房、移出窗口和重排回归，以及状态读取、停止取消、最新队列重试回归，连续 3 轮 race 通过（queue-clock-console-race-2.log）。第一次定向控制台运行因沙箱拒绝原子配置文件替换而失败，使用正常权限重跑，未改变文件操作语义。真实 HTTP Range 回归确认半程 GET 正文结束后队列仍以到达后剩余 60 秒为基准，连续 3 轮 race 通过（playback-http-anchor-race.log）。

## 29. VRC 日志只提供歌曲 ID 顺序

从 vrclog.Song 移除标题和时长字段，解码只保留 ID 顺序；其它 JSON 字段不进入业务状态。控制台名称从队列元数据同次查询的本地清单 name/composed_title 取得，通过独立的只读快照提供，未知名称回退 ID。状态接口和前端不再使用日志标题，失败列表也从本地清单补名称。

回归用错误类型的日志标题/时长及含玩家字段的快照，确认只输出原 ID 顺序；跨 UTF-8 写入、截断、换房/轮换、既有队列生命周期保留。真实库检查名称来自本地清单且返回值不能修改内部状态。日志、缓存、控制台相关 race 连续 3 轮通过（queue-log-order-only-race.log）；前端回归改用独立名称映射，并保留 ID 回退、稳定节点复用和 HTML 文本渲染断言。refresh/navigation/setup 共 221 项前端测试通过（playback-timing-frontend-2.log），旧标题夹具的首次失败输出保留。LA-040 增补边界验收，真实游戏继续积攒。

## 30. 条件 Range 与最终收尾

日期型 If-Range 复用已验证本地文件和 localChecks 配额核对修改时间，读取期间持有资源引用。匹配时沿用 Range 起点；不匹配或冷流无文件时间时，按实际整文件响应从 0 估算。真实 HTTP 回归核对匹配/不匹配分别返回 206/200，半程视频的队列起点分别为剩余 60/120 秒；与普通 Range、ETag 和请求到达时间场景连续 3 轮 race 通过（playback-condition-range-race.log）。移除旧固定估算专用的会话 started 和读取游标 at，不增加新的计时器或持久化字段。LA-040 增补条件请求的实际响应与期限对照。

最终全部受控 Go 源码目录 `go test -tags=no_easytier -race ./cmd/... ./internal/... ./data/... ./experiments/... -count=1 -timeout=180s -json` 通过：17 个测试包、1,378 个测试/子测试通过、16 项按条件跳过，无 race 报告（playback-timing-final-race.jsonl）。同范围 `go vet` 与 `CGO_ENABLED=0 go build` 通过（playback-timing-final-vet.log、playback-timing-final-build.log）；前端 221 项通过记录见上节。台账 42 个编号保持唯一，LA-040 的动态期限和来源边界、LA-041 的真实开播间隔继续待验收，关联 LA-038/010。

本轮分为 GET 媒体期限、队列预计播完时间、日志顺序与本地名称、条件 Range 和收尾四个本地提交；未 push、未启动游戏或修改 hosts。没有读取日常私有库或回填估计值，所有数据库和 HTTP 测试使用隔离夹具，原始自动验证日志只放本地忽略目录。

## 31. 完成事件的标准块耗时测量

加入标准 1 MiB 块从获准执行到通过检查并可读的测量，初始 T=1 秒，历史样本权重按 30 秒半衰期衰减，只有完成事件更新平均值。范围执行在完整块写入及完成登记后标记 Ready，正文/资源收尾仍须全部结束才能释放 active。尾块、部分续传、失败/暂停与顺序 200 不贡献标准块样本；完整块成功重试的全部连接与传输等待计入，正常慢样本不会被筛掉。此提交先建立测量和日志，窗口准入在后续提交替换旧供数控制。

虚拟时间回归覆盖排队/清理排除、重复 Ready 不延长采样、失败/暂停排除、慢样本与同批权重、半衰期和长期空闲。调度核心全部单元测试通过；调度及 Range/顺序/完成边界定向 race 结果见本地 block-duration-focused-race.log。LA-040 增补采样的实机步骤和证据，LA-041 保留。

## 32. 事件驱动的启动窗口与按需缓增

删除累计剩余字节→吞吐→目标并发、500 ms 轮询、2 秒追赶窗口、无收益回退，以及只供旧估算使用的逐次 Read 原子计数、执行集合、剩余量采样状态。调度器用统一 T 和 M 判断有限期限堆首：ReadyBy ≤ now + T + M 才进入普通准入。默认 M=2 秒，Config.PrepareAhead 可调整；T 初始 1 秒，完成样本更新后直接移动边界，不重建堆、不保存块预测开始时间。已在途工作从启动堆移出，不按完整 T 再估一遍。

先立即复用已开放额度，只有窗口内仍有任务且 active≥open 才安排下一次 250 ms 增路，普通软上限 16；Blocking 仍直接启动并计入 active 至收尾。积压离开窗口即清除增路计时，无工作执行且无可启动候选时收缩到 1；连续替补不重新施加间隔。无期限补齐单独使用普通就绪堆，有限期限头尚未入窗时也能利用空额度，入窗的有限期限块优先；来源改动在两个索引堆间移动且不重复入队。下一次控制唤醒只取未来入窗、增路及生命周期时刻，过去的窗口时间不产生空转。日志以 block_time_ms/prepare_ahead_ms、work_bytes、active/open 替代 target/supply，只有 started 诊断 start_urgent 和 overdue，两者严格区分。原请求超时与失败处理保留。

虚拟时间回归覆盖四类期限和等号、只在窗口内积压时增长、无积压停止及恢复无积攒、连续替补、未来队列下空闲收缩、软上限等待不装过去的定时器、慢完成样本移动窗口但不改顺序、单个期限更新重设唤醒、在途过期不申请额外并发、双堆身份切换及 Blocking 绕过。原孤儿暂停夹具将启动期限改到窗口内，继续验证撤销和容量回收。实际 HTTP 夹具覆盖响应头延迟、成功重试耗时、完整块/尾块、同尺寸顺序 200 与整文件顺序回退，并核对最终内容发布。核心完整 race 连续 20 轮通过（activation-window-core-race.log）；窗口/采样/准入定向 race 连续 3 轮通过（activation-window-focused-race.log）。首次 HTTP 采样测试因沙箱拒绝原子重命名失败，正常 Windows 权限重跑通过，失败输出 block-duration-http.log 保留。

首轮全源码回归捕获两处依赖旧“未来任务立即预取”的测试：只读首字节后直接等全视频完成，以及要求未知占位和失败歌曲之后的队列项立即下载（activation-window-integration-race.jsonl）。播放夹具改为实际读取完整正文，继续核对并发软上限、Seek、共享及完整发布；队列夹具先确认后项等待且未发布，再将它提升为队首，核对沿用需求/解析去重、保留失败提示及最终文件。两项连续 3 轮 race 通过（activation-window-caller-race.log）。没有放宽运行时窗口或完整性规则来适配旧测试。

当前规则文档及 LA-040 同步到窗口模型，历史目标估算记录保留并明确已取代，LA-041 开播时长观测继续积攒。本轮未更改前端或响应模型，无需重复纯前端测试；未启动游戏、修改 hosts 或 push。

最终无 overlay 的全源码 `go test -tags=no_easytier -race ./cmd/... ./internal/... ./data/... ./experiments/... -count=1 -timeout=180s -json` 通过：17 个包、1,387 个测试/子测试通过，16 项按条件跳过，无 race 报告（activation-window-final-race.jsonl）。相同源码目录的 `go vet` 与 `CGO_ENABLED=0 go build` 均通过（activation-window-vet.log、activation-window-build.log）。台账仍为 42 个唯一编号，LA-040/041 保持待实机验收；修改分为完成耗时测量与窗口准入两个本地提交，不推送。

## 33. 调度等待与执行超时分离

移除资源会话创建时的总墙钟计时。DownloadTimeout 改为每次块准入后的执行预算，同次连接/候选/重试共用；顺序 200 回退按一次整文件执行计时。首次缓存校验、最终分块文件校验/发布及索引记录各有有限上下文；正常窗口和块间等待只受来源、租约、调用方及引擎生命周期控制。命令行说明和服务文档同步。

实际下载夹具用 150/300 ms 预算，在首次远期队列以及首块完成后等待两倍预算，确认没有提前请求/失败，队首提升或尾部实际读取后完成发布。校验额度满载仍按独立预算退出，存储熔断不把正常超时当本地故障。相关执行超时、顺序停滞、关闭、验证和错误分类回归连续 3 轮 race 通过（execution-timeout-focused-race-2.log）。第一轮暴露原 Err 方法注入依赖上下文未包装，读故障/取消注入移到真实校验函数入口，完整 prepare 的校验不匹配/Seek 故障覆盖保留；初次输出 execution-timeout-focused-race.log 保留。LA-040 补充上述实机步骤，未启动游戏、修改 hosts 或 push。

## 34. 同块有限期限与补齐准入独立保留

需求摘要新增 Opportunistic，用于表达仍有效的无期限普通需求可提前利用额度，不带原始来源。管理层及核心直接多需求合并均独立汇总该属性和最早有限 ReadyBy；过期/被覆盖交接不贡献权限，交接转换显式清除。核心为同一任务维护两个有界索引：有限期限和可提前准入；入窗的期限堆优先，否则使用提前准入堆，同块始终只有一个执行，启动/退休同步移出两堆。补齐撤销或到期仅移除自身提前许可，未启动块恢复等待原有限期限，在途仍按有效需求自然完成。两堆更新均 O(log N)，不扫描工作量、不抬高额度。

虚拟时间测试覆盖满额度时不能提前、入窗前后期限排序、两份贡献只执行一次、完成清除双索引、关闭与租约到期只撤销补齐。真实文件夹具复现 GET 首块 1 MiB 完成、尾块 123 字节期限在未来，再加入补齐即完整发布，GET 仍正确读取尾部且请求恰好两次。合并层还覆盖独立到期计时和交接权限清除。定向 race 连续 3 轮通过（opportunistic-focused-race.log）；对应 LA-040 增补实机步骤和证据，LA-041 保留，未启动游戏或 push。

## 35. 更保守的初始执行时间与准备量

默认 T=3 秒、M=30 秒，替代此前的 1/2 秒；时间衰减均值和样本口径保持。Config.PrepareAhead 仍支持较大的提前量，不额外钳制到几秒；新增 M=500 秒的虚拟时间回归，确认远期工作进入窗口后仍逐路缓增、达到普通软上限即等待，Blocking 可立即超限且计入 active，已入窗积压没有过去时间的空转唤醒。期限边界、慢样本移动窗口和单需求改期测试按新初值更新，测试的时序与排序目的保持。

本轮分别本地提交执行超时边界、同块补齐准入和保守参数，LA-040 增补各自步骤与证据，LA-041 保留；没有启动游戏、改 hosts 或 push。参数效果与提前缓存代价仍需真实播放验收。

最终全源码 `go test -tags=no_easytier -race ./cmd/... ./internal/... ./data/... ./experiments/... -count=1 -timeout=180s -json` 通过：17 个包、1,395 个测试/子测试通过，16 项按条件跳过，无 race 报告（window-boundaries-final-race.jsonl）。同范围 `go vet` 与 `CGO_ENABLED=0 go build` 通过（window-boundaries-vet.log、window-boundaries-build.log）。双索引引入后以及默认参数调整后，调度核心分别完整连续 20 轮 race 通过（opportunistic-core-race.log、conservative-window-core-race.log）。LA-040/041 继续待实机验收，自动结果不代替游戏内证据。

## 36. M 默认 500 秒及设置可调

2026-10-15：调度器默认 M 改为 500 秒，控制台新增「提前准备时间 M（秒）」及持久字段 `prepareAheadSeconds`，接受 1～86400 的整数；缺失/0 采用默认 500。同版本配置无需迁移，已有配置加载不强制改写。值经 `cacheproxy.Config.PrepareAhead` 传入共享调度器，沿用保存与运行配置分离的机制：保存只更新下次启动配置，重启整个应用后生效。设置草稿参与脏状态、轮询保护、放弃更改和保存；引导确认摘要包含此前已保存的 M 变更。

回归覆盖新配置落盘、旧 v3 配置缺字段回退、API 合法边界/非法类型与越界拒绝、失败不改文件、保存与运行快照分离、仅启停网关不应用、重启持久化、引擎向调度器传递短窗口，以及默认 ReadyBy 前 503 秒的启动等号边界。未来任务夹具改为 15 分钟或显式 M=30 秒，保留窗口外等待、补齐需求撤销、调度等待不消耗执行预算的原验证目的；慢样本窗口跟随新默认平移。T 初值、样本口径、250 ms 缓增、普通软上限和 Blocking 规则不变。

开发检查：

- `go test -tags=no_easytier ./internal/blocksched ./internal/cacheproxy ./internal/console -count=1 -timeout=180s`：三个包完整回归通过，原始输出仅本地 `artifacts/prepare-ahead-checks/go-tests.log`。初次沙箱执行因 Windows 拒绝原子重命名造成存储/配置测试失败；正常权限下使用测试临时配置与缓存重跑通过。
- `node --test scripts/refresh.test.mjs scripts/setup.test.mjs scripts/navigation.test.mjs`：222 项通过，包含新设置默认值、草稿保护、放弃、保存数字及待重启提示；原始输出仅本地 `artifacts/prepare-ahead-ui-tests.log`。
- 正式源码目录 `./cmd/... ./internal/... ./data/... ./experiments/...` 的 `go vet -tags=no_easytier` 与 `CGO_ENABLED=0 go build -tags=no_easytier` 均通过，输出仅本地 `artifacts/prepare-ahead-checks/{vet-source,build-source}.log`。初次 `./...` 检查纳入忽略目录 artifacts 中的旧临时源码，因包名冲突、缺少嵌入文件等失败；保留原输出及历史资料，随后按上述正式源码范围检查通过。

新增待实机验收 LA-043，联动 LA-001/040/041；具体步骤、预期和证据见台账。未启动游戏、修改 hosts，未 commit/push；已有实机批次和历史失败证据保留。

## 37. 移除每视频固定候选数量

2026-10-16：删除 `scheduledWindow=8` 和每资源候选数量截断。完成 Range/实体初始化后，GET、队列及补齐对已接入资源的全部未完成块生成需求，保留各自 ReadyBy、来源和租约，由全局 T+M 窗口、250 ms 缓增及普通软上限 16 决定执行。没有改成另一固定候选数，也没有改动调度核心。首次响应头前仍仅提交首块，顺序 200 仍只占一次执行；每读取位置的当前块和后面两块继续是独立需求，实际等待才赋予 Blocking。同块去重、完成块过滤、交接、取消、内容校验和发布沿用原流程。

资源会话和全局任务/需求元数据容量保护保留；排队不分配正文缓冲。已接入资源的全部缺块现在计入全局注册容量，超过 4,096 个已注册块时沿用容量错误并清理，不能将“无每视频候选数限制”理解为无限任务内存。未接入的库资源不会展开。

新增 `scheduled_candidates_test.go` 覆盖三种来源的完整候选、初始化门禁与已完成块过滤、跨资源第 8 块以后的期限顺序、生产下载路径单视频升到 16 路且普通请求不超限、全部分块只请求一次及完整内容发布，以及全局容量拒绝后的任务回收。原读取窗口测试改为检查读取来源本身的撤销，避免把独立 GET 仍需的块误判为旧 Seek 残留；Blocking 超限夹具不再引用被删除的窗口常量。

开发检查（全部使用隔离夹具，游戏结果另见实机报告）：

- 旧产品文件通过 Go overlay 接入新增回归，GET/队列/补齐均只生成 8 个候选，跨资源排序在 `content/8` 处被 `later/0` 抢先；四处预期失败保留于本地 `artifacts/remove-resource-window/before-regression.log`，工作区产品文件未回退。
- 新增回归及相关读取/Blocking 定向检查通过（`focused.log`，5.088 s）。真实回环 HTTP 的 20 MiB 单视频在未触发额外 Read/Seek 时达到 16 路，仍阻止第 17 个普通请求；释放响应后完成全部内容及最终校验发布。
- `go test -tags=no_easytier -race ./internal/cacheproxy ./internal/blocksched -count=1 -timeout=180s` 完整通过，分别 38.499 s / 1.131 s，无 race 报告（`packages-race-normal.log`）。首轮沙箱日志保留为 `packages-race.log`：硬链接/junction 权限拒绝及 ThreadSanitizer 异常退出，未作为通过证据；正常 Windows 权限重跑成功。
- 两个相关包的 `go vet -tags=no_easytier` 通过（`vet.log`）；正式源码目录 `./cmd/... ./internal/... ./data/... ./experiments/...` 的 `CGO_ENABLED=0 go build -tags=no_easytier` 通过（`build.log`）。日志均位于上述本地忽略目录。

LA-040 更新本次步骤、预期和证据需求，新版本待实机验收；历史失败和报告保留。未启动游戏、修改 hosts，未执行 Git commit/push；工作区其他并行变更保持原样。

## 38. GET 仅覆盖请求区间，移除固定读取窗口

2026-10-18：在 `f4882a0` 上通过隔离 overlay 复现：20 块媒体从 70% 开始读取，初始化块已完成，前面的 13 个缺块全部取得立即到期的 GET 期限；单路普通额度下它们全部先于向前预读块启动，实际 Blocking 块仍可立即准入。原测试把请求起点之前的第 0 块立即到期写成预期，相关五项现有测试仍通过。失败断言、实际启动顺序和 20 轮重复结果保留在本地忽略目录 `artifacts/seek-prefix-investigation/`；重复检查首次因沙箱拒绝 Go 缓存访问失败，正常权限重跑通过，原输出保留。

GET 时钟携带规范化请求结束位置，只为与实际响应区间相交的块建立播放需求；保留块内起点的零偏移截断，有限结束位置不改变整部媒体预计播完时间。无 Range、开放末尾、后缀和 If-Range 回退沿用 HTTP 语义。完整块仍是下载、共享和校验单位。取消固定三块读取窗口及其游标、回调、来源和交接处理；实际 Read 等待继续独立贡献当前块的 Blocking，普通准备统一由 GET 区间期限表达。队列与独立批量补齐保持原覆盖范围，不由局部 GET 隐式创建补齐来源。

冷 Range 的首次上游请求直接选择涉及的块，不先下载第 0 块；响应头前保持单个共享初始化请求，初始化结束后各 GET 恢复自身区间，不给临时初始化依赖产生交接。上游顺序 200 回退保留。区间完成但 GET 仍存活时，会话继续供读者消费已下载字节；所有块就绪后仍可有活动读者。来源退出后的暂停检查点、复用、完整文件校验与发布保持原机制，局部 Range 不发布不完整文件。

开发验证使用隔离数据库和回环 HTTP：

- 新增 `get_range_demand_test.go` 覆盖 70% Seek、非对齐起点、有限末尾、跨块边界、后缀、独立补齐、多等待者、区间完成后的读者存活、初始化共享及无额外交接。实际 HTTP 核对初始请求块、完整上游块集合、正文内容、If-Range 匹配/不匹配和顺序 200；重复局部 GET 复用已下载块，不重复请求、不发布不完整缓存。最终这些回归与播放期限测试连续三轮 race 通过（`final-focused-race.log`）。
- 缓存和调度核心完整普通回归通过；完整 race 共 580 个测试及子测试通过，无 race 报告（`packages-race.jsonl`，43.232 s / 1.137 s）。复用本地已有 w64devkit 工具链。普通回归首次沙箱拒绝 Go 缓存读取的输出保留为 `packages-first.jsonl`，正常权限结果为 `packages-normal.jsonl`。
- `go test -tags=no_easytier ./cmd/... ./internal/console ./data/... ./experiments/... -count=1 -timeout=180s` 通过（`callers.jsonl`）；正式源码目录 `./cmd/... ./internal/... ./data/... ./experiments/...` 的 `go vet` 与 `go build` 使用同一 tag 通过（`vet.log`、`build.log`）。全部原始日志仅保留在上述本地忽略目录。
- 提交前复核将顺序 200 回退的 `w.demand` 参数统一为 `block * rangeBlockSize`，保持字节偏移契约；共享初始化和从非零块开始的顺序回退定向 race 各三轮通过（`review-units-race.log`、`review-sequential-race.log`）。

本问题及请求区间边界已由开发验证直接确认，不新增 VRC 验收条目。已有 LA-040 的实际慢网 Seek/卡顿失败仍保留，历史游戏问题按各自实机记录跟进。本轮未启动游戏、修改 hosts 或 push。

## 39. 顺序响应取消期间的新 GET 接入

2026-10-18：`TestNewGETWaitsForExitingFlightCleanup` 修复前重复 20 轮，8 轮失败，原日志保留为本地忽略文件 `artifacts/flight-exit-check-20261018.log`。其中 206 的失败是测试把“块响应开始清理”误当成“整个资源会话已经退出”：新 GET 可在尚未退出的会话内恢复分块，实际正文完整且无错误。200 的失败则是真实竞态，出现接入旧会话后正文为空、返回取消错误。

调度器可先于资源协调器处理交接租约到期，异步关闭响应；此时顺序执行器也可能尚未从 Read 返回，原有 `preempted` 标记还未设置。顺序 200 无法在同一会话安全重启，因此现在记录该次执行上下文，并在与 GET 接入共用的锁内检查取消状态：已取消就停止接入，等待旧会话完成正文和文件清理后再建立新会话。206 的块内暂停恢复、原交接时限、并发额度和本地存储错误优先级保持原机制。

回归测试分别覆盖整个会话明确退出，以及调度器先取消块执行、协调器和 Read 返回均被延迟的时序。后一种时序要求 206 复用原会话、200 等待新会话；两者都检查旧响应清理前没有第二次上游请求，以及恢复后的完整正文和校验发布。

开发验证（均使用 `no_easytier` tag，日志保留在本地忽略目录 `artifacts/`）：

- 受控时序测试在产品修复前复现 200 接入旧会话并返回空正文/取消错误（`flight-exit-fix-red-20261018.log`）；修复后连同取消和存储错误回归连续 3 轮通过（`flight-exit-fix-green-20261018.log`）。
- 两种清理时序与旧空闲快照回归连续 20 轮通过，81.917 s（`flight-exit-fix-repeat-20261018.log`）。
- 缓存、调度两个包完整 `-race -count=1` 通过，43.133 s / 1.120 s，无数据竞争报告（`flight-exit-fix-race-20261018.log`）。复用已有 Windows C 工具链。
- `./cmd/...` 回归通过（`flight-exit-fix-callers-20261018.log`）；`./cmd/... ./internal/...` 的 `go vet` 通过（`flight-exit-fix-vet-20261018.log`）。

本次问题可由受控并发测试判断，不新增 VRC 验收项，也不据此关闭 LA-040 的历史游戏失败。默认零容量策略保持不变。本轮未启动游戏、修改 hosts，未执行 Git commit/push。

## 40. 固定下载提前窗口

2026-10-19：按 canonical 设计将下载准入、堆首唤醒及容量比较统一改为 ReadyBy − M。删除动态 T 的衰减均值和 start_urgent；保留成功标准块实际准入至可读耗时及测速完成计数。默认 M=500 秒，设置和引擎输入范围 120～86400 秒，0 使用默认值；依本轮授权不兼容或迁移旧的小值。120 秒是留出传输基准余量的输入下限，不是及时完成保证。

同日后续调整：上述输入范围由 100～16000 秒替代，默认仍为 500 秒，建议 200～2000 秒。界面随合法草稿值显示 `M/4 MB` 临时缓存粗估，注明按 2 Mbps 计算；含义和边界见 [canonical 说明](../download-resource-design.md#固定下载提前量)。配置保存/重载、引擎窗口与越界拒绝、独立本地保护配置的 Go 定向检查通过；7 项 Edge 内存场景覆盖输入边界、估算随草稿更新/放弃/清空、文案及窄屏，前端构建与产物一致性检查通过。首轮沙箱配置测试遇到临时文件重命名句柄无效，浏览器启动未完成；正常权限重跑通过，不将环境失败记为产品回归。

开发验证（原始日志在本地忽略目录 artifacts/download-resource/）：

- blocksched、console、upstreamstate 整包普通回归通过；配置与测速定向重跑通过。缓存整包两次均在 TestCanceledSeekReleasesWorkerWithoutCancelingSharedReaders 失败，独立五轮通过；保留失败并继续核对共享读取生命周期，不把重跑通过写成竞态已解决。
- 窗口、注册边界、实际耗时及引擎透传的 Windows race 定向检查通过；四个相关包 go vet 通过。复用已有 w64devkit。
- pnpm build/check 通过；3 项受影响的 Edge 设置与向导回归通过，覆盖保存与活动配置、保存后同步及独立向导草稿。
- 首轮沙箱 Go 测试遇到 renameat Access is denied，浏览器启动也受沙箱限制；正常权限重跑得到上述结果，未将权限失败作为产品失败或通过。

这一步只落实固定窗口，不表示需求集合、本地保护或块文件已迁移。未启动 VRC、修改 hosts 或 push。

## 41. GET 消费与持久化完成分离

2026-10-19：HTTP 与 obtainDemand 共用一份 GET 来源，实际 200/206 响应的范围和已接受字节驱动块级撤销；消费状态与原始播放时钟分开，首尾部分块、其他 GET 贡献及来源身份独立保留。短写明确失败；正常响应和服务端失败退出不生成客户端交接，客户端取消仍交接未消费部分。

移除尾字节校验门槛、verifyFull 及完整响应等待发布后歌曲记账的逻辑。已可读数据可以完成 GET，后续校验/发布错误不追溯改变交付结果；缺失数据仍传播错误或取消。已收齐字节时协调器先排空执行收尾，避免正常消费退出取消独立发布；没有新增用于延长本地保护的来源。

开发验证（本地忽略日志 artifacts/download-resource/）：

- 缓存整包最终通过（get-cache-final.log，28.116 s）；定向 GET 来源、部分块、短写、冷热 HTTP、取消、If-Range 和校验失败测试通过。新受控测试在本地校验额度全部占用时确认完整 GET 先交付，释放额度后独立校验发布，重复三轮通过。
- 最终消费、HTTP 共享、独立发布、Seek 与清理定向 Windows race 连续三轮通过（get-final-race.log，10.697 s），未报告数据竞争。缓存包 go vet 通过。
- 初轮整包暴露 GET 返回早于发布的旧测试假设，以及消费结束取消顺序发布的问题；后者已修复，持久化断言改为明确等待发布/清理，未把这些等待放回 GET 路径。各轮失败日志仍保留。
- 上一步共享 Seek 失败在旧调度 overlay 整包中未复现，不能断言是旧代码问题。本步允许已经可读的内容先于会话收尾错误交付后，整包及三轮相关 race 通过；仅按这些检查覆盖范围收尾。

本地块保护、唯一块容量和独立块文件仍待下一阶段落实。真实游戏剩余风险沿用 LA-040/041/047，不为这些可控断言新增游戏操作。

## 42. 交接保留原 need-by 时间基准

2026-10-19：GET/队首交接分别使用原 need-by + 2 秒/+ 5 秒，移除与退出时刻取较晚值的公式。有效期仍为真实来源退出 + 2 秒/+ 20 秒，延迟协调、重复通知及原 need-by 已过去均不重新起算。来源/退出原因、GET 过滤与队列升降的现有机制不变；交接包含已完成但未消费块的目标由后续使用需求集合承接。

定向 Handoff、Withdrawal、Coalesced、SourceFiltering、SourceAndWithdrawal、QueueReorder 测试通过，覆盖过去/未来期限、两种交接时限和延迟观察。原始结果未替代真实游戏交接的 LA-041 证据。本次仅本地提交，不 push。

## 43. 唯一块使用需求容量

2026-10-19：新增独立于下载完成的唯一块引用索引。完整 GET 范围原子接入 4096 块容量；非 GET 新增唯一块后的总量限制为 2867，同块共享和非扩张更新允许继续。GET 按实际交付释放块引用，队列成功准备后仍持有引用；退出交接覆盖所有未消费块，按真实事件时刻 2/20 秒到期。容量不足明确返回 HTTP 503，不影响已有来源。

缓存及调度整包最终通过（use-capacity-final.log，28.082 s / 0.175 s）；容量、消费、交接、来源退出和队列重排定向 Windows race 连续三轮通过（use-capacity-final-race.log，3.477 s），两个包 go vet 通过。console、upstreamstate、cmd 调用方回归通过（use-capacity-full.log）。原始日志位于本地忽略目录 artifacts/download-resource/。

首轮保留两类失败：旧大视频测试期待登记超出 4096 的使用需求，与本轮契约冲突，已改为完整范围拒绝断言；过期通知使测试的单次协调快照失效，测试现按实际循环处理重算返回值。初轮 race 发现测试读取计数未加锁，已修复并重跑。未将历史失败删除或当作通过。

本步只完成完整使用范围的容量生命周期。按容量有序解析及异步结果回补、统一使用需求摘要、本地保护和块文件迁移继续后续阶段；未启动 VRC 或 push。

## 44. 按块需求容量有序接入来源

2026-10-19：队列与补齐拆开来源准入和完整视频结果收集。原有 Prefetch 调用仍返回校验/发布结果，WithPreparationAdmission 只在需求登记成功后通知上游处理下一项。按既有队列顺序与补齐优先级逐项解析；容量不足时保留一个已解析待接入项并等待来源通知，取消及时唤醒，不并发解析整个曲库。移除两个歌曲调用者和 32 个资源会话门槛；本地验证及全局网络额度保持独立。准备和 obtain 复用同一来源，队列完整本地命中也登记使用需求。

开发验证（本地忽略目录 artifacts/download-resource/）：

- 缓存、控制台、调度和 cmd 完整回归通过（preparation-full.log，29.404 s / 61.016 s / 0.148 s，命令行两包通过）。
- 定向并发测试连续三轮 Windows race 通过（preparation-race.log）：前两首未完成时第三首接入；40 个来源均到达独立资源会话，不在旧 32 个门槛等待；一个来源仅登记一次；容量等待、取消、队列失效替换、预算停止及本地共享命中覆盖。
- 新压力测试以 1 GiB URL 元数据占用需求槽位，不生成大文件或真实网络流量：两个资源准入、一个解析后等待、第四个不提前解析；普通队列成员移除后按通知回补。batch/queue 连续三轮 race 通过（preparation-pressure-final.log，2.796 s）。首轮 batch 断言误以为歌曲 1～4 没有内置优先级，已改用无内置先验的测试 ID，失败日志保留。

本步未改变完整文件格式、下载暂停恢复及本地保护规则；相关后续目标仍未完成。未启动 VRC、修改 hosts 或 push。

## 45. 交接归属完整使用需求

2026-10-19：planUseLocked 按来源统一投影完整使用范围，下载协调器随后过滤已完成块。GET 退出或队首移除时一次性转移剩余引用、冻结原时钟及固定到期，已下载但未消费的块也保留；不依赖任务曾经存在或协调器及时观察。取消回调与规划观察共用幂等的锁内退出路径，不产生中间无需求窗口或重复交接。移除下载协调器生成交接的分支和重复的队列资源映射，任务只保留调度/诊断快照；读取等待不生成使用交接。

缓存整包最终通过（usage-plan-cache-final.log，27.814 s）；console、blocksched 完整回归通过（usage-plan-full.log，64.088 s / 0.290 s）。来源退出、已下载块交接、延迟观察、固定时间基准、队列重排与准备准入定向 Windows race 连续三轮通过（usage-plan-race.log，4.149 s）。相关包 go vet 通过。

新夹具验证：协调器从未规划过原来源时仍能得到交接；取消回调等待锁时由规划原子承接；首块已消费不重新加入、已下载未消费块继续占槽位；过去/未来 need-by 都只平移 2 秒；完整来源交接到期不重新启动已完成块。旧测试中下载完成即排除交接的预期已按确认契约调整。最初定向检查还遇到沙箱重命名权限失败，正常权限重跑通过；失败日志保留于 artifacts/download-resource/。

本地保护摘要、60 秒延续保护和块文件仍待后续接入。本次未启动 VRC、修改 hosts 或 push。

## 46. 统一本地保护窗口与固定延续

2026-10-19：有限使用需求按独立的 LocalProtectAhead 进入本地保护，默认跟随下载提前量；最后一份块引用结束后，已有保护从真实结束时刻延续 60 秒。交接结束使用冻结的 E+2/E+20，不受回调延迟影响；普通消费按块结束。远期/无期限需求不额外保护，不刷新旧尾期；仅剩远期来源也不另加补偿宽限。完整文件清理和手动删除共用块保护，移除队列专属 30 秒文件保护、歌曲保护映射及旧 API。引擎退出结束运行期保护，必要引用仍保持原有独占边界。

定向集成通过（protection-integration-final.log，缓存 0.996 s / 控制台 1.841 s）；相关 Windows race 连续三轮通过（protection-race.log，3.030 s / 3.404 s）。虚拟时间覆盖独立窗口、need-by 后仍有效、块消费与共享、远期/手动重入、入窗来源退出只剩远期来源、延迟交接、旧尾期到期后新需求接管，以及队首 20 秒交接后 60 秒延续。真实文件夹具验证零预算定时回收、删除保护及删除保留期间的新引用等待。

首轮保留旧 API 编译遗漏及沙箱 rename 权限失败；修正后正常权限运行。延迟通知测试曾在 synctest 中持锁睡眠而超时，已改为冻结事件后延迟投递，避免虚拟时钟被非持久阻塞限制。完整回归中旧 HTTP 测试期待请求结束立即淘汰，现改为检查延续保护和关闭清理；均保留失败日志。控制台、blocksched、cmd 完整回归通过（protection-full.log）。最终缓存整包通过（protection-cache-final.log，37.147 s），cacheproxy、console、blocksched 的 go vet 及 diff 检查通过。原始日志保存在本地忽略目录 artifacts/download-resource/。

本步实现完整文件的统一保护判定，块文件逐块回收、持久化准入及下载截止仍待后续阶段；未启动 VRC、修改 hosts 或 push。

## 47. 来源集合输出通用使用摘要

2026-10-19：需求集合统一投影并整合完整范围，blockUse 不含来源身份。下载协调器只过滤本地可用块、叠加真实读取等待并维护调度句柄；移除任务里的来源 map、交接数组、逐来源期限补写和 128 份重复贡献限制。唯一块容量规则不变，150 个同资源来源仍共享 20 个块。保护与下载共用同一来源投影及整合函数；有限保护时刻包含仍有效的交接，GET 仅抑制交接的下载紧迫属性。

定向回归通过（aggregate-directed-final.log，2.332 s）；来源共享、GET 消费、交接、队列重排、保护和摘要过滤的 Windows race 连续三轮通过（aggregate-race.log，2.761 s）。console、blocksched 完整回归通过（aggregate-full.log，62.096 s / 0.164 s），相关三包 go vet 和 diff 检查通过。首轮整包中旧夹具依靠已移除的 handoff_sources 日志字段暂停协调器，改用聚合 lease_until 同步点；旧响应关闭期间新 GET 的接入/等待行为未修改，定向三轮通过（aggregate-cleanup.log，13.030 s），最终缓存整包通过（aggregate-cache-final.log，27.699 s）。其余编译调整和首轮失败日志保留。

后续仍需块文件存储、持久化准入及下载截止/停止任务语义；未启动 VRC、改 hosts 或 push。

## 48. 单次尝试超时与重试预算分离

2026-10-19：DownloadTimeout 默认仍为 10 分钟，改为每个实际 HTTP 尝试的响应头/正文时限；移除块执行含重试的总计时和候选平分剩余预算。顺序 200 保持完整本次尝试时限，不能在接受正文后取消超时；本地校验/发布独立计时。候选数、验证、重定向和父级取消规则不变，不新增重试总时限或并行冗余。尝试取消主动关闭正文，通过 sync.OnceValue 与调用方收尾共享关闭结果，收尾完成后释放请求活动引用。

定向回归通过（attempt-timeout-directed.log，8.033 s），三轮 Windows race 通过（attempt-timeout-race.log，25.413 s）；缓存及控制台完整回归通过（attempt-timeout-full.log，29.104 s / 63.379 s），go vet 和 diff 检查通过。新虚拟时间夹具验证：第一候选耗尽 1 秒后，第二候选仍能用新的 900 ms 成功；父级 1.5 秒截止仍能终止第二候选；不观察请求上下文的阻塞正文由超时关闭唤醒，关闭恰好一次、活动引用在回退前释放。已有顺序 200、Range 验证/正文回退、窗口等待及发布超时测试继续通过。

此步骤尚未加入 need-by+30 秒下载截止，也未迁移块文件；相关目标继续后续提交。未启动 VRC、修改 hosts 或 push。

## 49. 完整块文件与独立运行期资源

2026-10-19：Range 和顺序 200 共用 localResource/blockFiles。仅完整块普通写入并关闭后可读，半块保持在执行缓冲中，停止时丢弃；移除共享稀疏文件、半块前缀和 32 个/512 MiB 暂停检查点。引擎持有完整块，下载会话及旧读者持有独立引用；新会话使用当前地址、跳过完整块，不沿用上一次请求候选或重定向游标。没有完整块的失败资源立即释放，避免长期保留无数据元记录。顺序 200 仍需重开整段正文，已存块不重复写盘；后来支持 Range 时从缺失块开始。

收齐后取得完整块快照，顺序合并并计算 MD5，再同步关闭、原子发布。快照引用与读取引用保证清理不破坏旧文件，后来替换的块使用不同路径，旧删除不会误删新文件。GET 完成仍与发布结果独立。退出清理及下次启动残留清理识别 download-block-<数字>.part，不跨运行恢复；已有完整文件、导入和库存契约保持不变。顺序下载监控阶段改为 download，速率统计和内嵌界面同步更新。

缓存完整回归通过（block-integration-full-final.log，29.621 s），整包 Windows race 通过（block-integration-race-full.log，41.668 s）。定向并发连续三轮通过（block-integration-race.log，6.434 s）；最后的空资源释放、免重复写入、标准 EOF 检查及初始化前安全查询调整，连续三轮 race 通过（block-integration-final-adjustments.log，5.742 s）。console、blocksched 及 cmd 完整回归通过（block-integration-related.log，71.549 s / 0.160 s）；相关包 go vet、前端 build/check 通过，Edge 下载列表夹具 1 项通过（block-monitor-browser.log）。

新增或更新覆盖：跨块读取、40 个资源不按旧检查点上限淘汰、完整块跨会话复用、反复取消不保存半块、未验证 EOF 不形成可读块、顺序重开及转 Range、实体/范围校验、当前解析地址替换旧地址、合并错误分类、快照与重新写入并发清理、Windows 占用删除失败记录及重启清理。首轮保留旧检查点字段导致编译失败；完整回归发现旧流式夹具在不足一块时等待响应、阶段改名未同步速率统计，以及新会话误用原保存地址，均已修正，原失败日志保留。浏览器首次筛选命令中的竖线被 shell 解释，改为单一关键词后实际测试通过。

此步骤仅完成块文件、复用和合并发布。持久化准入/预留、零预算不合并与逐块积极回收、need-by+30 秒截止，以及调度核心暂停/首次响应头游标的移除仍待后续提交。未启动 VRC、修改 hosts 或 push；实机剩余风险继续合并到现有 LA-040/041/047。

## 50. 持久化预判、并发预留与结果分离

2026-10-19：完整块收齐后先申请 publicationReservation，再占用本地校验额度、取得快照并合并。准入和回收共用当前歌曲映射、资源分数及全部同分排序；库存已满仍允许高分替换低分，受保护的既有正式视频不计作可腾退空间，普通文件引用只推迟实际删除。并发候选按完整大小记账，共享资源由同一 flight 单次申请；更高分候选可撤销低分预留，取消其合并等待/执行。最终发布前重新核对保留集合与保护，重命名及库存结算与其他准入/回收串行；放弃释放预留，发布转正式库存。

零预算、单视频超过预算或优先级不足时，不合并、不计算整视频 MD5、不发布；仍保留完整临时块。GET 不依赖发布结果，连 flight 已结束才取得 reader 的分支也能从本地资源重新取得可读引用。队列 TEMP 表示临时可读，仍保留使用需求；手动准备以 ErrNotRetained 报告未取得保留资格，并遵循现有正常预算停止路径，不能记为持久化完成或通过换源重试。单轮补齐初始库存及已消耗额度记账保持不变。

定向检查覆盖满预算替换、低分拒绝且不进入 hash、保护阻止替换、低分先到预留可被撤销、旧释放不影响新预留、发布前保护改变、真正等待本地校验槽位的低分合并被取消、零预算多次 GET 复用临时块、不校验故意不匹配的 MD5、手动未完成和队列临时就绪。最终 cacheproxy/console/blocksched/cmd 完整回归通过（publication-admission-full-final.log，30.712 s / 60.040 s / 0.092 s）；相关三轮 Windows race 通过（publication-admission-race-final.log，3.782 s / 3.243 s），go vet 和 diff 检查通过。

首轮新保护夹具未初始化 map，在持锁断言时触发清理等待并超时，已修正；初次完整回归中旧测试仍期待未准入内容先发布再淘汰，现改为临时块复用，已有正式视频在预算降为零后的保护测试保留。原失败和重跑日志均保存在 artifacts/download-resource/。零预算逐块积极回收、任务截止与调度核心停止语义仍待后续实现；未启动 VRC、修改 hosts 或 push。


## 51. 零预算按块积极回收

2026-10-19：仅有限视频预算为零时，完整块提交、来源变化及保护尾期到期触发现有 retentionLoop。保护判断与从可用集合移除共用 retentionMu；实际块读取及合并快照延迟对应旧文件删除，整份会话和 reader 引用不额外保护其他块。新写入使用独立路径，旧清理不会删除替换数据；仅引擎持有的空资源同时释放。正预算（包括已满）和不限模式保持临时完整块，不因落盘未准入积极清理。

协调器保留当前零预算会话已经完成的块工作记录，回收不触发该会话反复补齐；实际缺块 Read 仍可重新请求，后续会话根据真实可用性重新准备。不为两个提前窗口不等长增加补偿保护，不因使用容量或资源引用而延长固定尾期。

定向检查通过（block-reclamation-targeted.log）；完整 cacheproxy/console/blocksched/cmd 回归通过（block-reclamation-full.log，30.230 s / 59.936 s / 0.169 s），相关 Windows race 连续三轮通过（block-reclamation-race.log，14.267 s），go vet 和 diff 检查通过。覆盖：零/正/不限预算区别；过期与远期块回收；正在读取的旧文件与重新写入并存；GET 消费后固定 60 秒回收且 reader 仍打开；真实后台到期唤醒；四块 Range 在途逐块删除而不反复下载；真实缺块读取重新申请。

原始日志位于本地忽略目录 artifacts/download-resource/。下载截止和调度核心停止语义仍待后续实现；未启动 VRC、修改 hosts 或 push。


## 52. 停止旧任务，不保留暂停重接

2026-10-19：删除 ErrPaused、剩余片段恢复结果、无需求 30 秒任务保留及 Submit 两步登记接口。任务和首份有效需求统一通过 Schedule 原子登记；最后需求关闭或到期即进入结束状态，拒绝新贡献和迟到更新，响应与写入收尾完成后关闭 Done 并释放额度。命令与到期同时可处理时先落实已到期租约，不能借新登记复活过期任务；重复结束保留首次终止原因。常规有界重试、容量延期和不按优先级抢占保持不变。

资源执行移除首次响应头前的候选、重定向恢复游标，每次新执行从完整块起点及原候选重新开始。新 GET 在旧任务清理期间到达时，Range 等待清理后在原资源会话建立新任务，顺序 200 则结束旧会话、等待新会话重新打开正文。完整块仍由本地资源独立持有。可读状态已形成但任务尚在收尾时，协调器继续等待成功结果，避免将完成误判为取消或在零预算回收后反复补齐。

完整 cacheproxy/blocksched/console/cmd 回归通过（stop-tasks-full-final.log，30.097 s / 0.176 s / 70.775 s），缓存和调度整包 Windows race 通过（stop-tasks-race.log，49.158 s / 1.232 s），go vet 和 diff 检查通过。新 GET/旧清理、完整块复用、原候选重开、零预算回收定向连续三轮通过（stop-tasks-reattachment-final.log，14.625 s）。停止测试覆盖排队/在途任务、撤销/到期、拒绝复活、独立旧句柄、清理前不释放额度，以及真实清理错误不被取消覆盖；已有共享、公平、Blocking、缓增及候选回退测试迁移到原子登记后继续通过。

保留的失败证据：机械迁移初轮有旧接口编译错误；首次完整回归发现新 GET 重接仍将旧任务拒绝更新解释为容量失败，随后定向检查又发现顺序 200 被错误当成可在原会话重建，触发重复关闭 streaming；均已修复。新增完成边界夹具最初误开放了其他未配置执行器的块并触发空指针，已收窄为单块。所有日志保存在本地忽略目录 artifacts/download-resource/，未删除历史失败。need-by+30 秒截止及到期来源处理继续后续阶段；未启动 VRC、修改 hosts 或 push。


## 53. 有限任务下载截止与独立顺序发布

2026-10-19：调度核心以同一索引堆维护排队和在途任务的 ReadyBy + 30 秒截止；不随开工、HTTP 重试、Blocking 或活跃租约续期顺延。真实来源变化可在到期前更新整合后的 need-by；命令、完成与截止同时可处理时先执行已到期截止，旧句柄不能复活任务。截止取消响应，清理完成前仍计入 active；无期限需求不能让同块过期执行继续，之后可独立重新登记。新登记的已过期有限需求明确返回 ErrExpired（可识别为 context.DeadlineExceeded）。

顺序 200 下载现在只负责读取和完整块提交，正文及任务收尾后与 Range 共用独立合并发布阶段；原下载截止不再截断已完成下载后的校验发布。GET 交付仍不等待发布。顺带修正竞态检查揭示的租约先结束、协调器尚未标记 retiring 时的结果识别：调度器的普通取消表示旧任务结束，新 GET 可在清理后重新申请，不能被误报为下载失败。

核心及缓存整包回归通过（deadline-core-full.log，0.270 s / 31.042 s）；截止、顺序发布、窗口等待和重接定向三轮 Windows race 通过（deadline-core-race-final.log，1.235 s / 20.608 s），租约先完成的确定时序测试三轮通过（deadline-lease-order.log），go vet 和 diff 检查通过。覆盖排队到期不执行、Blocking/手动共享不能续命、清理期间不释放额度、实际时刻更新、过期拒绝登记，以及顺序正文完成后跨原截止仍独立发布。

保留首轮测试失败：移除会话路径字段后夹具引用未同步；新发布测试过早占满本地校验槽位而阻塞下载前缓存检查；第一次 race 捕获上述租约完成时序问题，均已修正。日志保存在 artifacts/download-resource/。本提交只落地执行截止；到期后的来源失败、撤销、剩余需求重新整合仍待下一提交。未启动 VRC、修改 hosts 或 push。


## 54. 截止反馈、来源撤销与重新准入

2026-10-19：有限任务截止（含首次登记已过期）经 download_expiry.go 回到需求集合。沿用共享会话失败路径，结束仍附着该会话且尚有使用范围的 GET；来源先记录 need-ended，再以 ErrExpired 取消自己的上下文并撤销使用。HTTP 原请求上下文保持独立，未出响应头时可返回 504，已流式交付时沿用现有中断反馈；服务端失败不会生成断连交接，也不会被当作上游候选错误或持久化故障。

队列自身所需块也过期时结束该次整视频准备、释放使用范围，并拒绝同成员的重复快照/定时重试；新连续成员、重置或真实开始时刻/媒体时间估算变化可以重新准备。时刻仍有效的队列及无期限手动来源保留，等待旧会话收尾后用原来源重新进入统一窗口和容量判断。交接使用/保护仍按原固定期限结束，其已过期的下载贡献不再影响新整合。来源撤销以实际事件时刻启动已有本地保护的 60 秒尾期，重复失败不续期。

缓存最终整包回归通过（deadline-sources-cache-final.log，32.898 s）；blocksched/console/cmd 完整回归通过（deadline-sources-full.log，0.204 s / 59.743 s，缓存首轮失败见下），缓存及调度整包 Windows race 通过（deadline-sources-race-full.log，45.145 s / 1.127 s）。来源/重接三轮 race 通过（deadline-sources-race.log，20.508 s）；最后的响应头前拒绝、来源撤销、队列重算及完成夹具三轮 race 通过（deadline-sources-final-directed.log，8.447 s）；相关包 go vet 与 diff 检查通过。

新增覆盖：GET 明确失败且原上下文有效、无交接、固定尾期不被重复通知延长；手动与较晚队列仍参与整合；过期队列重复注册被拒绝、实际播放改变队列时钟后可再准备；过期交接保留保护而无执行资格；初始过期不发送 HTTP；Range/200 与手动共享时旧响应清理前无重叠执行，GET 收到截止错误，手动重新下载并完成校验发布。非截止错误仍使用原共享失败处理，没有引入一般按块错误隔离。

失败证据保留：初始筛选误选到依赖硬链接/重命名的用例，沙箱拒绝其 Windows 临时目录操作；改用已获授权的真实文件环境完成验证。完整回归发现两个夹具依赖旧实现：显式 Task.Close 被期待终止整会话、完成时序钩子仍包在原请求上下文；分别改为验证任务回收后重算、在拥有生命周期的来源上下文上保持原时序门闩。日志均在 artifacts/download-resource/。尚需最终按 canonical 文档逐项核对并清理已解决的待决说明；未启动 VRC、修改 hosts 或 push，游戏剩余风险继续合并至 LA-040/041/047。


## 55. 共用字节与块范围转换

2026-10-19：最终按 canonical 第 1 项核对时，将仍分散在来源、消费与准备中的向外取整统一到 ranges.go 的 blocksForRange/blockCount/blockBytes；本地块存储使用同一几何工具。采用非负起点、右开终点，与已有 HTTP 适配及存储接口一致；空范围不产生块，块数计算避免先加块大小造成整数溢出。没有增加独立翻译服务或重复状态。

复用既有 GET 首尾部分块、跨边界、冷热响应、Range 错误、消费进度、完整块 I/O、需求容量及准备测试；Windows race 定向检查通过（shared-geometry-race.log，13.006 s），相关 go vet 与 diff 检查通过。不为算式增加镜像测试。本提交只收拢共用转换，现行规则及最终验证映射另作文档收尾。


## 56. 同会话截止的批量来源重算

2026-10-19：最终检查发现，同一会话多个 GET 截止时若逐个标记再撤销，retimeQueueLocked 可能暂时采用另一个即将失败的 GET 时钟，并在全部移除后保留这个中间值，使结果依赖 map 遍历顺序。现在先冻结整批 GET 的结束原因并取消其来源上下文，再撤销范围、重新整合；真实剩余 GET 照常决定队列时钟，没有剩余 GET 时保留批量退出前的原锚点。

新增两个不同播放结束时刻共享一个失败会话的回归；来源截止、队列重算和 GET/手动清理后重接三轮 Windows race 通过（deadline-batch-withdrawal-race.log，8.195 s），go vet 和 diff 检查通过。本次仅修复同一事件的批量顺序，不改变交接期限、保护或正常独立请求退出语义。


## 57. 本轮设计核对与代码实现收尾

2026-10-19：对照 download-resource-design.md 的七项确认规则及原待讨论清单逐项核对。固定下载/本地窗口、GET 实际交付与退出、完整使用范围及交接、4096/2867 容量和有序回补、无期限手动来源、任务截止与重新准入、完整块所有权/引用、零预算回收、持久化预留/校验/发布及停止不恢复均已落实。原待决项改为具体接口和选择理由，增加规则到测试的映射；同步 AGENTS、开发、调度、运行和存储入口。手动完成采用整视频结果后撤销，不增加可选的逐块完成协议；本轮无待讨论且阻塞实现的问题。

代码按 17 次本地提交拆分，本节文档另行提交。最终源码检查采用 go test -tags=no_easytier ./cmd/... ./internal/... ./experiments/... ./data/...，全部通过（final-source-suite.log；cacheproxy 33.572 s、blocksched 0.272 s、console 60.179 s）；同一源码目录构建、cmd/internal 静态检查通过（final-source-build.log、final-source-vet.log）。最后两项范围工具和批量退出改动另经第 55、56 项的定向 Windows race 及 vet 通过；完整缓存/调度 race 见第 54 项。前端变化复用第 49 项 build/check 和 Edge 下载列表验证，后续未再修改界面，不重复扩大浏览器检查。

最终曾尝试根目录 ./...，该命令同时扫描忽略的 artifacts/local/test-runs 历史实验，触发重复 main、旧模块导入和故障复现夹具失败；保留 final-go-suite.log、final-go-build.log，未修改或清除历史材料。随后按仓库开发约定及已追踪 Go 源码所在目录完整检查，以上通过结果不包含那些历史实验。文档相对文件链接核对 143 处无断链，diff 检查通过。

本轮只完成代码及可替代开发验证，未启动 VRC、修改 hosts 或 push。LA-040 保留历史慢网/Seek 失败，加入当前截止后播放器重连恢复的同轮观察；LA-041 保留真实日志交接，LA-047 在同一操作上增加零预算条件。精确截止、保护秒数、共享和文件清理继续由开发测试负责，不另建逐提交实机条目，也不把 HTTP 或竞态通过写成游戏体验通过。后续按实际测量再决定是否优化文件数量和合并成本，不预设新的架构工作。

## 58. Blocking 归调度器所有，读取取消独立撤销等待

2026-10-19：按 canonical 第 3 项的新决策，普通 Need 移除 Blocking，需求集合、交接和块资源使用协调不再保存、合并或清除它。blocksched.ReadRequests 独立持有本地缺块等待；实际等待时刻与 Blocking 只在调度器内部合入任务。协调器只取得待取块号和注册顺序，提供同块共享执行器；任务登记前、旧执行清理期间的等待不会丢失或复活旧任务。普通需求只撤销自己的租约，不能取消仍有读取等待的执行；普通租约容量不足时延期接入。实际读取先于普通候选注册，避免较小任务容量先被普通执行占满。

spoolReader 对返回、错误和上下文取消使用一次性清理；客户端断开、服务端取消和 Reader.Close 均撤销自己的等待，其他读者独立保留。交接继续使用原来源时钟和固定到期，不继承读取时刻；零预算已完成块的防重复补下载和真实读取重取均保留。顺序 200 的读取等待仍映射到同一个顺序执行任务。

验证结果（原始日志在忽略目录 artifacts/blocking-ownership/）：

- `go test -tags=no_easytier ./cmd/... ./internal/...` 全部通过，见 full-suite.log（cacheproxy 35.208 s、blocksched 0.181 s、console 69.039 s）。
- 下载/缓存整包 Windows race 通过；容量撤销和延期重接补充后再次整包通过，见 race-final.log（blocksched 1.236 s、cacheproxy 72.524 s）。
- 最后的注册顺序改动经定向 Windows race 通过，见 registration-race.log（blocksched 1.221 s、cacheproxy 3.412 s），覆盖等待先于任务、旧任务清理、有限容量、取消/返回/错误、多读者、交接时钟、Range 和零预算重取。普通租约仍有效时撤销最后等待不取消执行；无租约的读取任务在最后等待结束后取消。
- 评审后修正测试夹具：默认与定制调度器均在创建 session 前确定，共享 Server 的多个资源也直接绑定同一实例，不再事后替换 scheduler 或 session.s。修正后两包完整 Windows race 再次通过，见 fixture-review-race.log（blocksched 1.226 s、cacheproxy 49.857 s）；对应 go vet 通过，见 fixture-review-vet.log。
- `go vet -tags=no_easytier ./cmd/... ./internal/...`、相同范围构建及 diff 检查通过。

失败与修复证据：首轮默认临时目录的重命名被 Windows 沙箱拒绝；改用工作区隔离临时目录后，硬链接、目录联接及进程测试仍受沙箱限制，见 cacheproxy.log，随后在沙箱外用同一隔离目录完成整包验证。该日志还保留 GET/队列交接夹具对旧协调器 retiring 标记的失败；现改为确认普通贡献确实撤销、调度任务实际完成取消，而不是将“没有普通需求”直接视为整个任务终止。新增容量回归防止普通登记失败误取消读取任务。

本次变更可由受控协议、调度时序和 Windows 文件测试判断，不新增 VRC 台账项目，不把已有 LA-040/041/047 的游戏剩余风险宣称为通过。

## 59. 保护窗口约定与顺序 200 兼容边界

2026-10-19：按审查后的最小必要决策，正常配置与验收约定有效本地保护提前量不小于下载提前量；LocalProtectAhead=0 继续跟随有效 PrepareAhead。初版曾将该关系加入配置校验，复审后撤掉：程序仍接受 0～24 小时的值，不拒绝或自动抬高较短保护窗口。默认配置及常规保护夹具遵守约定，配置边界测试明确验证较短值仍可接受并按原值生效。

顺序 200 保留尽力兼容：它可一次下载窗口外的后续块，零预算按原规则回收；已结束会话的旧 reader 读到缺块时明确失败，沿用 HTTP 正文前 502／正文后中断。读取错误补充缺失块号并保留 ErrNotRetained 错误链，没有新增整包自动重试、跨会话恢复或额外保护。第 58 项的“真实读取重取”限于仍在运行的会话，旧 reader 在会话结束后需由新的请求重新接入。同步 canonical、运行规则、服务和队列说明中的相关过期约定。

回归覆盖默认跟随、相等、更长、更短及配置边界，以及 4 MiB／4 分钟顺序正文在零预算下的两种结果：保护提前量 120 秒时，等待下载完成再读取可获得前三块并明确报告最后一块不可用；保护提前量 240 秒时完整读取成功。两种情况都只有一次上游请求。该夹具直接使用 obtain/spoolReader，真实播放器恢复按游戏实测记录。

初版 `go test -tags=no_easytier ./internal/cacheproxy -count=1 -timeout=2m` 整包通过（33.831 s），同包 go vet 与 diff 检查通过。日志在忽略目录 artifacts/download-resource/minimal-range-compat-20261019/：cache-suite-full-access.log、vet.log。首轮定向检查遇到沙箱默认临时目录的重命名拒绝；改用仓库隔离临时目录后，整包仍遇到硬链接、目录联接及子进程测试限制，分别保留 directed.log、cache-suite.log；随后在沙箱外使用同一隔离目录完成整包检查。撤掉两字段关系的运行时校验后，保护窗口与顺序 200 边界定向回归通过（0.928 s，window-convention.log），包含默认配置符合约定、较短值接受且不被抬高；diff 检查通过，未重复扩大整包矩阵。原始审查复现仍保存在 commit-review-20261019/，顺序 200 的复现现在作为明确接受的兼容边界，不将其改写为无缝恢复成功。

未修改调度或并发机制，沿用第 58 项的完整竞态证据；未启动 VRC、修改 hosts、提交或 push。本次无须新增实机台账项目，既有播放器恢复风险仍按原场景积攒。

## 60. 旧读者获取引用不回写执行地址

2026-10-19：acquireLocalResource 只校验资源身份并获取引用；当前地址仅在创建新 flight、执行器启动前更新 host/path/query，身份字段保持不变。迟到的旧 GET 经 localBlockReader 读取保留块时不再覆盖新会话地址，避免与执行器无锁读取地址发生竞争。完整块共享、引用释放和下载选路规则不变。

新增受控上游回归：保留首块，新会话用新地址下载第二块时暂停响应，旧 GET 获取并读取本地块后再放行，确认第三块仍使用新 host/path/query 并正常发布。通过 Go overlay 对照原代码，确定性捕获后续请求回退旧地址，由回归断言报错。修复后，本回归及本地资源生命周期、停止重建、完整块复用和发布相关 Windows race 检查通过（3.289 s），cacheproxy 的 go vet 与 diff 检查通过。原代码对照、通过结果和静态检查日志保存在忽略目录 artifacts/local-resource-reader-20261019/。本次不新增 VRC 待验场景。

## 61. 零预算下当前有效需求的缺块重取

2026-10-19：修复同一会话中的完成历史过滤掉后续 GET/队列需求的问题。先判断当前本地可用性；已回收的完成块有有限整合 need-by、且已进入本地保护窗口时，重新参与正常下载窗口、截止及额度判断，无须等待 Blocking。无期限准备仍不能触发无保护的反复重取，已有完整块继续复用，来源撤销后重新整合。第 51、58 项关于防反复下载的历史描述以 canonical 第 6 项的新说明为准，不再解释为新需求必须等到 Read 才能重取。

尚待进入保护窗口的缺块复用协调器计时器唤醒；会话不能仅因所有块过去都完成过就提前结束。根据完成历史结束会话时，复用既有来源变更检查，避免漏掉刚登记的新需求。实现使用现有需求投影，不增加逐来源完成副本，不改变本地保护及固定 60 秒尾期，也不扩展顺序 200 或已结束 reader 的恢复承诺。

新增回归覆盖实际消费后回收、新 GET/队列重新具备下载资格、本地完整块复用、入窗与撤销，以及受控 Range 执行在尚未 Read 时主动重取、等待入窗期间保持原会话。用 Go overlay 仅替换为修复前的 scheduled_download.go，对照确定性复现三项新测试失败（含 GET/队列、立即/延后入窗分支）；失败证据保留。修复后定向检查通过（directed.log，1.162 s），缓存/调度整包通过（full-suite.log，37.019 s / 0.562 s），两包完整 Windows race 通过（race-full.log，48.604 s / 1.157 s），相关 go vet（vet.log）与 diff 检查通过。

原始日志和对照文件保存在本地忽略目录 artifacts/download-resource/refetch-current-use-20261019/。测试使用工作区隔离临时目录；完整 Windows 文件测试在沙箱外执行。本次可由受控协议与时序验证，不新增 VRC 台账条目。

## 62. TEMP 后继续协调队列缺块重取

2026-10-19：第 61 项只覆盖仍在运行的下载会话。正常 206、零预算、下载及保护提前量均为 120 秒时，队列准备返回 TEMP 后会话已结束，同一成员移到第二位可合法回收，再移回队首虽然仍有使用需求，却不会主动补回；原始失败保留在 artifacts/review-demand-repro/output.txt，本轮也先复现了同样结果。

Range 临时准备完成后，按资源保留一份轻量使用协调，直接读取既有的无来源身份 blockUse 摘要。来源变化、实际块回收和未来保护入窗触发重算；已有块继续复用，缺块通过提取出的共用 startFlightLocked 入口重新下载，同资源 GET 继续共享。协调不创建使用来源、不保留旧执行器、候选游标、文件引用或网络额度，所有来源结束及引擎关闭时退出。与运行会话共用重取资格判断，不延长保护，不调整控制台 prepared，不改变普通下载窗口、截止、配额与顺序 200 的兼容边界。执行耗尽原有尝试后停止协调并保留正常失败日志，避免反复失败的忙循环。

新增 queue_reentry_test.go 覆盖：TEMP 后同一来源连续两次回收／重入窗、重复快照不重复下载、无需新的 GET 即补回且随后播放不访问上游、仅时间推进的入窗、普通删除和重置取消待入窗协调、保留另一 GET 需要的块并与重取共享会话，以及重取终止失败后的有限尝试。

验证日志保存在本地忽略目录 artifacts/queue-refetch-20261019/：

- 新回归连续运行三遍通过（queue-directed.log，5.201 s）。
- `go test -tags=no_easytier ./cmd/... ./internal/... -count=1 -timeout=3m` 全部通过（full-suite-unrestricted.log；cacheproxy 46.088 s、console 77.413 s）。
- cacheproxy、blocksched 两包完整 Windows race 通过（race-full-unrestricted.log；51.666 s / 1.173 s）；使用仓库已有 GCC 工具链。
- 最终资源元数据裁剪后，队列重取与旧读者不回写新会话地址的定向 race 通过（final-directed-race.log，3.504 s）。
- 相同 cmd/internal 范围的 go vet、构建及 diff 检查通过（vet.log、build.log）。

首轮定向检查的默认临时目录重命名被沙箱拒绝；改用工作区隔离目录后，完整检查仍遇到硬链接、目录联接、原子替换和子进程限制。沙箱内 race 还报告 ThreadSanitizer failed to restore address，未产生可定位的 DATA RACE 报告。上述失败分别保留在 directed.log、full-suite.log、race-full.log；随后在同一隔离目录以沙箱外权限完成整包及 race 检查，不将环境失败改写为通过。

本次由受控 Range、时序与文件验证覆盖，不新增 VRC 待验条目。

## 63. 正式缓存命中及发布后继续协调缺块重取

2026-10-19：第 62 项只在 Range TEMP 后创建使用协调。正预算下，队列准备成功发布或直接命中正式缓存后，同一成员移出保护窗口，文件可被较高优先级资源正常淘汰；成员重新入窗时仍有来源需求，却没有协调器主动补回。原始审查复现的两个分支均失败，保留在 artifacts/commit-review-outgoing-hit-20261019/result-workspace-temp.log。

成功发布和本地 HIT 现在复用同一资源使用协调。正式文件删除及目录核对发现缺失后通知重算，不改变来源、保护窗口或控制台 prepared。只有需要重取且原资源缺少地址时，才在共享会话中复用既有缓存地址/API 解析，并要求 MD5 和大小仍匹配；身份变化或终止错误停止协调。地址更新仍在块执行器启动前完成，旧读者不回写地址。离线删除没有运行中的协调器，跳过通知。缓存保留文档删除“完整队列无条件保护”的旧约定，以 canonical 的块窗口规则为准。

新增 retained_queue_test.go 覆盖成功发布/本地 HIT 后的正常淘汰、同一来源重排及仅时间推进的入窗、无需新 GET 自动补回且随后播放复用，以及地址身份变化时停止。来源身份保持不变，没有合成需求或额外保护。

验证日志保存在忽略目录 artifacts/retained-queue-refetch-20261019/：

- 修复后的定向回归通过（offline-fixed-directed.log，3.708 s），包含已有 TEMP 重入窗及离线删除测试。
- cmd/internal 完整运行中其余包通过（full-suite.log，console 76.767 s）；cacheproxy 首次发现离线删除关闭空通知通道的问题，修复后以整包 Windows race 重新验证通过。cacheproxy / blocksched 的最终完整 race 为 66.904 s / 1.144 s（race-final.log），使用仓库已有 GCC 和工作区隔离临时目录，在沙箱外完成 Windows 文件测试。
- cmd/internal 的 go vet、构建及 diff 检查通过（vet-final.log、build.log）。首轮新夹具因误按完整 URL 区分 HTTP/HTTPS 而返回错误正文，修正为按资源标识匹配；directed.log 和上述首次整包失败日志保留，未改写为通过。

本次验证可由受控协议、时序及文件测试完成，不新增 VRC 台账条目，既有游戏体验风险仍按原场景积攒。

## 64. 不限容量模式维护正式文件库存

2026-10-19：outgoing 审查发现，不限容量模式在启动和定期目录核对前直接返回，重启后已有正式视频未进入内存库存。队列 HIT 启动资源使用协调后，将这些文件误判为缺失，反复创建准备会话；HIT 只写资源元数据、不补库存，因而无法退出循环。原始定向复现约 7.4 ms 创建 22 个会话，上游请求为 0，失败日志保留在 artifacts/commit-review-storage/reproduction.log。

trimCachePass 现在在全部预算模式执行所需的目录核对，不限容量只跳过淘汰。复用既有库存和可用性通知，不新增状态或每次 HIT 的目录扫描；同步缓存保留说明及队列中的过时保护注释。

新增 TestUnlimitedRestartQueueHitDoesNotRefetch，覆盖真实引擎重启、已有视频及歌曲映射、队列 HIT、无额外会话/上游请求和退出后文件仍保留；已有外部新增、删除和大小变化的库存核对测试扩展为有限/不限两种模式。定向回归通过（directed.log，1.005 s），cacheproxy 整包 Windows race 通过（cache-race.log，57.076 s），同包 go vet 与 diff 检查通过。日志位于忽略目录 artifacts/unlimited-inventory-fix-20261019/；测试使用工作区隔离临时目录，完整 Windows 文件及竞态测试在沙箱外执行。

本次修复不改变下载窗口、保护或预算语义，不新增 VRC 台账项目。

## 65. 换地址实体条件与已完成队列的截止恢复

2026-10-19：outgoing 审查发现，保留块的强 ETag 随新地址继续用于 If-Match，即使新地址提供同 MD5 内容，也会因不同实体标签持续失败。原始复现及冷下载对照保留在 artifacts/commit-review-outgoing-20261019-etag/。新会话发现强 ETag 绑定的地址改变时，退出旧块注册并重新取得实体；旧读者独立持有引用，最后读者关闭后删除旧块。同地址的实体检查继续保留。新增回归覆盖新地址 206/200、后续 Range 使用新 ETag、完整校验发布和旧读者读取/释放。

已完成队列的自动重取在截止失败后会撤销使用；真实时钟变化虽重新赋予准备资格，控制台的旧 prepared 标记却阻止再次准入。现在通过 QueueNeedsPreparation 读取已有来源状态，在既有 worker 唤醒循环中恢复有序准备，不新增重试状态或计时器。引擎回归覆盖 TEMP 完成、回收、自动重取截止、重复快照不重试及实际 GET 时钟变化后的恢复；控制台回归覆盖旧成功标记不阻塞新准备、有效使用不重复准备。存储文档改为引用 canonical 保护规则，并标明历史歌曲级队列保护已经被替代。

验证日志位于本地忽略目录 artifacts/review-fixes-20261019/：

- cacheproxy、console、blocksched 整包 Windows race 全部通过（affected-race.log，80.442 s / 108.553 s / 1.141 s），包含本次新增回归；使用已有 GCC、工作区隔离临时目录及沙箱外权限。
- cmd/internal 范围的 go vet、构建及 diff 检查通过（vet.log、build.log）。
- 首轮新增测试的复合字面量语法错误已修正，保留 directed.log；修正后缓存定向检查通过，控制台配置原子替换被 Windows 沙箱拦截，保留 directed-fixed.log。后续以上述完整 race 验证最终代码，不将前两次失败改写为通过。

本次问题由受控协议、时序与文件生命周期测试验证，不新增 VRC 台账条目；未验证实际游戏体验。

## 66. 无 GET 时滚动修正未消费队列的预计时间

适用范围说明：本项验证了期限续期与固定时钟边界，未覆盖零容量下刷新间隙的入窗/回收循环；该遗漏由第 67 项补充修复。以下历史结果及失败记录保留。

2026-10-19：队列首次出现后一直没有 GET，或最后一个 GET 传输结束且预计播放结束时间已经过去时，旧起点会持续落后，尚未消费的队列可能误触发下载截止。现由队列来源按 `max(上次估算的开始时刻, 当前时间)` 修正无 GET 的起点，保留尚在未来的播放估算；有有效 GET 时继续采用原固定播放时钟。规则以 [canonical 队列预计使用时间](../download-resource-design.md#队列预计使用时间) 为准，替代早期记录中无 GET 时永久冻结队列起点的行为。

复用原使用需求计时器处理交接到期及队列重算，沿来源续约的 10 秒节奏通知下载与本地保护；不依赖新队列快照或正在执行的下载。读取来源快照时补做已到期的重算；空队列及有效 GET 停止滚动，退出成员和交接仍冻结原时间。调度器的任务截止、清理和网络尝试超时保持原有机制。

新增确定性时序与受控 HTTP 检查，覆盖无快照/无下载时持续重算、歌曲顺序与保护时间一致、退出交接不被续长、未来 GET 估算保留、有效 GET 的过去时刻仍固定，以及 Range 206/顺序 200 在无 GET 下持续 75 秒仍完成且不重启下载。已有固定时钟、过期及重取入窗测试改用有效 GET 显式固定估算，继续验证原有边界。

日志保存在本地忽略目录 `artifacts/idle-queue-timing-20261019/`：

- 定向回归通过（`directed-fixed.log`，3.759 s）。首轮夹具调用带真实监听端口的 setup，阻止虚拟时钟推进而超时；改为仅受控传输后通过，原始 `directed.log` 保留。
- blocksched、console 整包 Windows race 通过（`affected-race.log`，1.146 s / 84.664 s）。同轮缓存包报告新增测试读取队列时钟时缺少锁同步；修正断言后缓存包完整 race 通过（`cache-race-final.log`，55.806 s）。使用仓库已有 GCC、工作区隔离临时目录及沙箱外权限，首次失败记录保留。
- cmd/internal 范围的 go vet、构建和最终 diff 检查通过（`vet.log`、`build.log`）。

收尾时将共享计时器安排统一到来源变更的通知出口，移除交接建立、队列时间计算和定时回调各自的重复安排，不新增状态、标志或抽象；仅含未知占位、没有有效成员的队列不安排滚动计时。复用既有检查并补充占位边界，相关定向 Windows race 通过（`timer-cleanup-race.log`，5.257 s），覆盖队列滚动、固定 GET 时钟、交接、到期与重取、容量和本地保护。收尾后的缓存包 go vet、cmd/internal 构建及 diff 检查通过（`timer-cleanup-vet.log`、`timer-cleanup-build.log`）。

本次边界可由自动测试判断，不新增 VRC 台账项；未验证实际游戏体验。

## 67. 滚动队列按相对距离入窗，消除边界重复重取

2026-10-19：第 66 项推进绝对 need-by 后，等待任务与本地保护仍持有会随墙钟自行生效的旧入窗时刻。零容量、下载和保护提前量均为 120 秒时，距队首 125 秒的块在刷新间隙反复入窗，校时后又失去保护并被回收。原审查的受控 HTTP 在 5、10、20、30 秒下载同块四次；复现代码和失败日志保留在 `artifacts/commit-review-20261019/idle-boundary-refill_test.go.txt` 与 `idle-boundary-refill-catalog.log`，不改写为通过。

现以 [canonical 队列预计使用时间](../download-resource-design.md#队列预计使用时间) 为准：来源层按块距队首的相对时间分别判断下载与保护资格，10 秒刷新继续维护有限期限和租约。下载摘要通过通用 WindowClosed 阻止旧等待任务自动入窗；窗口外不发布未来保护时间，执行内已完成块和完成后的资源协调共用同一重取资格。先判来源再合并，独立 GET、手动下载、交接及实际读取仍可提供资格；在途任务不因关闭入窗而抢占，有限截止和租约仍有效。未来估算保留到其时刻，随后自然遵循相对窗口；无需新增切换回调或历史保护状态。

新增受控 HTTP、真实本地块文件和虚拟时钟回归：125 秒块在 120 秒窗口外持续 75 秒不下载，120 秒等值块只下载一次并持续保护；元数据变化后原等待任务入窗一次。有效 GET 下完成的资源，在转为闲置并回收后不自行补回，元数据使其重新入窗后只补取一次。另覆盖下载/保护提前量不同、未来估算跨入窗边界、新 GET 恢复固定时钟、独立来源合并，以及等待任务不自动入窗、在途执行继续且仍受有限截止约束。

验证日志位于本地忽略目录 `artifacts/idle-queue-relative-20261019/`：定向回归通过（`directed.log`，blocksched 0.384 s / cacheproxy 1.056 s）；缓存、调度器、控制台整包 Windows race 全部通过（`affected-race.log`，57.565 s / 1.145 s / 83.574 s），使用已有 GCC 与工作区隔离临时目录，在沙箱外执行文件测试。cmd/internal 范围的 go vet、构建及 diff 检查通过（`vet.log`、`build.log`）。本次由自动测试验证协议、时序与回收行为，不新增 VRC 台账项；未验证实际游戏体验。

## 68. 移除队列位置数量限制

2026-10-19：删除 queuePrefetchCount 配置、界面入口、列表截断及控制器的前 N 个位置限制，不增加旧配置迁移或兼容分支。完整队列按现有块容量有序登记，实际下载继续由 M 和统一调度控制；外链保留时间占位，重排保留已登记来源，真正离队才执行相应退出与交接。现行规则统一见 [canonical 容量接入](../download-resource-design.md#5-以需求集合管理的块需求容量为中心)。历史验收中的数量限制只适用于对应构建。

定向 Go 回归覆盖控制台队列、容量等待与回补、配置保存/重启、引擎队列时序和日志解析；Edge 16 项回归覆盖完整队列展示、M 设置跳转、保存同步与现有页面文案。以上检查、前端重建与产物一致性、cmd/internal 范围的 go vet、cmd 构建及 diff 检查通过，Go 使用 no_easytier 标签。原始记录位于忽略目录 artifacts/queue-count-removal/。

首轮沙箱内 Go 配置原子替换报句柄无效、Edge 启动时报管道关闭；隔离临时目录不消除此限制，后续在沙箱外验证。首次沙箱外 Go 检查中的两项旧测试仍将移到第四位当作离队并要求交接保护；已分别改为重排保留在途调用与真正离队保护，未更改产品保护规则。上述失败和修正后结果均保留。本次未验证 VRC 游戏体验，不新增必须实机判断的场景。

## 69. 下载并发与增长间隔设置

2026-10-19：设置页增加「高级下载设置」，提供 1～64 路的下载并发软上限和 0～2000 毫秒的增长间隔，默认保持 16 路 / 250 ms，并明确提示「为减小 CPU 占用，强烈不建议增加并发数或减小增长间隔」。缺失/null 使用默认值，明确的 0 ms 关闭缓增；保存只更新已保存快照，重启应用后生效。配置直接传入现有块调度器，缓冲复用池随所设软上限确定容量，Blocking、固定 M、使用容量和独立测速基准保持原语义；现行规则见[下载并发](../download-concurrency.md)。

验证记录在忽略目录 `artifacts/download-settings/`：调度器整包通过（0.467 s），正常权限下缓存和控制台整包通过（41.075 s / 60.720 s）。新增回归覆盖配置缺失/null/零值、边界与非法输入不写盘、saved/active 及重启、1/64 路与 0/1/250/2000 ms 的实际执行时序和立即复用空额度。最终 Edge 45 项通过，覆盖新增字段校验、草稿、保存、零值回显及窄屏；已查看页面截图。前端构建/产物一致性、cmd/internal 的 go vet 和 cmd 构建通过，Go 使用 no_easytier 标签。

隔离真实控制台使用独立配置和随机本地端口，复用已有加密条款凭据，关闭网关/队列自动启动；通过真实 Edge 保存 64 路 / 0 ms，核对磁盘与 saved/active，再由页面重启并确认新实例应用该值、待重启提示消失。测试实例已退出且端口关闭，未修改 hosts 或启动游戏。结果与截图为 `real-service-result.json`、`real-service-verified.log`、`real-service-settings.png`。

首轮沙箱内仍出现配置原子替换句柄无效、硬链接权限拒绝和 Edge 启动管道关闭，原日志保留；浏览器首轮所有启动失败后清理未返回，已停止该次测试，再以正常权限验证。真实服务脚本最初两次因测试包装器拆分单参数而未启动，补充 Node 标准选项后通过，失败日志亦保留。本轮验证功能和配置生效，不推断提高并发后的实网吞吐、CPU 或游戏帧时间收益，不新增 VRC 台账项。

## 70. 下载中块数量与增长间隔排查

2026-10-20：针对 GET＋队列场景中“下载中”块数增长快、改为 1000 ms 后仍明显的反馈，核对用户提供的 `0cf05ac` 便携构建日志。两次引擎启动分别记录 16 路 / 250 ms 和 16 路 / 1000 ms，排除第二次进程仍使用旧间隔。该日志未开启逐块 `block_schedule`，不能还原当时的 active/open 或逐次准入原因；1000 ms 进程只有一次传输 GET 和一次 304 请求，不能直接用多个急需读者解释那次现象。私密运行材料不入库，启动参数的脱敏摘录保存在忽略目录 `artifacts/block-growth-investigation/observed-startup-settings.json`。

新增真实本地 HTTP 206 上游、队列准备、缺块 GET 和块观察的集成回归，暂扣上游正文，排除下载完成/额度复用干扰。1000 ms 配置下普通执行在约 0 / 1 / 2 / 3 秒增至 1 / 2 / 3 / 4 路；三个不同缺块的 GET 实际 Read 等待随后在约 12 ms 内使 active 从 4 增至 7，open 仍为 4，启动事件均标记 Blocking。观察快照中的 downloading 数量与 active 一致。GET 取消且其交接到期后，仅队列来源仍可维持这三块执行。另在现有确定性配置回归中加入 16 路 / 1000 ms，逐路断言到达软上限及已有额度立即复用。

这是对[现行缓增、实际读取例外与在途生命周期](../download-concurrency.md)的验证，不是对原次反馈根因的确认。尚未发现缓增提前或观察数量累加错误；原次现象仍缺逐块时序证据。仅新增测试，不改变产品调度、UI 或运行时观测开销。

定向调度、配置和观察回归及 Windows race 通过（`targeted-first.txt`、`targeted-race.txt`）；补强 GET 交接到期、仅队列维持执行和超出普通额度的断言后，最终集成 race 通过（`final-race.txt`，7.127 s）。缓存包 go vet 与 diff 检查通过。日志均位于上述忽略目录；未启动游戏或修改用户运行配置。

同日用户运行临时 `dev-20261020-075322b-lane-0.5mbps` 构建后，取得完整启动/完成/额度事件。实际 EXE SHA256 为 `d5ac97d29bf516e23a35d5d623b9754d0b4d65b9732692f26521eb91f63b7263`，与交付文件一致；引擎均记录每路 62500 B/s。此实验仅在上游响应正文使用独立限速器，并将上述调度事件提升至 Info；普通代码已在交付后恢复。三段配置和结果如下，时刻均为北京时间：

| 引擎启动 | 增长间隔 | 启动事件数（普通 / Blocking） | 首次启动至开放 16 路 | 最大 active |
| --- | --- | --- | --- | --- |
| 14:10:13 | 250 ms | 88 / 0 | 4.090 秒 | 16 |
| 14:12:38 | 1500 ms | 88 / 0 | 22.505 秒 | 16 |
| 14:21:43 | 250 ms | 354 / 6 | 4.180 秒 | 17 |

60 次额度增长均只增加一路，时间间隔不短于对应配置；530 次普通启动均满足 active≤open。1500 ms 段每次增路的实测间隔为 1500.089～1500.817 ms。14:13:13.881 的 finished 将 active 降至 11，紧随其后的 started 恢复至 12，open 始终为 12，属于已有额度复用。最后一段的 6 次 Blocking 启动均为 active=17、open=16，符合实际读取的既有例外。没有发现本次运行违反缓增或普通额度的证据。用户对异常是否重现表示不确定；这些数据不能追溯证明此前无逐块日志的那次情况，本次记录块调度轨迹，游戏音画和 UI 逐帧呈现未采集。

原始私密日志及分析工具保留在忽略目录 `artifacts/block-growth-investigation/live-05mbps-20261020/`，脱敏摘要为 `summary.json`、`timing-evidence.json`；原始快照 SHA256 为 `da32df7e3dedf1f93ad3f61726827d66fb08c2ced2a3a02799f45586988f071c`。本次只读取已有运行结果并补充验证记录，未调整用户配置、启动游戏或修改 hosts；不新增实机台账项。

## 71. 可配置的本地延续保护时长

2026-10-20：设置页「本地存储」新增「本地延续保护时长（秒）」，默认 300，接受 0～10000 的整数。字段 `localProtectionGraceSeconds` 经 `Config.LocalProtectionGrace` 进入现有块保护机制；缺失/null 使用默认，显式 0 不延续保护。保存不改变当前引擎，应用重新启动后生效；引导保留此前已保存的值，并在最终核对中显示尚未生效的差异。

截止仍为最后一份块需求（含交接）真实结束的 E 加配置时长 G，不采用 `max(E, need-by)+G`；尚未生效的保护、无期限准备和仅剩远期来源均沿用原边界。0 不解除有效需求或必要 I/O 引用的保护，也不要求立即删除文件。未连续观察的保护块以截止减运行配置 G 定位真实结束时间，连续观察时仍沿用已有 need-by 位置。现行 canonical、存储、队列、MD5 和时间轴文档已同步；早期固定 60 秒的开发记录及实机证据只适用于当时的配置，本项替代其固定时长要求。

验证及原始日志位于忽略目录 `artifacts/local-protection-settings/`：

- 虚拟时间覆盖 0、1、300、10000 秒的实际块回收边界、提前结束不等到 need-by、重复撤销不续期，以及现有共享、交接延迟通知、远期/无期限需求和读取引用规则。观测回归使用 123 秒检查结束时间定位。首轮定向检查通过，见 `backend-focused.txt`。
- 设置回归覆盖缺失/null 默认、显式 0 的保存/重载、合法边界、非法类型及越界拒绝、失败不改文件、保存/运行快照分离和仅启停网关不应用。受影响 `cacheproxy`、`console` 与 `cmd/...` 整包通过，见 `backend-suite.txt`；保护/回收/观测及设置/引擎定向 Windows race 通过，见 `backend-race.txt`、`console-race.txt`。
- `TestLocalProtectionSettingsControlEngineAfterRestart` 使用生产设置到引擎路径、实际文件导入和本地 HTTP GET，确认保存后仍使用旧值，关闭/重载后应用 123 秒与 0 秒，保护截止和观测结束时间准确。最终通过见 `engine-integration-verified.txt`。前两次夹具未在 Console 初始化后登记资源域名，GET 被正规准入校验拒绝；失败保留在 `engine-integration.txt`、`engine-integration-final.txt`，只修正测试登记顺序，没有放宽产品校验。
- 两项 Edge 设置场景通过，包含数值校验、零值、草稿切页、保存/刷新与待重启状态、390px 无横向溢出；已查看新字段截图，见 `browser.txt`、`browser/`。类型、构建及嵌入产物一致性检查通过，见 `frontend-build.txt`、`frontend-check.txt`。真实控制台/调度器/回环 Range 上游/Edge 的时间轴联调通过，默认 300 秒下的下载、保护块及零残留 SSE 均正常，见 `real-browser.txt`、`real-browser/`。
- 独立 EXE 的实际进程替换检查因既有加密条款回执不适用于当前条款而停止，未自动同意，测试进程已退出；保留 `real-service.txt` 及独立目录日志。上述配置重载与真实引擎测试、真实浏览器联调使用仓库既有隔离测试夹具，不将其表述为用户安装环境的进程替换通过。

相关 go vet、diff 检查通过。未修改用户运行配置、启动游戏或修改 hosts；本次无需新增 VRC 台账项。

## 72. GET 与队首统一使用 2 秒交接

2026-10-20：按最新[实机时间观测](../acceptance/live-acceptance-20261020-01.md)与用户确认，队首退出交接改为 `E + 2 秒 / N + 2 秒`，与客户端关闭 GET 共用需求层的 `handoffGrace` 常量，替代队首原有 20 秒有效期及 5 秒 need-by 平移。来源范围、固定退出时刻、GET 对交接的下载属性过滤、独立来源共享及本地延续保护规则继续沿用；原 need-by 已过去时仍只平移，不按当前时刻重建。

已有队列生命周期回归调整为延迟 1 秒处理仍有交接、恰好 2 秒及延迟 3 秒处理时交接已结束，精确断言 `E + 2 秒 / N + 2 秒`，重复处理不续长；队列升降、GET 独立存续、已下载未消费范围、下载截止及交接结束后的配置保护期继续由既有回归覆盖。

验证日志保留在忽略目录 `artifacts/unified-handoff-20261020/`：

- 交接定向回归通过（`directed.log`）；`go vet -tags=no_easytier ./cmd/... ./internal/...` 与 diff 检查通过。
- 使用仓库 Windows 临时目录入口和既有 GCC，运行 `go test -tags=no_easytier -race ./internal/cacheproxy ./internal/blocksched ./internal/console -count=1 -timeout=180s`。首轮沙箱内出现硬链接/目录联接拒绝、配置原子替换的无效句柄及 `ThreadSanitizer: failed to restore address`，保留 `affected-race.log`，未据此修改产品行为。
- 同一命令在沙箱外完整通过：缓存 59.706 秒、调度器 1.145 秒、控制台 82.710 秒，无 race 报告，见 `affected-race-unrestricted.log`。此前权限和检测器错误未再出现。

九笔观测均来自正常网络、SWD 已预缓存条件，支持此次 2 秒交接策略，其他网络的接手时间需按实际请求记录；need-by 平移统一属于调度策略选择。历史报告与失败记录保留，缩短交接后的实际慢网接手影响合并到既有 LA-040/041 下一轮操作，不新增台账编号或重复正常网络样本。本次未启动游戏、修改 hosts 或运行配置。

## 73. 本地块资源生命周期封装

2026-10-23：会话的地址更新／强 ETag 换址退出和结束清理集中到 `local_resource.go`，由 `reuseLocalResource`、`finishLocalResource` 处理注册与执行引用；回收改用 `blockFiles.emptyAndUnshared` 判断空闲注册。沿用既有取得入口、引用模型、锁序、块保护、pin／snapshot 和发布规则，没有新增状态或通用句柄。三个既有生命周期测试改为通过会话结束入口准备场景，保留原有文件清理、跨会话复用和旧读者断言。

`go vet -tags=no_easytier ./internal/cacheproxy`、差异检查及缓存整包 Windows race 通过，整包命令为 `go test -tags=no_easytier -race ./internal/cacheproxy -count=1 -timeout=180s -json`，使用仓库临时目录入口与已有 GCC，耗时 67.199 秒，754 个测试及子测试通过、8 项按条件跳过，无 race 报告。日志在忽略目录 `artifacts/local-lifecycle-refactor/cache-race-unrestricted.jsonl`。首轮沙箱内硬链接／目录联接被拒绝，随后 ThreadSanitizer 报 `failed to restore address` 中止，原失败保留在同目录 `cache-race.jsonl`；未修改产品代码或测试断言绕过失败。本轮未运行 VRC，不新增游戏专属待验项。

## 74. 重定向预算覆盖同一次块执行

2026-10-24：正文失败后不断重定向到新 URL，可在同一次块执行中反复取得新地址的候选预算。修复将累计跳转计数放入已有 `resourceAttempts`，超限经明确错误结束外层重试；规则见 [canonical 尝试与截止](../download-resource-design.md#单次尝试超时与下载延续截止)。保留最终地址剩余候选的正常回退，不新增配置或总超时。

真实本地 HTTP 回归覆盖单线路、多线路和首次响应前已有跳转；修复前均到达测试的 40 次安全停止点，修复后分别在 12、12、8 次请求结束。加强既有后续块测试，确认不同块各自用满五次跳转后，短正文、错误 Range 和强 ETag 不匹配仍能换线路成功。原四组 HTTP 对照复跑通过，固定地址失败、连续跳转上限和正常跳转成功保持原行为。

日志保留在忽略目录 `artifacts/redirect-budget-fix-20261024/`：`regression-before.txt` 保留修复前失败，`regression-after.txt` 与 `original-http-after.txt` 为通过结果。缓存包 go vet、差异检查及整包 Windows race 通过；race 使用仓库临时目录入口与已有 GCC，命令为 `go test -tags=no_easytier -race ./internal/cacheproxy -count=1 -timeout=180s -json`，758 个测试及子测试通过、8 项按条件跳过，耗时 65.058 秒，无 race 报告，见 `cache-race-unrestricted.jsonl`。首轮沙箱内硬链接／目录联接拒绝及 ThreadSanitizer 中止保留在 `cache-race.jsonl`，随后同一命令在正常权限下通过。未验证真实上游是否出现该模式，本次无需 VRC 验证。

## 75. 队列内部唤醒脱离日志轮询

2026-10-24：队列原先在每次日志轮询后唤醒，包括没有新内容时；解除屏蔽、已准备成员重新取得资格和普通失败重试也依赖该循环。现在来源同步、偏好成功提交和恢复准备资格直接通知 worker，普通失败使用最近到期的一次性 timer。沿用既有准入、完成、取消及来源计时机制，同一批日志快照完成同步后才允许准备。现行规则见[容量接入与准备回补](../download-resource-design.md#5-容量接入准备回补与保留取舍)。

修复前，无日志读取／手工 wake 的队列更新、60 秒重试以及去掉手工 wake 的解除屏蔽测试均失败，保留 `artifacts/queue-wakeup-before.log`；修复后同组三项通过，见 `queue-wakeup-after.log`。新增虚拟时钟回归覆盖准确重试期限、无关快照不推迟期限、多个失败的先后重试、离队与换房，以及真实日志读取入口的批次合并和 5 分钟失效清空。已有自动重取截止测试增加恢复资格通知断言；普通时钟续期不通知，偏好写入失败不通知，成功通知后可读到已提交状态。

验证均通过仓库临时目录入口执行，输出位于忽略目录 `artifacts/`：

- 两个受影响包 `go test -tags=no_easytier ./internal/cacheproxy ./internal/console -count=1 -timeout=180s` 通过，分别为 47.788 / 62.293 秒，见 `queue-wakeup-packages.log`。
- 队列、偏好、准备与准入定向 Windows race 通过，分别为 17.290 / 9.704 秒，见 `queue-wakeup-race.log`；最终批次同步调整后，控制台定向 race 再次通过（9.859 秒），见 `queue-wakeup-final-race.log`。使用已有 GCC，无 race 报告。
- 两包 `go vet` 与差异检查通过，最终静态检查见 `queue-wakeup-final-vet.log`。

此次验证覆盖内部通知、时序与取消，不量化 CPU／数据库性能收益。未启动 VRC、修改 hosts 或用户运行配置；日志采集周期和游戏侧规则未变，不新增游戏专属待验项。

## 76. 资源通知隔离与稳定租约发布

2026-10-24：确认 GET 跨块消费会重算全部资源保护、广播全局容量事件，并使无关资源因 `now + 30 秒` 租约变化重复发布需求。基线 `9c0e8c0` 的 overlay 探针覆盖普通消费、共享块未释放唯一容量和固定时钟对照：无关资源均被通知，推进时钟时四个未变块均重复发布；固定时钟下无重复发布。每组重复三次，失败保留在忽略目录 `artifacts/download-notify-probe/` 的 `baseline.txt`、`controls.txt`。该开销可在上述源码路径和受控负载下复现。

修复按资源订阅来源、可用性和会话变化，保护重算只覆盖受影响资源；GET 增减与队列计时变化仍通知依赖的队列资源，资源身份替换同时通知旧、新身份。唯一使用块实际释放才唤醒全局容量等待；待准入同时监听本资源，以响应新增 GET 的共享资格。订阅随协调退出释放，快照检查与旧会话清理同步改用资源事件及会话完成信号。下载发布沿用 30 秒租约与 10 秒确认节奏，确认间使用固定上限，普通事件不延长租约，绝对续租期限不被事件风暴推迟；固定交接截止及本地保护尾期保持原规则。现行依据见 [canonical 资源协调](../download-resource-design.md#1-实时块需求的整合与动态维护)。未增加逐块增量索引。

新增回归覆盖通知隔离、共享容量、资源快照失效、待准入共享与取消清理、跨资源队列时钟、身份替换，以及真实发布循环在持续事件中按时续租。最初两项与后续身份替换回归的修复前失败分别保留在 `regression-before.txt`、`identity-before.txt`；修复后的七项回归重复十次通过 Windows race，共 110 个测试及子测试通过，见 `final-regression-race.jsonl`。原 overlay 探针修复后全部通过，见 `probe-and-benchmark-after.txt`。

同机消费路径微基准每次消费一个仍有共享引用的块，再直接恢复夹具；不启动后台协调器，包含通知、保护投影与少量夹具恢复成本。原 overlay 基准每组重复三次：

| 无关资源块数 | 修复前耗时 | 修复后耗时 | 修复前累计分配／次数 | 修复后累计分配／次数 |
| ---: | ---: | ---: | ---: | ---: |
| 0 | 1.359～1.378 µs | 1.383～1.389 µs | 3,928 B／10 | 3,816 B／9 |
| 128 | 65.519～66.444 µs | 1.452～1.500 µs | 约 225,554 B／290 | 3,816 B／9 |
| 1,024 | 612.426～697.136 µs | 1.472～1.482 µs | 约 1,797,358 B／2,102 | 3,816 B／9 |
| 4,000 | 2.230～2.265 ms | 1.589～1.603 µs | 约 7,102,390 B／8,118 | 3,816 B／9 |

原始输出为 `benchmark.txt` 与 `probe-and-benchmark-after.txt`，等价长期基准已纳入 `BenchmarkGETConsumptionWithUnrelatedUsage`。最终代码上的长期基准再跑三次通过，4,000 块为 1.559～1.621 µs、3,816 B／9 次分配，见 `final-benchmark.txt`。累计分配不是常驻内存；测量不包含被唤醒协调器的后续工作，也不能推出实际 CPU 或帧时间收益。

整包验证使用仓库 Windows 临时目录入口、`no_easytier` 标签与已有 GCC：

- `go test -tags=no_easytier -race ./internal/cacheproxy ./internal/blocksched ./internal/console -count=1 -timeout=240s -json` 首次正常权限运行中，调度器 47 项、控制台 773 项通过（1.140／93.040 秒），控制台 12 项按条件跳过。缓存仅新测试读取日志用的 `bytes.Buffer` 与发布协程竞争；改用原子计数观测发布，不修改产品同步以绕过检测。失败保留在 `packages-race-unrestricted.jsonl`。
- 完成测试观测修正及旧身份通知修复后，缓存整包同参数 race 通过，770 个测试及子测试通过、8 项按条件跳过，63.565 秒，无 race 报告，见 `final-cache-race-unrestricted.jsonl`。
- 三包 `go vet` 与差异检查通过，见 `final-vet.txt`。首轮沙箱内整包测试的原子替换句柄无效及硬链接／目录联接权限失败保留在 `packages.jsonl`，随后使用正常权限验证文件行为。

本轮验证覆盖内部调度、容量、保护与并发边界，无需新增游戏专属待验项；未启动 VRC、修改 hosts 或用户运行配置。

## 2026-10-24：块大小配置的引擎准备

为后续用户设置预留 `cacheproxy.Config.BlockSize`（字节，0 使用默认 1 MiB），创建后在同一引擎内固定。Range、顺序 200、需求投影/消费、期限与保护、缓冲、块文件/合并快照及观察均使用该尺寸；完整视频的 MD5 身份与存储不变。调度器由调用方指定 `SampleBytes`，不再内置 1 MiB 采样判定；隔离测速仍使用默认引擎尺寸。时间轴详情改读后端 `byteOffset`，消除块号乘固定 1 MiB 的假设。现行契约与未来设置范围的边界见 [canonical 文档](../download-resource-design.md)。

新增集成覆盖默认值/0、512 KiB、2 MiB 及 384 KiB + 17 字节，多个引擎并行运行。验证非零位置冷 Range、同块跨会话复用、补齐合并后的完整字节、顺序 200 回退、完整块采样及尾块/顺序响应排除、更换尺寸后已有完整视频命中；另检查自定义尺寸的需求范围、播放期限、逐块消费、4096 块容量口径与观察字节偏移。浏览器新增 512 KiB 尾块范围断言。

验证结果及原始输出保存在忽略目录 `artifacts/block-size-prep/`：

- 定向块大小集成通过（`configured-second.txt`）。首版测试错误地把 `Prefetch` 的来源字符串当作路径对象，编译失败保留在 `configured-first.txt`；修正测试后按 MD5 路径核对实际文件。
- 正常 Windows 权限下，`go test -tags=no_easytier -race ./internal/cacheproxy ./internal/blocksched ./internal/upstreamstate ./internal/console -count=1 -timeout=240s` 四包通过，无竞态报告（82.813 / 1.257 / 22.601 / 108.282 秒，`packages-race.txt`）。使用仓库临时目录入口及已有 w64devkit/GCC。此前沙箱整包测试的硬链接/目录联接限制、原子替换句柄错误及子进程失败保留在 `packages-first.txt`，没有修改产品文件操作绕过限制。
- 全部命令及内部包 `go vet -tags=no_easytier ./cmd/... ./internal/...`、`go build -tags=no_easytier ./cmd/...` 通过（`vet.txt`、`build.txt`）；前端构建、类型及产物一致性检查通过（`webui-build.txt`、`webui-check.txt`）。
- 正常权限下 Edge 时间轴套件 25/25 通过（`browser-final.txt`），覆盖实际偏移展示与原有订阅、选择、重连及窄屏交互。沙箱内 Edge 启动时命名管道关闭导致 24 项失败、1 项纯模型测试通过，保留在 `browser.txt`；首次正常权限尝试被本次残留夹具占用端口阻挡，见 `browser-unrestricted.txt`。按 PID 与命令行确认并结束本次夹具后重跑通过。

这些结果证明参数传递和协议/存储一致性，不构成各尺寸的公网吞吐或 VRC 播放性能结论。用户设置与默认行为仍保持 1 MiB，未新增游戏专属待验项；开放设置并确定可选范围时再开展相应调优验证。

## 2026-10-25：资源会话内的下载执行抽取

`downloadSession.run` 保留任务／会话上下文衔接，已获调度许可的工作交给包内 `downloadExecutor`。首次响应和顺序正文集中到 `download_execute.go`，原 `scheduled_range.go` 改为 `download_range.go`，执行器复用既有请求、完整块存储和会话事实。初始化发布与读取等待仍由现有机制连接，任务计划、登记、租约及发布衔接留在协调器；没有新增调度状态、策略接口或未来功能参数。现行职责与扩展位置见 [canonical 文档](../download-resource-design.md)。

复用现有首次请求／初始化、Range 并发与故障、顺序 200、取消与额度收尾、尝试超时、实体一致性和 Discard 回归，不为纯抽取新增重复测试。原始输出保存在忽略目录 `artifacts/download-executor-20261025/`：

- 使用仓库 Windows 临时目录入口及既有 w64devkit/GCC，在正常 Windows 权限下运行 `go test -p 1 -tags=no_easytier -race ./internal/cacheproxy ./internal/blocksched -count=1 -timeout=240s`，两包通过（96.157／1.223 秒），无竞态报告，见 `race.txt`。沿用此前已确认的文件操作测试权限要求，未再用沙箱重复验证已知限制。
- `go vet -tags=no_easytier ./cmd/... ./internal/...` 和 `go build -mod=readonly -tags=no_easytier ./cmd/...` 通过，分别见 `vet.txt`、`build.txt`。
- 静态比对确认 Range 与顺序正文实现除接收者及参数衔接外保持原样，见 `extraction-check.txt`；格式化与差异检查通过。

本轮结果验证抽取后的协议、存储和并发生命周期，不构成新的公网性能或 VRC 播放结论；未新增游戏专属待验项。

## 2026-10-27：无期限手动准备集中排序

基于 `33fb4cb`：并发软上限统计正在执行的块，不限制存在中的视频会话。原先同 Owner 公平轮转使一批手动下载分散到许多未完成资源。现由准备来源维护引擎内递增顺序，同一次操作的地址重试和任务重建沿用；普通直接准备也自动取得身份，不依赖可选的登记通知。块投影与核心分别汇总有限期限和提前执行顺序，复用原有双索引、需求更新、容量及通知机制；编号候选不再因 Owner 公平变化调整提前执行堆。现行规则以 [canonical 手动下载](../download-resource-design.md#无明确期限的手动下载)为准。

新增回归先在只有字段、尚未接入排序的实现上运行，集中排序失败为 `started 2/0, want 1/1`，混合期限失败为 `started second, want default`，说明旧规则会分散任务且不能保留独立来源顺序。修复后覆盖交错登记、未来期限与手动共享、来源撤销／过期／关闭资格、默认 0 的兼容位置、排序传递性，以及真实 Blocking 超过普通额度。来源层覆盖成功登记才占号、重试复用、空闲后追加、GET／队列排除和整数上界拒绝及容量释放。

受控 HTTP 集成使用三个资源、每个八个 4 KiB 块及两路普通额度，通过逐次释放响应正文固定观测边界。后两项已登记时，前一项的八个 Range 连续启动，随后经过实际 MD5 校验、Sync 和发布，正式文件字节核对一致；放开后两项正文后均正常完成。首项直接调用 `Prefetch`，后两项走登记通知，验证两个入口共用机制。该夹具证明集中启动和首份完整文件发布，不量化公网吞吐、重启损失大小或 VRC 播放体验；初始化／尾部和本地发布期间仍允许其他资源使用空闲网络额度，未引入固定视频并行数或跨重启恢复。

验证均通过仓库 Windows 临时目录入口：

- 新增定向回归与 `internal/blocksched` 整包通过；正常 Windows 权限下，使用既有 w64devkit/GCC 执行 `go test -tags=no_easytier -race ./internal/cacheproxy ./internal/blocksched ./internal/console -count=1 -timeout=240s`，三包通过（94.629／1.287／121.329 秒），无竞态报告。原始结果在忽略目录 `artifacts/manual-order-20261027/packages-race.txt`。
- 首次沙箱内的控制台定向回归在条款夹具创建阶段报 `renameat .terms.json.swd-tmp terms.json: The handle is invalid`，并出现库锁清理失败；缓存定向回归通过。随后上述正常权限整包检查包含这些控制台用例并通过，没有修改产品文件操作绕过沙箱限制。最初调度失败与沙箱失败的摘录保留在 `failure-excerpts.txt`。
- `go vet -tags=no_easytier ./cmd/... ./internal/...`、`go build -mod=readonly -tags=no_easytier ./cmd/...` 和差异检查通过。

本轮未更新或重启用户运行中的 SWD，未修改用户配置、启动 VRC 或改 hosts，无新增游戏专属待验项。

## 2026-10-28：下载补齐集中管理

下载引擎的 `NewDownloadFill(...).Run(...)` 统一管理资源排序、候选重试、预算作用域、准入后的继续派发和最终结算，Console 保留用户任务状态、清单刷新、展示与快照保存。预算仍在刷新清单前捕获初始库存；准入、单次下载返回和整个资源重试结束保持不同生命周期。补齐专用 context 辅助函数改为包内实现，既有预算、定向下载、清单候选及队列准入回归继续保留。现行 interface 与职责见 [canonical 文档](../download-resource-design.md#5-容量接入准备回补与保留取舍)。

新入口的组合验证使用真实引擎与受控 HTTP：高排序资源优先尝试当前清单歌曲，准入后另一资源因预算不足停止；首个候选随后失败，仍可用保留的关联歌曲重试，最终 MD5 文件字节一致，两个关联歌曲只在完成时结算。另一用例在候选解析重试中取消，确认 `Run` 等待适配器收尾、不继续派发下个资源、不将未完成歌曲记为失败。

验证均经仓库 Windows 临时目录入口，原始结果保留在忽略目录 `artifacts/download-fill-*.log`：

- 修改前，Console 定向测试在沙箱内创建条款夹具时遇到已知 `renameat .terms.json.swd-tmp terms.json: The handle is invalid`，并出现库锁清理失败；缓存引擎定向通过。摘录见 `download-fill-baseline-sandbox-excerpt.log`。正常 Windows 权限下，修改前后预算、定向下载、准入与准备回归均通过，见 `download-fill-baseline.log`、`download-fill-regression.log`。
- 新增组合测试首次因夹具在同一版本号下更新清单而被正确拒绝，见 `download-fill-seam.log`；改用递增版本号后通过，见 `download-fill-seam-fixed.log`。该失败属于测试准备，不是产品行为变更。
- 正常 Windows 权限及既有 w64devkit/GCC 下，`go test -tags=no_easytier -race ./internal/cacheproxy ./internal/console -count=1 -timeout=240s` 两包通过（84.372／98.493 秒），无竞态报告，见 `download-fill-race.log`。覆盖既有扫描、共享候选、预算、收藏、定向下载、取消、队列独立运行与结果快照测试。
- `go vet -tags=no_easytier ./cmd/... ./internal/...`、`go build -mod=readonly -tags=no_easytier ./cmd/...` 及差异检查通过，分别见 `download-fill-vet.log`、`download-fill-build.log`。
- 同轮评审后，Console 按已接收失败条数仅转换、追加新增失败项，避免每次进度回调重建全部失败记录。明确同次 `Run` 的失败列表只追加；既有共享歌曲全部失败用例补充条数、唯一 ID 和错误内容断言。相关补齐、扫描、候选、定向下载及结果快照定向竞态回归通过（6.027 秒），见 `download-fill-progress-race.log`；其余未变部分复用上述整包检查。

这些结果验证补齐编排及其与实际下载引擎的组合，不构成新的公网性能或 VRC 播放结论。未新增游戏专属待验项，未启动游戏或修改 hosts；本次变更按授权提交，不推送。

## 2026-10-28：CI 手动准备顺序回归的时序修正

完整 GitHub Actions `check` [第 10 次运行](https://github.com/SW26010/still-wanna-dance/actions/runs/40676825409)在 Ubuntu 的 `TestManualPreparationConcentratesRangesAndPublishesFirstResource` 失败：`scattered ranges after 1/8 first-resource blocks`；此前 326 个浏览器测试及 Node 工具测试通过，Windows 因矩阵 fail-fast 被取消，不能记作通过。本地原用例重复 100 次共 8 次失败：7 次在第 1/8 块边界，1 次在第 7/8 块边界。

夹具在首个 HTTP 请求到达后立即启动后续准备，此时首个资源可能仍在初始化或登记缺块；已启动块的 HTTP 请求到达先后还会受传输时序影响。现先等待首个资源全部块登记，再登记竞争来源，通过已有 `ObserveBlockSchedule` 断言首个资源八个块的准入顺序。最后一块刻意等后续资源的 HTTP 请求先到达，固定覆盖合法的尾部并发；后续正文仍等待首个资源完成真实 MD5 校验、Sync、发布及字节核对。未修改生产调度、并发或准入规则，也未增加延时或放宽结果断言。

固定尾部乱序后，旧断言稳定失败于第 7/8 块；修正后的用例连续 100 次通过（5.925 秒），相关 `go vet` 与 `git diff --check` 通过。原始失败与修复后输出保留在忽略目录 `artifacts/ci-fix-20261028/`。这些验证不产生新的 VRC 专属待验项。

首次整包检查在 Windows 沙箱内因硬链接、目录联接权限被拒及相关子进程夹具失败而未通过，调度器整包通过；原始记录为 `cacheproxy-blocksched-after.log`。随后通过同一 `with-test-temp.ps1` 入口在正常用户权限下重跑，`cacheproxy` 与 `blocksched` 两包通过（56.867／0.197 秒），见 `cacheproxy-blocksched-outside-sandbox.log`；不修改产品文件操作绕过限制。

## 2026-11-03：资源会话计划与初始化视图

资源会话将同一轮块计划、资源变化通知及初始化视图一并用于协调：初始化在规划中完成时重算，规划后完成时仍能唤醒普通协调等待。完成任务时直接观察会话的初始化信号，不再由循环向完成处理传递状态指针。需求、调度、执行及跨下载任务的资源使用职责未改变，现行规则见[下载资源设计](../download-resource-design.md)。

经 Windows 临时目录入口执行：缓存与块调度两包普通测试在正常用户权限下通过（164.605／0.216 秒）；11 项会话、HTTP Range、顺序 200、取消、完成和通知相关用例在正常用户权限下各运行三次 Windows race，通过（142.174 秒）；两包 `go vet` 通过。新增会话级测试验证初始化在规划后发生时无需其他事件即可唤醒并生成多块计划，原有固定规划中竞争的 HTTP 入口回归继续保留。

上述 11 项根据当时运行命令的 `-run` 选择条件还原；输出摘录本身只有汇总结果。命令对 `./internal/cacheproxy` 使用 `-race -tags=no_easytier -count=3 -timeout=5m`，按完整名称匹配以下顶层用例及其子测试：

```text
TestSessionWaitObservesInitializationAfterPlan
TestHTTPSeekDuringRangeInitialization
TestCompletionRechecksRangeInitialization
TestLeaseStopCompletesBeforeCoordinatorRetirement
TestExpandedResourceRetainsGlobalMetadataCapacity
TestReadableBlockDrainsWithoutCancelingSuccessfulExecution
TestLastRangeCompletingDuringPlanStillVerifiesAndPublishes
TestScheduledRenewalTimerSurvivesFrequentResourceEvents
TestPreviewExistingSequentialBlocksBindEarlierReadersTo200Execution
TestCanceledSessionCannotRestartTask
TestGETArrivingAfterIdleSnapshotKeepsFlight
```

首次沙箱整包测试未通过，输出中包含硬链接、目录联接拒绝及相关子进程夹具失败；块调度包通过，截断输出不足以逐项归因。首次沙箱定向 race 因 `ThreadSanitizer: failed to restore address` 中止，没有可定位的数据竞争报告；较小的三项定向 race 在沙箱内通过。上述失败和通过的输出摘录保留在忽略目录 `artifacts/session-coordination-20261103/observed-results.txt`，不将失败计为通过。未启动 VRC，也不将受控测试外推为实际播放验证。

## 2026-11-03：会话读取开放与顺序响应

会话统一发布读取入口、顺序执行上下文和 Range 初始化；顺序响应通过既有 ReadRequests 绑定，把已有及后续不同块的等待交给同一正文。已有顺序块仍可在新响应确定前读取，接入、取消和清理规则未改变。现行职责见[下载资源设计](../download-resource-design.md)。

新增冷启动顺序 200 多读者用例，并复用已有顺序块先开放的用例：两个读者等待不同块，取消其中一个后，另一个仍可从同一执行完成读取。首次定向运行时，新增用例的夹具没有配置播放地址解析，预览返回 502（`saved URL refresh`）并等待超时；补齐解析夹具后两项各连续三次通过。该失败及修正均发生在测试准备中。

本机沙箱创建进程时报 `CreateProcessSecurityEnvironment`、`0x8007000A`，故经审批以正常 Windows 用户权限使用 `with-test-temp.ps1` 和依赖补丁入口验证。16 项初始化、读取、顺序响应、取消和重入定向回归通过（8.588 秒）；其中 12 项各重复三次 Windows race 通过（231.717 秒），包含两个初始化回归及新旧顺序多读者用例。缓存和块调度两包完整测试通过（169.477／0.206 秒），两包 `go vet` 通过。本轮验证使用受控上游与读者；未启动 VRC 或修改 hosts。

## 2026-11-12：冷资源直接调度 Range，移除顺序回退

下载默认上游支持 Range。冷资源拿到地址及大小后直接展开当前需求覆盖的缺块，按全局窗口、额度及缓增准入；每个响应独立验证，不以首响应头决定整资源能否展开并发。上游忽略 Range 返回 200 时关闭响应、不读取整文件，记录脱敏 `range_unsupported` 警告，沿用现有有界候选通道／地址切换；候选耗尽则明确失败。此决策替代上方 2026-11-03 的顺序响应兼容及初始化协调，历史结果保留，现行契约见[下载资源设计第 7 项](../download-resource-design.md#7-不保留块下载暂停与恢复)。本地完整 GET 和下游 If-Range 回退仍可返回 200。

实现删除初始化通知和单块计划、顺序正文执行、顺序会话状态、跨块读取绑定及相应展示分支。资源和 reader 在网络执行前建立，资源创建接口不再依赖 HTTP 响应；实际缺块 Read 可立即登记 Blocking。第一个合法响应通过资源锁建立实体校验依据，已有强 ETag 继续约束后续及已在途的响应，跨地址强实体绑定与完整文件发布校验保留。通道游标由统一的块读取路径持有；已耗尽候选的传输／重定向失败保留原始原因，只有合法响应的正文失败保留一次单通道重试。

- **先失败再修复：** `TestPreviewGrowthDoesNotWaitForResponseHeaders` 在旧代码中确定失败：全部响应头挂起时只能启动一路，2 秒内无法达到 16 路。修复后同一真实预览入口在所有响应头仍挂起时达到 16 路；夹具将增长间隔设为 10ms 以缩短检查，默认配置的增长节奏继续由既有调度回归覆盖，不将夹具时间外推为真实网络吞吐。
- **非 Range 与实体边界：** `TestUnsupportedRangeWarnsWithoutReadingWholeResponse` 检查 200 正文读取次数为 0、响应关闭、单候选不重复请求、存在 WARN 且不泄漏签名，并验证后续正常候选可完成；`TestConcurrentRangeEntityIsCheckedBeforeWriting` 强制后块先建立实体，先块的旧实体响应随后到达，确认拒绝写入且不发布完整视频。
- **关联检查：** 普通成功夹具改用标准 `http.ServeContent` 或准确的 206 响应；只验证已移除顺序回退的用例删除，读取共享、取消、发布、存储故障、实体一致性和块回收检查保留。旧夹具将 reader 暴露等同于网络启动、将失败资源请求数固定为 1；现在改等实际任务事件，并让“不刷新曲库”的检查判断是否访问媒体，继续断言没有额外清单请求、业务引擎或持久化变化。中间失败及最终结果保存在忽略目录 `artifacts/preview-retry-20261112/`，不将这些失败改写为通过。
- **真实预览：** 最终 Console、缓存引擎、SQLite、回环上游与 Edge 联调通过：首个 GET 真实达到 `need-by + 30 秒` 后返回 504，自动新 GET 返回 206 并解码合成 MP4；检查续播位置、暂停意图、seek、重播、导航清理及跨源拒绝，上游共 2 次请求、无页面异常。位置／暂停分支使用媒体错误事件注入，截止分支由真实调度器触发。日志、结果与截图位于 `range-final-browser.log` 和 `range-final-browser/`。
- **完整回归：** 缓存、调度、测速和桌面包分别通过 527、48、61、19 项顶层检查；控制台整包最后一处旧请求计数假设修正后复验，通过 513 项顶层检查。缓存、控制台、桌面分别有 9、37、6 项顶层 skip，不计为通过。整体结果在 `range-final-packages.jsonl`，控制台最终结果在 `range-console-final.jsonl`。资源创建接口解耦和移除执行器遗留初始响应分支后，预览／本地资源定向回归及 Range 传输／实体／重试回归通过，见 `range-resource-boundary.log`、`range-executor-final.log`；没有修改既有取消或完整性断言来掩盖产品失败。
- **环境边界：** 可选实网、其他原生环境及权限受限的符号链接检查不作为通过项；本轮未启动 VRC 或修改 hosts。设置 `CGO_ENABLED=1` 尝试定向 race 时，构建因 `gcc` 不在 PATH 失败，证据在 `range-race-probe.log`，本轮没有取得 race 通过结果，不沿用历史 race 声称覆盖新代码。

构建为 `dev-range-first-20261112`，位于忽略目录 `artifacts/preview-retry-20261112/SWD.exe`；内嵌资源一致性、开发构建及受影响五包 vet 通过。当前运行的 `bin/SWD.exe` 未替换或重启。

## 2026-11-12：恢复重定向最终地址与强 ETag 绑定

确认评审反馈：资源在 HTTP 响应前创建后，首个合法响应只保存了 ETag，资源地址仍停留在入口 A。A 原先指向 B、随后改指向 C 时，旧块注册仍被当成同地址实体复用，B 的条件又随重定向转发到 C，导致后续请求持续失败。先通过真实 HTTP/Range 入口复现：首块 206，改变重定向目标后连续两次缺块 GET 为 `[502 502]`，C 两次收到外来的旧条件。证据保留在忽略目录 `artifacts/preview-retry-20261112/redirect-etag-red.log`。

首个合法响应现在同时绑定最终地址与 ETag，地址读取、绑定和条件选择共用现有资源锁；没有恢复首响应头的串行门槛。只有发往绑定地址的请求携带 `If-Match`，重定向不转发原地址的条件。已绑定端点再次重定向到不同地址时，即使 ETag 文本相同，也拒绝该响应写入并退出旧块注册，下一次请求可建立新实体；旧读者继续持有自己的块引用，最后读者释放后清理。同一地址的强 ETag 检查保留。现行契约同步到[下载资源设计](../download-resource-design.md#7-不保留块下载暂停与恢复)，运行规则中残留的“保持同一个在途初始化请求”已删除。

- `TestChangedRedirectTargetDoesNotKeepOldStrongValidator` 覆盖入口 A 改向 C（两次请求均 206）、已绑定 B 再重定向到 C（先拒绝旧实体，下一次 206）、不同端点使用同名 ETag，以及旧读者可读与旧文件最终释放；三种场景各连续运行三次通过。
- 重定向、强实体、地址变化、本地块复用、冷并发和非 Range 拒绝的关联回归通过。原有五次重定向及最终端点备用通道检查曾依赖将入口的条件转发给另一地址，修正为三块在最终地址确认前并发启动、在最终地址建立实体后注入短读／错误 Range／不同 ETag；仍验证完整重定向预算、最终地址的独立重试和自身 `If-Match`。首次关联失败和修正后的结果分别在 `redirect-etag-regression.log`、`redirect-etag-regression-final.log`，没有放宽实体一致性断言。
- 关联包 vet、嵌入资源一致性及桌面构建通过。没有重跑无关的全量浏览器或游戏流程；此前预览超时联调的结论按原范围保留。本轮仍未取得 race 结果，沿用上节已确认的 gcc 环境缺口。

新开发构建为 `dev-range-redirect-fix-20261112`，更新同一忽略目录中的 `SWD.exe`；当前运行实例未替换或重启，未修改 hosts。

## 2026-11-12：发布文件准备移出保留决策锁

确认评审反馈：`commitPublication` 原先通过 Store 的 `retentionDecision` 持有 `retentionRunMu`，再调用 `commitPublishedFile` 执行同步、关闭和属性读取。新增[发布准备回归](../../internal/cacheproxy/publication_preparation_test.go)在真实提交入口暂停 `Sync`／`Close`；旧实现的地址写入、收藏／屏蔽及另一资源发布无法在暂停期间完成，两种场景均在 3 秒断言处失败。定向探针确认此时其他资源的引用与释放、数据库直接读取仍可完成，阻塞来自保留决策锁。原失败与诊断日志保存在忽略目录 `artifacts/publication-preparation/before.log`、`diagnosis.log`。

现在先在锁外完成私有临时文件的同步、关闭和属性读取，再由 `commitPreparedPublication` 在同一次保留决策锁内复核取消、屏蔽、保护和预算资格，执行重命名并登记库存。准备期间资格可能被撤销，最终复核仍拒绝发布；文件准备错误直接返回，不登记正式库存。现行边界见[下载资源设计](../download-resource-design.md#7-不保留块下载暂停与恢复)。

- 原受控阻塞回归通过；地址写入、收藏、另一份文件发布与屏蔽均在第一份文件仍暂停时完成，被屏蔽的文件恢复后返回 `ErrNotRetained`。新增取消与高优先级预留挤出的回归同样确认不发布、不增加库存。
- 发布、保留、偏好／映射串行、零预算、完整性及冷热读取的 51 项顶层定向测试通过（15.676 秒，无 skip）；缓存包 `go vet`、相关文件 gofmt 和 `git diff --check` 通过。结果在 `regression.log`、`vet.log`，首次修复后检查在 `after.log`。
- Go 1.27.3、GCC 16.2.0 下，8 项发布准备、资格复核与写入串行定向 Windows race 测试在普通用户权限下通过（87.354 秒，无 skip），结果在 `race-native.log`。首次沙箱运行被 `ThreadSanitizer: failed to restore address` 中止，没有可定位的数据竞争报告；失败保留在 `race.log`，不计为通过。

以上证据使用真实 Store 写入及文件发布，通过通道注入同步／关闭等待，真实慢盘延迟与播放收益未在本轮测量。本轮未启动 VRC、修改 hosts、替换运行实例或执行 commit／push。

## 2026-11-12：响应头等待为备用通道保留期限

确认评审反馈：资源请求把为慢正文保留的 `DownloadTimeout` 同时用于无响应头的等待。新增 `TestResourceHeaderTimeoutLeavesTimeForFallback`，在 30 秒父级期限、2／6 个候选下，旧实现连续三次只调用首通道（`calls=[0] elapsed=30s`），备用通道未执行。

从已有 `Fetch` 提取共用的 `upstreamrequest.NewAttempt`：响应头等待按较早截止的剩余时间和剩余候选数分配；收到响应头就停止该预算，正文继续沿用完整的单次尝试总时限及适用的父级／任务截止。取消、正文关闭和有界候选游标保持原生命周期，没有新增超时配置。

真实调度器通过主动取消执行下载截止，通常没有 `Context.Deadline`；仅复用 Context 预算时，`TestScheduledHeaderTimeoutLeavesTimeForFallback` 仍在第 30 秒失败（`calls=[1 0]`）。现在执行器通过只读 `TaskDeadline` 在每次 HTTP 尝试前取得当前截止；不复制调度状态，也不把会随需求变化的截止固化为正文时限。真实调度、块执行及 Range 校验链路在第 15 秒转到备用通道并完成读取。现行契约见[超时规则](../download-resource-design.md#单次尝试超时与下载延续截止)。

- 上述两个新增顶层用例与既有独立尝试超时、正文超时关闭／释放用例各连续三次通过。覆盖 2／6 候选、慢正文超过响应头份额、更早的父级截止、备用通道启动前的截止更新及正文期间的截止延后。
- `blocksched`、`upstreamrequest`、`playbacksource`、`upstreamcheck` 整包普通测试通过。缓存整包执行后有 13 项硬链接、目录联接及相关子进程检查受 Windows 沙箱权限限制失败；同一 13 项在普通用户环境保持原断言复验全部通过（3.373 秒），没有把最初整包失败改写为通过。
- Console 的 Catalog／Checksum／UpstreamFallback／PlaybackSource 关联选择范围在沙箱初始化夹具时遇到 `renameat: The handle is invalid`；同一选择范围在普通用户环境通过（16.955 秒）。开发说明已记录此 `os.Root.Rename` 限制。
- Go 1.27.3、GCC 16.2.0 下，缓存、调度、共用请求机制共 8 项顶层定向 Windows race 检查各连续三次通过；六个受影响包的 `go vet`、相关 Go 文件格式检查和 `git diff --check` 通过。

失败摘录及检查结果位于忽略目录 `artifacts/header-budget-20261112/`：`failure-summary.txt` 明确为工具输出摘录，`regression.log` 保留缓存整包失败及其他四包结果，`cache-native.log`、`console-native.log`、`race.log` 保存对应复验。虚拟时间与受控传输证明预算、回退、正文和取消边界。本轮验证未启动 VRC、修改 hosts 或替换运行实例，不新增 VRC 专属待验项。

## 2026-11-12：普通文件打开不再等待整文件发布额度

确认评审反馈：`verifiedFile` 虽然只打开文件并检查属性，仍在 `os.Open` 前申请 `localChecks`，与后台整文件合并、MD5 和发布共用默认 3 个名额。新增 [HTTP 读取回归](../../internal/cacheproxy/verified_test.go)在请求前占满名额；原实现的 36 字节本地 GET、Range、HEAD 和冷 GET 连续两轮均在 1 秒请求期限处失败，没有交付正文。冷下载同样卡在最初的本地文件检查，尚未请求上游。原失败保留在忽略目录 `artifacts/read-publication-capacity/before.log`。

现在普通文件打开及属性检查直接执行，保留同资源句柄共享、检查互斥、文件引用和取消处理；`publishBlocks` 继续从预留后到合并、校验、同步及正式提交持有原额度。没有新增读取池、配置或优先级机制，`MaxLocalValidations` 名称、默认值与发布限制保持不变。现行规则见[本地资源契约](../download-resource-design.md#6-本地资源管理的存储与外部契约)；此前开发记录中普通读取或日期型 If-Range 使用 `localChecks` 的描述只适用于历史实现。

- 原四个 HTTP 场景连续两轮通过；冷 GET 在额度仍占满时交付全部字节，正式文件尚不存在，释放名额后后台校验并发布成功。旧的“普通打开应等待额度”断言改为等待检查互斥时响应取消，并确认后续调用可重试。结果在 `after.log`。
- 读取、句柄共享和释放、校验取消与失败、发布预留和复核、独立发布期限及零预算的 27 项顶层回归通过（10.935 秒，无 skip）；缓存包 `go vet` 通过。结果在 `regression.log`、`vet.log`。
- Go 1.27.3、GCC 16.2.0 下，8 项读取／句柄生命周期与发布额度的定向 Windows race 测试在普通用户权限下通过（72.012 秒，无 skip），结果在 `race-native.log`；相关 Go 文件格式和 `git diff --check` 通过。

本轮检查使用真实文件及受控回环上游，从 `ServeHTTP` 验证阻塞与交付边界。未启动 VRC、修改 hosts、替换运行实例或执行 commit／push，无需新增 VRC 专属待验项。

## 移除只被测试调用的本地扫描链

移除前核对所有跟踪 Go 源码：`LocalChecker`、`LocalReceipt`、`CheckLocal`／`CheckLocalReceipt` 和 `ReuseLocalSong` 均无生产调用；强制哈希仅由 `TestConcurrentFullScanChecksSharedVideoOnce` 触发。生产读取调用 `validateLocalFile` 时固定传入 `force=false`，只检查普通文件及属性。本轮定位的是维护路径中重复的文件检查。

删除 `inspect.go`、扫描状态与回执、强制哈希及其专用测试。普通文件检查收回 `verifiedFile`，继续保留共享句柄、独立读取位置、取消与最后引用释放；下载发布和导入的 MD5 校验保持原流程。同进程检查锁原本用于协调独立扫描器；生产读取已持有资源引用，删除由 `beginVideoRemovalLocked` 预留，离线删除另有独占存储锁，因此一起移除这套扫描锁及其删除保护分支。发布额度 `localChecks`、库存扫描和正式资源引用继续沿用现有机制。现行接口见[本地资源管理](../download-resource-design.md#6-本地资源管理接口与所有权)。

保留并迁移 `TestPublishedFileNeedsNoPlaybackHash` 至 `verified_test.go`；删除保护测试只移除对旧扫描锁的断言，继续验证活动引用、使用保护、删除预留和存储独占。此前记录中的 force checker、独立校验锁及 `verification_store_test.go` 只适用于移除前实现，历史结果不改写。

- 全部 `cmd`／`internal` 包 `go vet` 通过；移除后所有跟踪 Go 源码无旧扫描符号残留，gofmt 与 `git diff --check` 通过。
- 缓存与 Console 整包普通回归通过（分别 179.269／164.026 秒），使用普通用户权限执行以避开已记录的 Windows 沙箱文件操作限制。
- 9 项顶层定向 Windows race 检查通过（88.119 秒，无 skip），覆盖句柄共享／释放／路径替换、取消、删除保护、跨重启不可变文件复用，以及发布额度占满时本地 GET／Range／HEAD 和冷 GET 的交付。

原始引用核对、移除前基线和普通／race 回归日志保存在忽略目录 `artifacts/legacy-local-scan-cleanup/`；vet 无诊断输出。测量对象为开发夹具，真实慢盘与 VRC 播放性能未采集；本轮未启动游戏、修改 hosts、替换运行实例或执行 commit／push。

## 2026-11-13：分离来源 need-by 与实际读取等待

`d4152f81` 设计的第一步已落实：ReadRequests 只贡献 Blocking 和独立 WaitSince，不再改写来源 ReadyBy。调度截止、TaskDeadline 和响应头预算沿用来源整合后的 ReadyBy + 30 秒；无有限来源的读取不制造有限截止。调度事件增加 `wait_since`，只读调度观测分别保留 WaitSince 与 Deadline，不改变持久化、配置或等待排序。

- 修复前，新增 T+60 need-by／T+5 实际读取的回归复现 T+35 提前截止；无有限 need-by 的等待也在 30 秒后被错误拒绝登记。原始失败保留在 `artifacts/download-handoff/clock-before.log`。
- 修复后，前者 T+5 立即突破软额度启动、T+35 继续、T+90 截止；后者直到最后读者撤销才取消。多读者等待时间、独立撤销、普通缓增和下次唤醒断言同时更新，旧等待混合时钟断言已替换。
- 调度器整包通过；缓存包读取与响应头备用预算定向回归、两包 vet 通过。结果在同目录 `clock-package.log`、`clock-after.log`、`clock-vet.log`。后续 GET 截止隔离和统一交接尚未由本步证明。

## 2026-11-13：统一交接运行语义

GET 客户端关闭及队首退出均继承原 N、固定 E+2 秒，所有交接投影使用 WindowClosed。来源切换原子转移既有引用；已在途 Run 可以完成，有界内部重试不变；释放额度后不能单凭交接启动排队块。独立来源可以立即接手，撤销后仍按剩余交接及其固定期限处理。

受控真实调度器回路先复现旧平移及开放准入（`artifacts/download-handoff/handoff-before.log`），修复后两种退出均通过运行／排队／完成释放／独立接手／到期取消检查。完整未消费范围、Readable、冻结退出时刻、重复回调、混合来源、使用容量和手动顺序定向回归通过（`handoff-after.log`、`handoff-capacity.log`）。旧 GET 覆盖扫描、plannedNeed.source 及不再使用的 handoff 枚举删除；闭准入贡献的通用整合同时处理过期下载资格，保护依据独立保留。后续 GET 截止及 15 秒交接仍另行验证，未据本步宣称游戏问题已修复。

## 2026-11-13：GET 截止隔离、未来交接与收尾验证

完成设计提交 `d4152f81`：块截止只结束剩余范围包含该块、且自身 N+30 秒已到的附着 GET。需求管理冻结真实 E，原子撤销来源并将未交付且原 N>E 的范围转为 E+15 秒交接；普通交接仍为 E+2 秒，均保留原 N、关闭普通启动资格。协调器在登记拒绝和块完成反馈处重算，保留其他合法执行；其他真实错误继续采用原共享传播。GET 请求结果与资源结果分别记录。

| 设计要求 | 已验证的行为与入口 |
| --- | --- |
| 两种时钟及预算 | 调度器的 T+60／T+5 回路在 T+90 截止，无有限 N 不从等待制造截止；实际 Read 不缩短响应头候选预算，事件和观察区分 WaitSince／ReadyBy。见 reads_test、observation_test、attempt_timeout_test。 |
| 统一交接与容量 | 客户端和队首原 N、固定 E+2 秒；在途继续、排队不启动、完成释放 active、独立来源立即接手。完整未消费引用含可读块，4096／2867 唯一块容量及保护不另设豁免。见 usage_plan_test、block_demands_test、demand_capacity_test。 |
| 截止资格及固定 E | 多 GET 分别按范围、自身时钟、所附 flight 选择；唯一 GET 的部分交付、N<E、N=E、N>E、未启动和已可读范围；E+15 秒停止无其他依据的执行。通知延迟后仍按原 E 筛选，重放和新 GET 不续期，到期保留独立来源。见 download_expiry_test。 |
| 真实 GET 与在途复用 | ServeHTTP 真实登记后在来源输入边界预置已等待的时钟，由真实调度计时触发 504 和 expired 请求历史。另一块已传部分字节时保持同一次 Run，新 GET 共享；等待闭准入更新事件后，同一 Run 可执行有界正文重试。见 download_expiry_continuation_test。真实播放器自动重连按游戏侧请求与恢复记录确认。 |
| 清理与其他错误 | GET 退出与 flight 完成同时可见时保留来源原因；手动来源在旧响应清理完成后，于同一协调器重新执行过期块并发布。取消、队列自身截止、上游终止及请求历史回归保留。见 download_expiry_test、scheduled_cancel_test、request_outcome_test。 |
| 旧特判清理 | 删除 GET 覆盖扫描、plannedNeed.source、失效来源枚举及 N+2 秒平移。交接整合和执行不按来源、退出理由或普通／新交接区分，通用 WindowClosed、有效期、截止和资源保护继续各司其职。 |

重复检查还发现：来源已取消而 Read 等待的异步撤销未完成时，旧等待偶尔会触发一次新 HTTP。`expiry-boundaries.log` 保留该失败；新增受控注册／清理闸门确定性复现于 `canceled-wait-before.log`。ReadRequests.Wait 现在接收实际读者上下文，登记、Requested、调度合入与观察直接过滤已取消的等待；读取结束仍走原可重复清理，不增加 GET 或交接分支。取消窗口及截止前无上游工作的检查连续十轮通过（`canceled-wait-after.log`）。

最终检查使用 Go 1.27.3、Windows amd64，测试、vet 和构建均经过依赖补丁入口；Go 测试使用隔离临时目录包装器。原始输出位于忽略目录 `artifacts/download-handoff/`：

- 调度器及缓存最终整包通过，缓存 172.304 秒（`packages-final.log`）；`cmd/...`、`internal/...` 全部 vet 及 `no_easytier` 桌面构建通过（`vet-final.log`、`build.log`），构建产物未启动。
- 定向缓存 Windows race 通过，105.271 秒（`race-final.log` 的缓存包结果）；修正新增事件断言的同步后，整个调度器 race 通过，1.241 秒（`race-scheduler-final.log`）。首次交接集合和后续事件切片的两处新增夹具同步失败分别保留在 `race.log`、`race-final.log`，未改产品逻辑规避 race。
- 真实 GET／闭准入 Run 内重试回路连续三轮通过（`continuation-http-final.log`）；新响应头预算及 E+15 停止检查通过（`expiry-budget-lease.log`）。
- Console 块事件与预览回归最终通过，2.416 秒（`console-final.log`）。首次沙箱的 terms 原子替换报 handle invalid（`console.log`），未修改代码绕过；同一检查在普通用户环境通过（`console-native.log`），上下文接口迁移后再经相同环境复验。

现行规则与导航已同步，原待实施章节迁入现行条款，不维护并行方案；已知旧参数和旧游戏结果保持历史边界。游戏中的续读、刷新后音画及黑屏恢复仍待实测，合并到既有 LA-040 并暂缓；未启动 VRC、改 hosts、替换运行实例或 push，不据开发回归宣称朋友的故障已解决。

## 2026-11-13：准入前重新核实读取存活

审查补充发现：上节的上下文过滤覆盖登记和需求刷新，但读取在排队后、执行准入前取消时，`dispatch` 仍可能沿用缓存的 Blocking。此时异步撤销尚未到达，只有闭准入交接的任务也会开始新 Run。新增 `TestCanceledReadBeforeAdmissionDoesNotStartClosedTask`，利用已有 queued 事件同步取消读取，延后等待撤销；“读取先于任务”和“已有任务再读取”两种时序在原实现均复现 `Run=1`，预期为 0。原失败保留在忽略目录 `artifacts/download-handoff/admission-before.log`。

调度器现在在准入前按读取自身的上下文重新确认 Blocking。若最后一个有效读取已取消，就复用现有 refresh 按剩余需求重算，并重新选择任务；闭准入交接继续保留，有独立有效来源时仍可正常启动。不增加来源特判、状态或清理通道，也不取消已准入的合法执行。现行规则同步到[实际缺块读取](../download-resource-design.md#3-get-读取与急需信息)。

- 新回归的两种时序均通过，并确认原交接任务可被后续独立来源启动，无需等待已取消读取的异步清理（`admission-after.log`）。
- 调度器与缓存的读取、Blocking、闭准入、截止、未来交接及取消定向回归通过，缓存包 13.093 秒；包含真实 GET／在途复用和 Run 内正文重试回路（`admission-regression.log`）。
- 调度器整包 Windows race 通过，1.243 秒（`admission-race.log`）；调度器与缓存两包 vet 通过，无诊断输出（`admission-vet.log`）。以上 Go 检查均经隔离临时目录及依赖补丁入口执行。

此前失败和修复结果按各自覆盖的取消时点保留；本次只补准入前取消的缺口。没有新增 VRC 待验项。

## 2026-11-15：需求直接汇总与消费范围内的保护更新

基线为 `8f993095`。通过实际 `getConsumption.accept` 路径复现：每消费一个块，都在 `Server.mu` 下重建同资源剩余块的来源 map、blockUse 和保护时刻 map。新增 `BenchmarkGETConsumptionByResourceSize`，一次操作逐块消费完整资源，块大小为默认 1 MiB；登记和退出不计时，不进行文件或网络 I/O。先仅删除中间投影，再测量消费范围内重算，保留两个阶段的结果：

| 资源大小 | 基线累计分配 | 仅直接汇总 | 最终消费范围更新 |
| ---: | ---: | ---: | ---: |
| 50 MiB | 2,023,064 B／4,425 次 | 115,752 B／235 次 | 0 B／0 次 |
| 500 MiB | 211,980,384 B／388,653 次 | 14,992,136 B／5,698 次 | 0 B／0 次 |
| 2 GiB | 3,615,424,312 B／6,378,454 次 | 271,770,880 B／37,029 次 | 0 B／0 次 |

表中三阶段均使用 `-benchmem -benchtime=1x -count=1`，原始输出在忽略目录 `artifacts/consumption-locality/benchmark-{before,direct-aggregation,after-single}.log`。直接汇总显著减少分配，但仍展开剩余后缀；同一资源从 32 块增长到 128 块的分配增长回归在基线失败（2,035／27,498 次），直接汇总后仍失败（154／1,011 次），因此进一步收窄计算范围。失败分别保留在 `allocations-before.log` 和 `direct-aggregation-tests.log`。

最终实现由 `visitUseLocked` 统一解释 GET、队列、交接及空闲队列窗口，下载计划直接汇总为所需的 blockUse，保护直接汇总最早有限使用时刻；只有按需观测创建每块来源 map。HTTP 消费只报告新的块位置，需求层集中释放已交付范围的引用、重算该范围内独立来源的保护，再沿统一流程处理到期交接和资源通知。保护清理遍历变化范围或已有记录中较小的一侧，单块推进不扫描整资源保护表。不缓存逐块投影，不增加来源状态或改变调度 interface、来源生命周期、原时钟及最后引用尾期规则；现行依据见 [需求整合](../download-resource-design.md#1-实时块需求的整合与动态维护)。

Go 1.27.3、Windows amd64、Ryzen 7 9850X3D；Go 检查均使用临时目录与依赖补丁入口。复跑示例：

```powershell
./scripts/with-test-temp.ps1 node scripts/go-patches.mjs test -tags=no_easytier ./internal/cacheproxy -run '^$' -bench '^BenchmarkGETConsumption(ByResourceSize|WithUnrelatedUsage)$' -benchmem -benchtime=100ms -count=3
```

- 最终三轮基准中，50／500／2048 MiB 完整消费分别为约 11.3～11.5／114～170／488～679 微秒，均报告 0 allocs/op，少量运行时分配噪声为 0～3 B/op（`benchmark-after.log`）。无关资源从 0 增至 4,000 块仍为 8 B／1 次分配，约 0.30～0.34 微秒；该旧基准包含少量夹具恢复。
- 分配增长回归通过：包含登记和退出的完整生命周期，32／128 块分别为 45／57 次分配。新增行为回归确认，一次交付多个块后只剩远期或无时限来源时，没有额外尾期，独立时钟和未交付后缀的保护保留；既有实际接受字节、来源共享及资源／容量通知回归同时通过（`consumption-final.log`）。
- 缓存与调度整包普通回归通过（195.190／0.329 秒，`packages.log`），覆盖真实 HTTP、不同块尺寸、队列计时、容量、来源退出与观测；修改文件 gofmt 和 `git diff --check` 通过。
- 缓存与调度两包 vet 通过；GCC 16.2.0 下，消费、共享、保护、交接、截止及观测的定向 Windows race 通过（53.763 秒，`race.log`）。文件相关整包与 race 使用普通用户环境，沿用仓库已确认的沙箱限制处理方式。

累计分配不是峰值内存。基准只测消费状态推进，未包含被唤醒的下载协调器、完整 HTTP 传输或后台回收工作。没有新增游戏专属验收项；本轮未启动 VRC、修改 hosts 或运行配置，未执行 commit／push。

## 2026-11-16：GET 截止交接统一为 2 秒

GET 因块截止退出后的交接由 E+15 秒缩短为 E+2 秒，与客户端关闭及队首退出共用 `handoffGrace`。未交付且原 N>E 的范围筛选、原 need-by、闭准入、固定退出时刻及独立来源共享规则保持不变。现行规则见 [canonical 交接规则](../download-resource-design.md#常规播放交接与同块需求重新接入)；此前 15 秒策略的实机报告及开发记录仅证明当时构建，继续保留。

通过现有 `testing/synctest` 检查到期前 1 纳秒仍保留执行、E+2 秒释放无其他需求的执行，以及延迟收集退出时仍按原 E 筛选和计时、新 GET 不续长旧交接。真实 HTTP 回路覆盖合法在途块复用和同一 Run 内的正文重试。

- 经临时目录与依赖补丁入口，缓存包的截止、交接、来源撤销、读取等待及本地保护定向回归通过（4.499 秒）；命令为 `test -tags=no_easytier ./internal/cacheproxy ./internal/blocksched -run 'Test.*(DownloadExpiry|ExpiredGET|ExpiredHandoff|Handoff|GETWithdrawal|ReadWaitDoesNotChangeUsage)' -count=1 -v`，调度包没有匹配用例，不计为调度包回归通过。
- 缓存与调度两包 vet、修改文件 gofmt 和差异检查通过。日志位于忽略目录 `artifacts/handoff-two-seconds/{tests,vet}.log`。

本轮未运行 VRC，不据自动检查宣称 2 秒交接改善真实播放或保证播放器在此期间重连；没有新增必须依赖游戏验证的场景。

## 2026-11-18：截止退出复用完整剩余范围交接

客户端关闭 GET 与 GET 因块截止退出共用同一交接分支，删除截止退出的 `N > E` 范围筛选及前缀单独释放。全部未交付范围（包括部分交付块及已可读块）原子转移到固定 E+2 秒交接，保留原 need-by 和闭准入；正常完成及其他错误的退出规则保持不变。现行规则见 [canonical 交接规则](../download-resource-design.md#常规播放交接与同块需求重新接入)。此前章节中的未来范围筛选和相关测试名称仅适用于当时实现，失败与实测记录继续保留。

本次简化接受有界的保留差异：need-by 已过而下载截止尚未到的在途块也可继续，最多到原下载截止或交接到期；已经截止的块不恢复下载。原来立即释放的使用引用现在保留到交接结束，最后引用结束后再开始配置的本地延续保护。没有新增配置、计时器、状态或独立重试机制。

在修改产品实现前，更新的完整剩余范围、无未来块保护及延迟退出三项回归均在旧筛选逻辑下失败，日志为忽略目录 `artifacts/handoff-full-range/before.log`。修复后的定向回归覆盖：

- 已交付前缀不重新加入，部分交付块保留；N 在 E 之前、等于 E 和之后的未交付范围使用同一规则，已可读块仍持有使用引用。
- 原 E+2 秒到期、重复退出不续期、延迟处理不改计时；新 GET、队列和手动来源独立保留，闭准入不启动剩余排队块。
- 已过下载截止的交接仅保留使用与保护；仍合法的在途块可继续，E+1 秒到达原下载截止的执行不会被交接延长到 E+2 秒；本地保护尾期从最后引用的固定结束时刻起算。
- 受控 HTTP 同时覆盖 need-by 已过和仍在未来的块，验证新 GET 复用原有部分下载、同一次 Run 内的有界正文重试及 GET 失败记录独立于资源完成结果。

Go 1.27.3、Windows amd64；全部 Go 检查沿用临时目录及依赖补丁入口。缓存／调度定向回归通过（6.792／0.173 秒，`directed.log`），完整两包回归通过（199.007／0.173 秒，`packages.log`），两包 vet 通过（`vet.log`）。GCC 16.2.0 下，截止、交接、读取取消及本地保护的定向 Windows race 通过（60.347／1.124 秒，`race.log`）。文件相关整包及 race 使用普通用户环境，沿用已确认的 Windows 沙箱限制处理方式；修改文件 gofmt 与 `git diff --check` 通过。

本轮不测量性能或实际播放器重连收益，未启动游戏、修改 hosts 或替换运行实例；无需新增游戏专属验收项。

## 2026-11-18 来源截止与共享块执行

先前记录中由调度器在最早 N+30 秒终止整块执行的规则，已由[按来源判断截止](../download-resource-design.md#单次尝试超时与下载延续截止)取代。需求集合按各来源剩余范围内的首个缺块安排下次检查，多个 GET 同时到期时先撤销整批，再按更新后的队列时钟计算。调度器发布动态 need-by，下载执行层管理线路、响应头预算和正文重试。

- [共享 Range 回归](../../internal/cacheproxy/download_expiry_test.go)让上游先返回一个字节，在 B 已登记后触发 A 自己的截止。A 收到过期结果，B 从同一响应读到完整内容，上游请求总数为一。另覆盖已可读前缀、全部剩余块可读、交接只剩保护以及最后一份执行依据到期。
- [线路时序](../../internal/cacheproxy/attempt_timeout_test.go)覆盖最后一条线路在最早来源截止后收到响应头。另用[三条线路](../../internal/upstreamrequest/attempts_test.go)验证每次有备用线路时读取最新估算，最后一次可用完整的单次请求时间。
- Windows 原生环境通过 cacheproxy、blocksched、upstreamrequest 三个包的完整测试，截止与共享执行的定向竞态检查、upstreamrequest 整包竞态检查及 cmd、internal 的 vet 均通过。早期沙箱运行碰到文件链接权限及 ThreadSanitizer 地址恢复限制，原生日志与早期尝试保留在工作区忽略目录的 `artifacts/source-deadline-*`。

这些检查使用受控上游和本地存储。真实播放器在 A 收到超时后的重连、播放进度和卡顿仍由现有 LA-040 覆盖，本轮没有实机结论或性能测量。

收尾回归覆盖了 GET 登记到挂接之间、旧地址失败后等待新地址、来源截止时排队块恰好取得额度三个时序。未挂接 GET 的过期缺块无法为后续块开工；旧 GET 保留超时结果，新 GET 使用自己的预计时间；计划尚待重算时，上游请求数为零。受控 HTTP 地址替换用例同时核对 504 和替换地址的请求数。[来源与准入测试](../../internal/cacheproxy/download_expiry_test.go) · [地址重试测试](../../internal/cacheproxy/address_sources_test.go)

时间轴的 need-by 和“需求截止”从同一来源快照取得。后端回归保留一份时间不同的调度器计划，用于检查详情的两个时间仍然匹配。34 项 Chromium 时间轴用例通过，包含图例和块详情的文案断言。[快照测试](../../internal/cacheproxy/block_observation_test.go) · [浏览器测试](../../webui/e2e/block-timeline.spec.ts)

整包复验曾在 `TestPlaybackDeadlinesStayAtRequestArrival` 发现旧夹具跨过首个缺块截止后仍要求后续块入计划。夹具现让首块在截止前可读，继续核对后续块按原请求到达时刻定位。首块持续缺失的分支由跨块准入用例覆盖。该次失败与复验日志均保存在工作区忽略目录 `artifacts/source-finish-*`。

随后把替换地址查询保持在阻塞状态，复现了旧下载退出后 GET 一直等到查询返回的问题。修复后，查询仍挂起时 GET 已返回 504，剩余范围进入交接，共享查询继续运行。虚拟时钟还验证了首块先变为可读时，等待会延续到下一个缺块的截止。[地址重试测试](../../internal/cacheproxy/address_sources_test.go) · [缺块时序测试](../../internal/cacheproxy/download_expiry_test.go)

在 `ce8ac59b` 的回归中，最后一次 Range 失败和 A 的截止同时可见时，下载收尾额外重评，A 按截止退出，B 保留共享下载的上游错误。本地存储失败照常传递。该优先规则已由[来源截止与共享失败规则](../download-resource-design.md#单次尝试超时与下载延续截止)替代。现行[同时失败测试](../../internal/cacheproxy/download_expiry_test.go)覆盖共享失败先被处理、两个来源仍有效的情形。

跨会话换址回归让 B 在 A 的截止前发布同一文件，A 的地址查询在截止后才返回。修复前 A 依据旧会话的缺块记录返回 504。修复后 A 从正式缓存读到完整内容并返回 200，没有重复回源或交接。只写入首个临时块时，A 按下一个缺块的截止退出。[HTTP 换址回归](../../internal/cacheproxy/address_sources_test.go) · [临时块时序回归](../../internal/cacheproxy/download_expiry_test.go)

截止重评回归在需求集合等锁期间让截止到达，确认首块仍缺失，再放行上游正文。完整块写入后才允许重评，原 GET 随后读到完整正文，交接数为零。持续缺块时按期退出，以及 A 退出后 B 继续原下载，沿用既有用例。[重评与共享下载回归](../../internal/cacheproxy/download_expiry_test.go) · [持续缺块的换址回归](../../internal/cacheproxy/address_sources_test.go)

## 2026-11-18 正式播放与 GET 入口

受控 HTTP 回归验证非 owner 的过期缺块请求连续收到带 `no-store` 的 504，需求集合没有新增 GET。用例覆盖 8 KiB 回退边界、Range 是否跨块，以及 owner 首块持续缺失时客户端先收到 206。虚拟时钟覆盖逐块释放、自然结束和新播放替换旧播放。首次 GET 前，开播只留下未来块引用；携带可用地址的 owner GET 可取得请求字节。已有 GET 退出并跨过两秒交接期后，后续块仍能完成下载。[Range 与生命周期回归](../../internal/cacheproxy/formal_range_test.go) · [响应头与日志监听回归](../../internal/cacheproxy/formal_playback_test.go)

用产品解析器和播放时间线回放 207 份历史日志，逐行模拟在事件发生两秒后送达。8,707 条开播、11,802 条同步中，有 11,623 条同步在该行处理后具有匹配时刻和目标进度的播放锚点。2,156 次重置后均已清空锚点和角色。真实播放器收到 504 后如何选取下一段，以及 owner 收到 206 后持续断流对房间的影响，留在 LA-040。[时间线回归](../../internal/vrclog/timeline_test.go) · [实机台账](../live-acceptance-backlog.md)

普通 Windows 用户环境下 cacheproxy 整包通过，正式播放相关的 cacheproxy 和 vrclog 定向 race 通过。WebUI 类型与嵌入产物检查、Chromium 时间轴来源显示用例通过。早期沙箱运行遇到文件链接、重命名和 ThreadSanitizer 地址恢复限制，缓存复用用例也曾得到 502，原生整包复跑通过。首次定向 race 发现新测试读取定时器状态时缺锁，修正断言的持锁范围后复跑通过。[缓存复用既有记录](../validation-followups.md)

### 审查后的补充验证

同一过期缺块，带歌曲 ID 的 NSPlayer Range 在 If-Match 强匹配时收到 504，弱匹配时收到 412；If-None-Match 弱匹配时收到 304。三种结果都在登记 GET 前返回。无歌曲身份的共享媒体直链仍取得 206 和请求字节。旧地址短写时，owner 收到 206 后可在首字节前从同版本备用地址取得原范围的最后 16 字节。换址四轮通过，覆盖日期 If-Range、版本变化和已交付部分正文的情形。[准入回归](../../internal/cacheproxy/formal_range_test.go) · [换源回归](../../internal/cacheproxy/song_load_test.go)

11 月 19 日收回按数据库提交或后续 GET 补建正式来源的行为。冷启动用例先在缺资料时开播，补齐目录后请求未缓存的首字节，收到 206；GET 结束及空轮询后仍没有正式来源。下一条有效同步才按新锚点取得未来块引用。容量不足期间的屏蔽复查、按校正时间到期、交接与正式引用延迟释放、各来源独立截止均有回归。[元数据与容量](../../internal/cacheproxy/formal_playback_test.go) · [到期与保护](../../internal/cacheproxy/formal_range_test.go) · [块快照](../../internal/cacheproxy/block_observation_test.go)

补充回放使用 208 份历史日志，含 8,783 条开播和 11,862 条同步。其中 11,683 条同步在处理该行后得到匹配的时刻和进度，2,165 次重置均清空角色和锚点。回归保留曾导致串歌或误清角色的事件顺序，包含旧歌迟到结束及同秒角色确认。另用未来时间戳后紧接正常开播、日志文件暂时不可读后恢复并退出，覆盖读取异常。网关停止和启动回滚会撤销正式来源，手动来源仍有效。[时间线](../../internal/vrclog/timeline_test.go) · [读取与播放](../../internal/cacheproxy/formal_playback_test.go) · [网关启停](../../internal/console/queue_cdn_test.go)

11 月 19 日收回 GET 补建后，Windows 缓存和日志整包、正式播放定向竞态检查、vet 与桌面构建均通过。此前一次整包合跑中缓存包失败，单独复跑通过，首次失败未归因。首轮编译漏引入 context，另一次竞态检查发现容量到期测试读取状态时缺锁，修复后均复验通过。Chromium 的来源展示与固定截止沿用此前通过的结果。真实缺块时的播放器重载和房间进度继续沿用 [LA-040](../live-acceptance-backlog.md)。

收回日志主动回源后，首个 GET 前的块引用、跨两秒交接的下载和迟到匿名停播的角色回归连续两轮通过，相关竞态检查通过。缓存整包首轮在 512 KiB 块大小的发布测试中记录到零个调度样本；同一工作区单项连续六轮及缓存整包复跑通过，样本缺失原因未确认。

独立角色日志确认跟随者后，用同一缺块 Range 检查两次准入。首次同步前撤销目录起点和正式引用，GET 放行；随后匿名同步关联到该曲，同一 Range 才命中过期判断。另两项回归覆盖满额时向后同步保留原有未来块，以及自然播完后下一条同曲同步重新绑定当前版本。三项均在修复前复现，修复后通过。[准入与版本绑定](../../internal/cacheproxy/formal_playback_test.go) · [容量与引用](../../internal/cacheproxy/formal_range_test.go)

收窄后，容量回归分别从零个和两个已持有块出发。释放容量并空轮询，引用数保持原值；屏蔽后同步，房间时钟仍校正，已有块继续持有；解除屏蔽后再同步，才取得缺少的未来块。日志回归覆盖迟到开播的角色一致、缺省及冲突，以及同秒匿名同步在歌曲关联建立前后的差别。上文历史回放的总数未单独统计同秒回配。[容量回归](../../internal/cacheproxy/formal_playback_test.go) · [时间线回归](../../internal/vrclog/timeline_test.go)

首次准入被屏蔽时，回归在同曲下更换媒体映射并解除屏蔽，下一次同步只给新版本登记块引用。目录时长恰好 24 小时可建立正式时钟，超出可表示范围的时长仍不能建立。两项均在修复前复现。另以独立换源用例验证 owner 已收到 200 后，同版本文件发布，日期型 If-Range 匹配新文件时仍交付先前承诺的整份正文。[版本与时长](../../internal/cacheproxy/formal_playback_test.go) · [换源与正文](../../internal/cacheproxy/song_load_test.go)

片尾校正保留两种事件顺序，均先由路由确认歌曲，随后使用匿名同步。对 100 秒歌曲，第一次轮询同步到恰好 100 秒，当场检查旧来源和块引用均已释放，再在下一次轮询校正到 0.16 秒。另一种在同一批日志内先同步到 100.3 秒，再校正到 0.16 秒，并检查恢复的引用属于当前映射的新版本。只检查分批校正会漏掉一种回归：批处理若只采用最后的位置，就会跳过片尾释放，沿用旧版本。自然播完由虚拟时钟验证绑定和引用一并释放。[片尾校正](../../internal/cacheproxy/formal_playback_test.go) · [自然结束](../../internal/cacheproxy/formal_range_test.go)

同步只使用路由或开播提供的歌曲关联后，按相同的两秒送达假设复跑 208 份日志，11,862 条同步中仍有 11,683 条得到匹配时刻和目标进度的锚点。读取器回归使用真实临时文件，验证文件暂时移走时只报告读错，恢复后从上次偏移读取新增的同步行。[日志读取回归](../../internal/vrclog/playback_test.go)

具名开播迟到 5 秒时，先撤销旧锚点，随后准时到达的匿名同步使用新歌 ID 和同步目标。另一项回归先提供版本 A 和缺失的目录时长，再换成资料完整的 B。普通 GET 可读取 B，空轮询后仍没有正式来源，下一次同步才按 B 建立时钟。两项均在调整前复现。[迟到开播](../../internal/vrclog/timeline_test.go) · [资料补齐与换版](../../internal/cacheproxy/formal_playback_test.go)

曾以闸门阻止旧会话清理，对比 owner 的发头时机。试验分支能在闸门关闭时发出 `206`，放开后交付承诺的 32 字节。首次缓存竞态检查因 Windows 沙箱内 ThreadSanitizer 无法恢复地址而中止，普通用户环境连续两轮通过。该试验只验证了 HTTP 时序，未测出清理等待对 VRC 重载的影响。现行设计已收回这个分支，分别验证旧会话清理后 GET 能接续，以及 owner 已取得视频流时能在首块可读前收到响应头。[清理接续](../../internal/cacheproxy/flight_exit_test.go) · [首块等待](../../internal/cacheproxy/formal_playback_test.go)

## 2026-11-19 队列采用正式播放时钟

临时日志文件验证开播、同步校准和日志截断会更新队首时刻。虚拟时钟验证正式播放自然结束后队首随当前时间滚动，并在旧 GET 保持活跃时让同一次预下载等待正文 75 秒后完成。已准备歌曲的缺块重取沿用原队列成员和使用范围。定向测试及六项竞态检查通过，覆盖调度和保护通知、固定队首交接与退出。验证使用受控日志和 HTTP，未运行 VRC。[日志回归](../../internal/cacheproxy/formal_playback_test.go) · [队列计时回归](../../internal/cacheproxy/queue_timing_test.go) · [自动重取回归](../../internal/cacheproxy/queue_reentry_test.go)

普通 Windows 用户环境下，cacheproxy、blocksched、Console 和 vrclog 整包通过。沙箱首轮的 junction 创建及配置文件重命名失败，在普通用户环境复跑通过。

## 2026-12-27 普通块需求随来源撤销

虚拟时钟推进两小时后，远期队列块仍持有原需求，协调器一直等到离队通知才醒来并释放任务。另一个用例让交接在发布途中到期，确认迟到的更新也会撤销此前没有固定截止的需求。共享块上的短期贡献到期时，即使任务仍由另一份需求持有，等待方也会收到需求名额释放通知。这些时序通过了 Windows 竞态检查。[队列等待与交接](../../internal/cacheproxy/resource_changes_test.go) · [共享需求与容量](../../internal/blocksched/scheduler_test.go)

Windows 的 `cacheproxy` 与 `blocksched` 整包通过。缓存包在可创建测试数据库的独立临时目录运行，首轮在 `TestCompleteDownloadKeepsSnapshotWhileWaitingToPublish` 中看到一个尚未删除的完整临时块，第二轮整包通过。该用例在正式文件发布后立即检查目录，后台回收可仍在执行。改动前的 `fa35b45c` 单独复跑 50 次有 3 次在同一断言失败，另一批 200 次均通过。两个真实存储用例的单独竞态复测受 Windows 临时目录权限限制。[发布快照用例](../../internal/cacheproxy/publication_admission_test.go)
