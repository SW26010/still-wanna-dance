# SWD 的维护记录

[设计取舍](engineering-tradeoffs.md) · [开发与 CI](development.md) · [实机验收边界](live-acceptance-process.md)

## 已精简的设计

| 范围 | 变更 | 相关依据 |
| --- | --- | --- |
| 清单同步 | 统一到 HTTPS Udon，移除旧来源合并和主备裁决 | [清单与映射](song-catalog-design.md) · [上游职责](upstream-channels.md) |
| 直连视频块观测 | `138076a8` 删除自动采样分支。日常记录来自真实下载，主动诊断使用手动采样。代理保留空闲采样 | [采样规则](download-upstream-routing.md#视频块采样) · [直连与代理回归](../internal/console/resource_sampler_test.go) · [只保留业务记录的对照](validation/architecture-ablation.md#昨天最快的线路能保持多久) |
| 下载生命周期 | 移除暂停任务、无需求重接和半块恢复。交接沿用原截止，不能启动剩余块 | [下载契约](download-resource-design.md) · [交接回归](../internal/cacheproxy/usage_plan_test.go) |
| 块内竞速 | 比较过旧路剩余时间预测和争用评分，最终采用普通块转为实际读取阻塞时最多加开一个合格备选 | [连续读取和带宽对照](validation/architecture-ablation.md#连续读取时的竞速代价) |

## 下载策略与行为回归

| 范围 | 现行实现 | 回归检查 |
| --- | --- | --- |
| 队列预取 | [调度器](../internal/blocksched/control.go)按准备窗口准入，随积压逐步扩容 | [长窗口下仍逐步扩容并遵守普通并发上限](../internal/blocksched/window_test.go#L356) |
| 队首退出 | [保留剩余范围的使用引用](../internal/cacheproxy/demand_capacity.go#L122) | [在途下载可以接手，交接不启动新块](../internal/cacheproxy/usage_plan_test.go#L14) |
| 直连首发 | [选路入口](../internal/cacheproxy/download_routes.go#L157)在发现候选后按最新需求派发 | [发现线路期间到达的读取影响首发](../internal/cacheproxy/route_policy_dispatch_test.go#L171) |
| 在途竞速 | [已有下载转为阻塞读取时允许一个备选](../internal/cacheproxy/block_race.go) | [原路或备选获胜、两路失败后重试、停止服务](../internal/cacheproxy/block_promotion_race_test.go#L278) |
| 线路探测 | [探测计划](../internal/upstreamstate/sampling.go)按业务维护结果，共用[抽样函数](../internal/upstreamrequest/probe_weights.go) | [跨业务提示只用于未知 IP](../internal/upstreamstate/catalog_sampling_test.go#L67)，[指定 IP 的手动采样不换路](../internal/cacheproxy/download_routes_test.go#L353) |

## 故障与回归

| 故障与复现 | 修复范围 | 保留下来的检查 |
| --- | --- | --- |
| 下载或采样收到 HTTP 响应，实际却没有交付合格内容 | `f7b1d88b` 统一记录交付失败，保留网络故障单独触发共享线路退避的规则 | [线路回归](../internal/cacheproxy/download_routes_test.go)覆盖两个入口、七种不合格响应及无效跳转，核对失败记录、退避与在途数 |
| 暂停真实目录枚举，给偏好修改 50 毫秒期限。旧实现在约 100 毫秒解除暂停后才返回超时 | 缩小决策锁范围，扫描期间仍接收库存变化。相同探针分别约 3.61 和 3.12 毫秒成功，扫描仍暂停 | [原失败、修复和一次 race 超时](validation/retention-scan-20261112.md) · [并发回归](../internal/cacheproxy/retention_concurrency_test.go) |
| 曲库只返回 50 首却构造全库，旧默认页分配约 26 万个对象 | 将普通筛选、排序、分页交给 SQLite，运行时复用现有库存。临时新旧实现核对 3,528 组结果，完成后移除旧实现 | [查询验证](validation/library-query-20261115.md) · [分配上限测试](../internal/cacheproxy/library_benchmark_test.go)防止整库构造回归，不把短基准时间写死 |
| 64 MiB 热缓存流读取反复开关同一块，分配 6,151 次 | 复用当前块句柄，流读取降至 204 次分配。另修复取消后 Seek 提前返回 500 的问题 | [分配、取消与响应检查](validation/block-read-reuse-20261113.md)。原基线另有 [If-Match 断言的时序问题](validation/range-entity-timing-20261113.md)，已单独修正 |
| 升级时迁移失败可能丢失偏好或请求历史 | 在真实 v8 到 v9 迁移各阶段注入错误，检查版本、数据、事务回滚、外键恢复和重试 | [冻结数据库与迁移测试](../internal/cacheproxy/storage_migration_test.go) · [迁移验证](validation/storage-v9-20261101.md)。夹具不覆盖真实断电 |

## 版本统计

<details>
<summary>五个版本的后端规模、模块变动和复算命令</summary>

按固定 Git 标签读取 `cmd/` 与 `internal/` 下的 Go 文本，按 `_test.go` 分组，计入注释和空行。范围不包含 WebUI、实验、构建脚本、外部依赖和数据文件。标签按版本排列，维护分支和候选版本可能并行开发。

| 标签 | 实现文件 | 实现行 | 测试文件 | 测试行 |
| --- | ---: | ---: | ---: | ---: |
| v1.2.3 | 305 | 39,619 | 495 | 84,751 |
| v1.5.0 | 314 | 42,333 | 497 | 89,731 |
| v1.6.0 | 320 | 44,763 | 499 | 92,383 |
| v1.6.3 | 322 | 44,814 | 500 | 92,553 |
| v1.7.0-rc.2 | 331 | 47,284 | 511 | 95,985 |

从 v1.2.3 到 v1.7.0-rc.2，后端实现净增 **7,665 行**（19.3%）。要判断维护压力集中在哪里，可以把两个快照之间的 168 次第一父链提交按目录拆开。每次相对第一父提交累计新增和删除，合入的分支只算一次。一笔提交可能同时修改多个目录。

| 非测试 Go 目录 | 触及提交数 | 累计新增 | 累计删除 | 净变化 |
| --- | ---: | ---: | ---: | ---: |
| `internal/cacheproxy` | 47 | 5,633 | 2,130 | +3,503 |
| `internal/console` | 49 | 2,647 | 963 | +1,684 |
| `internal/vrclog` | 12 | 913 | 197 | +716 |
| `internal/upstreamstate` | 8 | 808 | 669 | +139 |
| `internal/blocksched` | 7 | 411 | 256 | +155 |

`internal/cacheproxy` 占后端净增长的 45.7%。其中，文件名包含 `route` 或 `race` 的七个实现文件合计净增 2,062 行，涵盖选路、观测、采样、重试和竞速。

### 代表性提交的变更范围

| 提交与范围 | 实现文件 | 测试文件 | docs 下的 Markdown |
| --- | ---: | ---: | ---: |
| `138076a8` 取消直连视频块自动采样 | 4 | 2 | 3 |
| `310de851` 去掉探索下限，同时调整重试估价采样点数 | 1 | 2 | 2 |
| `874fd12c` 未知 IP 采样参考其他业务 | 8 | 3 | 2 |
| `aed2f8c4` 清单来源收敛 | 27 | 95 | 0 |

[快照和变更统计](evidence/design-review-20261220/maintenance.json)可在完整 Git 工作副本复算。

```powershell
python -B experiments/design-review/maintenance.py
git diff --numstat v1.2.3 v1.7.0-rc.2 -- 'internal/cacheproxy/*route*.go' 'internal/cacheproxy/*race*.go' ':(exclude)**/*_test.go'
```

</details>

## 定向复核

2026-12-21 在 `138076a8` 上复核了直连仅手动采样、代理空闲采样、交付失败归因、跨业务探索和队列交接。22 个顶层测试全部通过。首次隔离运行中，两项控制台测试在替换临时条款文件时遇到无效句柄，使用 Windows 系统临时目录重跑同组通过。[复核命令及实验范围](../experiments/design-review/README.md#现行行为复核)

<details>
<summary>2026-12-20 · v1.7.0-rc.2 · 两组共 30 个顶层测试通过，含首次失败记录和复跑命令</summary>

2026-12-20 在 Windows amd64、Go 1.27.3、`874fd12c` 上运行下列检查，关闭 Go 测试缓存。17 个顶层测试通过，覆盖曲库分配、保留互斥、交接、竞速、首发分布和线路历史恢复。

```powershell
node scripts/go-patches.mjs test -tags=no_easytier ./internal/cacheproxy -run '^Test(LibraryPageAllocationBound|RetentionReconciliationFailureDoesNotWaitForDecision|BlockRaceWaitsForAnEligibleIndependentMeasuredRoute|BlockingPromotionRacesWithinExistingDownload|ExpiredGETHandoffUsesEntireUnconsumedRangeAndFixedExpiry|DelayedExpiredGETHandoffKeepsFrozenExitAndIndependentGET|RoutePolicy.*)$' -count=1
```

首次在隔离环境中写回线路历史时，文件替换返回无效句柄，恢复测试失败。随后在普通 Windows 环境使用工作区临时目录时，竞速、曲库、保留测试创建夹具被拒。使用系统默认临时目录后，同组全部通过。未改测试条件或放宽断言。

该版本另有 13 个顶层测试在工作区隔离临时目录通过。它们直接约束上文的设计边界，包括队首退出后仍能读取准备好的块、后续块不提前启动、交接不启动剩余块、旧任务退出与新读者接入，以及只有未知线路使用跨业务提示。

```powershell
./scripts/with-test-temp.ps1 node scripts/go-patches.mjs test -tags=no_easytier ./internal/cacheproxy ./internal/blocksched ./internal/upstreamstate ./internal/upstreamrequest -run '^Test(UnifiedHandoffKeepsRunningWorkWithoutStartingRemainder|ZeroRetentionReusesExistingQueueVideoUntilHandoffExpires|QueueHeadDepartureKeepsPreparedBlockAndDefersLaterBlock|QueueHeadDepartureRetainsSuccessorSchedule|BlockQueueOrderAndFiniteHandoff|RemovingGETPreservesQueueDemand|ReadOnlyTaskSurvivesUsageWithdrawalAndStopsWithLastRead|ReadWaitDuringRetirementUsesFreshTaskAfterCleanup|ProbeWeightsCombineRelativeSpeeds|SparseProbeHintsPreserveExploration|ProbePlanBorrowsOnlyForUnknownIPs|VideoProbeSpeedsUseLatestFullBlockPerIP|SampleHintsRespectEligibilityAndEvidenceLifetime)$' -count=1
```

[完整预检](development.md#发布前本机-windows-完整预检)

</details>
