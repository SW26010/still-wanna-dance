# 资源域名规则

资源加载、upstream channel、monitor、下载状态和测速记录以有效播放 API 响应中的实际域名区分，不以 CF/HKG 区分资源。

历史上确实观察到 `nya.xin.moe` 和 `play.udon.dance`，其 DNS、地址所属网络和 IP 地理位置也呈现过不同特点。这些只说明当时的网络观测；地理数据库还可能给出不同结果，Anycast 地址可由多个机房提供服务。这些域名仅标识当时返回的视频来源。旧界面与配置中的 CF/HKG 分别指播放接口参数 `node=cf` / `node=nya`。当前播放解析与监测固定只请求 `node=cf`，不提供入口选择，也不回退 HKG。CF 入口返回 `nya.xin.moe` 或其他合法域名仍可使用；这不是对实际 CDN 提供方的识别或保证。

当前资源集合不预置域名，也不限制为两个。Console 独立持有 `upstreamrequest.Resources`，汇总业务播放解析与统一上游检测返回的合法地址；同一来源新结果替换旧结果，默认 10 分钟有效，退出后拒绝迟到结果。它不需要候选提供者或 Monitor，代理同样适用。直连 Monitor 另外保留原有按候选汇总的观测集合与动态资源分组；无有效返回值时为空，同一域名每轮每个资源通道只检测一次，不改写 Host、路径或签名补齐线路。

域名语法、协议、视频路径、MD5 和大小仍须校验。客户端任意 Host、DNS 结果、历史 IP 和旧测速文件都不能建立当前资源成员关系。资源重定向须落在已确认集合中，且 MD5 与大小一致；不同接口返回相同域名是正常情况。

直连吞吐快照采用当前格式 2，只恢复明确标记 HTTP、带域名和通道身份的有效样本及测速冷却时间；旧 HTTPS 或未标记协议的样本丢弃，旧版本、旧 cf/hkg 节点键及无通道身份的聚合样本均不迁移，重新采样。历史样本不会恢复域名成员关系或健康状态。

新 hosts 接管仅添加 `api.udon.dance`，本地 HTTP 播放 API 直接返回缓存或上游视频，不要求预先知道资源域名。恢复仅处理当前 `# SWD managed` 标记的 API 映射，其他标记和历史资源映射原样保留。

<a id="仅接管-api-的假设与待验证边界"></a>

## 仅接管 API 的适用范围与验证

SWD 通过本地 HTTP 播放 API 直接提供视频，支持播放器后续读取、Range 和重请求。[实机验收](live-acceptance-backlog.md#分场景验收结果)覆盖冷播、复播、中途接入、拖动到未缓存位置后的恢复、队列交接和多人房进度追赶。外部自定义视频地址和原站 HTTPS 透传不经过本地 HTTP 视频缓存。

已有证据支持的历史链路是“游戏提供 API URL → 解析得到资源 URL → 播放器读取资源”。[实机请求记录](history/original-observed-behavior.md#房间与播放器链路)中存在向 `play.udon.dance/files/...` 发出的 Range 请求；[游戏事件记录](evidence/game-events-round2.txt)也记录了 API 到资源 URL 的解析。这些记录确认了游戏会请求资源 URL。判断一次新播放是否跳过 API、复用前次解析结果，需要关联该次播放的完整请求链。重载、切换和重试样本中多次出现 API 入口及解析日志；仅凭这些日志也不能确认每一次都实际发出了 API 网络请求。

接管范围由请求入口决定：直接发往外部资源地址的请求不经过本地 API。早期讨论过客户端跨次播放复用旧资源 URL 的可能性，但没有取得对应复现证据；它不是当前已知故障，也不构成恢复固定资源域名映射的依据。

自动化验证本地服务返回视频和处理 HEAD/Range 的能力；[2026-10-15](acceptance/live-acceptance-20261015-01.md)、[2026-10-19](acceptance/live-acceptance-20261019-01.md)记录冷／热播放，[2026-10-28](acceptance/live-acceptance-20261028-01.md)补齐中途接入、冷 Seek 恢复、队列交接及多人同步，[2026-11-13 非 owner 恢复](acceptance/live-acceptance-20261113-06.md)记录正文截止后重新供数并追上播放进度。具体构建与条件以各报告为准。世界播放器的时间轴、解码和按钮状态由世界／播放器控制，相关观察与 SWD 的 HTTP 供数结果分别记录。

### 房间 CDN 选项与播放入口

**Auto、CF、HKG 共用一个域名，切换这三项无需调整 hosts。** [房间路由记录](history/original-cdn-routing.md#房间-ui-实际映射)中，三项都请求 `http://api.udon.dance/Api/Songs/play`，区别是 Auto 省略 `node`，CF 带 `node=cf`，HKG 带 `node=nya`。请求进入 SWD 后，缺少本地视频时按[统一回源规则](console.md#统一回源选路)取数。

**经向 WannaDance 相关人员确认，SHA 节点已停止维护。** 这个旧入口直接使用 IP 地址。[游戏日志](evidence/game-events-round2.txt#L26-L31)显示，选中 SHA 后，房间脚本把播放地址改写为 `https://<IP>:51886/Api/Songs/play?id=…`，再交给播放器。播放器直接连接指定的 IP 和端口，无须解析 `api.udon.dance`。[Windows 的 hosts 文件](https://learn.microsoft.com/en-us/windows-server/networking/dns/queries-lookups)只提供主机名到 IP 地址的映射，无法将这类连接重定向到 SWD。

[2026 年 9 月 25 日的同曲实测](evidence/auto-sha-live-20260925.json)中，玩家用 Auto 重新加载 10271，命中当时的 StepStash 本地缓存。切到 SHA 后，游戏访问独立 IP 入口超时，期间本地网关收到 **0 次视频请求**。即使视频已经保存在本机，播放器也要先访问本地网关才能读到它。

## 来源与历史记录

来源许可与资源域名事实分别处理：许可规则统一来自 [playbacksource](../internal/playbacksource/source.go)，Monitor 和地址提供层共用；历史观测保留实际来源，不自动成为下载候选。详见[地址层职责](download-resource-design.md#播放地址提供与连接执行)。

历史验收文档、原始日志和测试夹具保留当时的名称、地址和结果，不能作为当前域名清单或固定节点映射。实网验收保留当次 API 返回的完整 URL，主动资源请求按[固定协议规则](upstream-channels.md#业务请求的协议策略)执行 HTTP；没有返回不同域名的同内容地址时，跨域验证明确跳过，不构造替代地址。

域名聚合与地址来源分别保存。每条有效 API 结果记录实际请求 API、原始 node 参数、歌曲 ID、API 通道身份（monitor 固定通道检查时）、完整返回 URL、域名、路径、观测时间和有效期。同一域名、同一 URL 被多个接口下发时仍保留全部来源；`node=cf` 返回 `nya.xin.moe` 就记录为该组合，绝不反推或改写 node。独立 Resources 与直连 Monitor 均提供 `ResourceSources(domain)` 内部查询，空域名查询全部，可按 Node、APIChannelID 或完整 ResourceURL 筛选，供内部来源追溯使用。

monitor 的资源结果通过 `sources` 提供来源列表，界面显示实际 API 与 node。完整 URL 保留原协议和参数，供内部业务追溯；状态 JSON 不输出带签名的资源 URL，也不将其持久化。来源与当前集合一起更新、失效和清理，旧吞吐记录不补造来源。

直连 Monitor 及其 Channel 在读取观测集合时检查来源 API 通道是否仍有效，退休来源立即剔除；应用的独立 Resources 按已验证响应的有效期和自身生命周期清理，不依赖直连候选。业务视频活动也归独立 Resources，直连 Monitor 只消费其暂停通知。跨域验收在缓存 HEAD 触发后台解析后，须等待资源 Host 实际被接受再读取 Range，等待有明确期限。
