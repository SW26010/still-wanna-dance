# 日志排障与验收证据

原始日志文件是主要排障材料，可直接读取、搜索或交给 AI；程序或 WebUI 无法启动时仍可离线阅读。日志记录诊断信息，不承担业务状态恢复。设计取舍与本轮验证记录见[日志调整记录](logging-design.md)。

## 行格式与职责

新日志只写一份 UTF-8 结构化文本，一条记录占一个物理行。例如：

```text
2026-11-13T20:35:42.1234+08:00 [INFO] "HTTP 请求已完成" pid=1234 session_id=example event_name=request_finished request_id=42 status=206 bytes=1048576 outcome=completed
```

前三项固定为完整时间、方括号内的级别、简短中文摘要，不带 `time=`、`level=`、`msg=`。其后使用标准 `key=value`。消息及属性沿用 `slog.TextHandler` 的按需引用、转义及分组规则；换行、引号、控制字符不会打断记录边界，不输出实际终端色彩控制序列。自有事件保留原事件名作为 `event_name`，字段名和标识保持英文；系统与第三方错误保留原文。现有 `block_schedule` 的 `event` 仍表示调度子事件。

摘要说明这次发生的事情，可以按已有结果或原因区分。例如 `cache_task_finished` 区分任务完成、失败、取消、超时和未保留完整视频；本地复用同样可产生完成事件。同一事件在不同级别输出时，摘要与事实一致，不因级别变化机械改写。自动验收按 `event_name` 和必要字段判断，不匹配中文措辞。

文本保留字段内容供人和 AI 阅读，数值 `42` 和字符串 `"42"` 可显示为相同文本，数组可能表现为字符串。产品不维护字段类型表、日志 schema 或通用转换器。事件含义不变时保持标识稳定；确需调整关键约定时同步本项目消费者，不把每项诊断属性变成永久对外协议。

业务产出处负责摘要、稳定标识、结果及级别，沿用原有结果判定；不设置全局翻译表或事件注册框架。`internal/applog` 统一过滤级别、进程与会话身份、时间和排版；标准 `TextHandler` 负责属性编码、引用转义、分组和并发序列化，薄 Writer 只改行首三个受控前缀，不重写消息和业务字段。随 Go 升级复核定向格式测试，不将薄适配扩展成可配置排版器。文件 Writer 负责同步写入、轮转、清理和故障反馈，不反解析正文。

## 时间与精度

时间采用带偏移量的本地 RFC3339，布局为 `2006-01-02T15:04:05.0000Z07:00`。小数秒固定四位（100 微秒显示粒度），截断多余位数；实际测量精度取决于系统时钟。每条记录携带偏移量，无需依赖启动消息或文件头；零偏移可输出 `Z`。[RFC3339](https://www.rfc-editor.org/rfc/rfc3339#section-5.6) 允许可变位数小数秒，四位是本项目约定。

其他 `time.Time` 属性使用相同格式，零时间仍以 UTC 零值表示，保留未设置语义。`time.Duration`、`elapsed_ms`、`first_body_ns` 等时长和数值字段沿用各自单位及精度，不套用时间戳的截断规则。业务计时、数据库时间和文件修改时间不受影响。

## 分片、保留与升级

日志保存在当前配置实例的 `logs/`；路径隔离见[存储契约](storage.md)。按写入时的本地自然日命名，例如 `20261113.log`、`20261113-1.log`、`20261114.log`。

「设置 → 常规」中的「程序日志大小上限」接受至少 1 MiB 的整数，清空后保存使用默认的 20 MiB。保存后重启 SWD 生效。

当前实例的 `config.json` 通过 `logBudgetBytes` 保存整数字节数。例如 `"logBudgetBytes": 67108864` 表示 64 MiB。省略或设为 `null` 使用默认值。手动配置的非整 MiB 数值在界面中向下取整显示，保存其他设置时保留原字节数。预算无效时保留原配置和已有日志，程序继续启动，文件日志按[开关与级别](#开关与级别)处理。

- 跨日后的第一条记录触发新日期分片；不增加午夜定时器。写入以 1 MiB 为分片上限；下一条完整记录超限时递增序号，不跨文件拆分，单条超限沿用写入失败反馈。
- 重启只续写当前本地日期下最新、未满的文本片；同一天不同启动通过 `session_id` 区分。时间回拨后仍使用实际写入日期，排他创建、递增数值序号，避免覆盖旧内容，不沿用未来日期文件名。
- 启动、切换日期和新建分片时为当前片预留完整 1 MiB，再清理最旧文件；普通逐条写入不扫描目录。已有超限的普通日志按已写满处理，按实际大小计入保留预算。新文件按日期、数值序号排序，保护当前写入片，实际保留量可能略低于预算。
- 旧 UTC 时间分片（如 `20261103T000000Z[-序号].log`）和 beta4 的 `app.log`、`.1`～`.3` 保持原样，不转换、不追加新文本；继续计入预算，先按各自旧顺序清理，再清理新文本。新旧格式不混写同一文件，不以新旧名称的混合字典序或解析正文决定保留顺序。
- 未知名称文件保持原样，不读取、不清理、不计入受管理预算；关闭日志时不创建、追加或清理文件。

写入直接同步交给文件，无用户态异步队列。文件日志不可用时在「设置 → 常规」的日志设置处显示原因，写入恢复后移除提示。状态轮询不写诊断日志。

## WebUI 范围

「关于 → 介绍 → 文件位置」展示程序日志目录，日志级别和大小上限在「设置 → 常规」管理。程序日志目录属于当前配置实例，与读取 VRChat 日志的目录无关。按时间导出材料使用「关于 → 使用帮助 → 反馈问题」中的诊断收集表单；不提供目录打开按钮。

WebUI 不提供日志阅读器；原 `/api/logs`、`/api/logs/export` 与 `#/logs` 日志页仍已移除。原始文件可离线阅读；按时间收集排障材料使用下述诊断包，不恢复通用日志查询或字段解析。

### 收集诊断信息

唯一入口位于「关于 → 使用帮助 → 反馈问题」卡片。“最近 X 小时”默认 24，点击「生成诊断包」时以当前时间计算。编辑本机起止时间可切换为自定义范围。问题说明可留空，填写后单独保存为 `用户说明.txt`。诊断包不会自动上传或脱敏。

SWD 在当前实例根目录下的 `diagnostics/` 中生成 ZIP。默认配置使用程序目录，自定义配置 `name.json` 使用同级的 `name.json.d/`。文件名包含本机时间和随机后缀，每次生成独立文件。成功后页面显示绝对路径，Windows 资源管理器自动打开并选中文件。若定位失败，可按页面路径取用。诊断包由用户管理，SWD 不会自动清理，使用后请按需删除。

`POST /api/diagnostics/export` 复用管理接口的 Host、条款、Token 和 Origin 准入。参数为 Unix 毫秒 `from`、`to` 和可选 `note`；范围开始包含、结束不包含。读取当前生效的数据库、SWD 日志目录和有效 VRC 日志目录，不启动引擎、修改配置或写入业务数据库。

- `requests.jsonl`：从 SQLite 在线备份生成的一致临时快照中查询，到达时间命中的全部请求原始字段，包含 HEAD、失败、取消及未完成记录，不沿用页面分页和隐藏过滤，不拼接当前曲库名称。结束信息为快照时已有记录，区间外开始的请求不补入；后续业务更新不进入该快照。
- `swd/`：跨现行及保留的旧分片按记录时间裁剪，兼容旧 JSON 行，只读取时间字段，保留正文。
- `vrc/`：跨 `output_log_*.txt` 收集，按 `yyyy.MM.dd HH:mm:ss` 以本机时区解释，无时间戳续行随上一条记录保留。无法还原历史时区变更；不以文件修改时间筛选。
- `manifest.json` 和 `说明.txt` 记录构建、范围、收集时间、VRC 时区假设、记录／文件数量与读取问题。请求和两种日志的 `firstAt`、`lastAt` 是这次实际导出记录的最早和最晚时间（Unix 毫秒），没有记录时省略。日志文件读取中途截断时标记 `truncated`。首末时间之间可能有缺口，空结果也可能由日志关闭、历史清理或读取失败造成。
- `manifest.json` 有 `gameResolution` 时，记录导出时最近一次[播放域名系统解析](console.md#开始加速)的时间、域名、预期网关、IPv4／IPv6 返回数量、单次结果和复查确认的异常。快照不按所选时间段过滤，不记录返回的其他 IP。所选时段内的变化见[接入日志](#接入日志)。
- `network-calibration.json`（有则附带）：读取已经存在的手动测速内存快照，含采集时间、当前阶段和已有结果；未初始化或尚未测速时静默省略，不记为采集问题。读取不初始化诊断、不触发测速、不等待进行中的测速结束、不读取缓存文件。快照保留原结果时间，不按所选时间段过滤，展示的是可用的最近测速结果；进程重启后不保留。
- `environment.json` 记录以下环境摘要。仅系统事件按所选时段筛选。导出时的状态、进程内已有观测和故障发生时的情况可能不同，请结合各自时间及原始日志判断。

| 范围 | 记录内容和边界 |
| --- | --- |
| SWD | 当前生效的日志级别、日志预算、请求保留策略、恢复策略及权限准备状态，WebUI 端口、HTTP／HTTPS 监听地址、加速阶段、就绪和首次请求时间、队列监控和读取情况。进行中的 GET 最多列出 50 条，保留总数与截断标记。未启动的引擎和未运行的检测没有观测值。 |
| 上游 | 生效的直连、外部 SOCKS5 或内嵌 Mihomo，以及已有的连通性检测，含检测时间、各项检测结果和保留的上次结果。系统解析快照沿用 `manifest.json`。 |
| 接入 | 对同一 hosts 文件分别普通只读打开及允许其他句柄读、写、删除的共享只读打开。记录文件特征、目标条目数、托管与冲突、映射与监听是否一致。每次最多检查 4 MiB，超限不判定映射。两次读取时刻可能不同，读取成功也不能证明可以修改。另查 DNS Client 状态、数据库目录是否为默认位置，以及播放域名本地缓存的 A／AAAA 地址类别与 TTL。缓存中没有对应记录时（Windows 返回 9003、9501 或 9701），相应的 `cachedA` 或 `cachedAAAA` 记为空数组，不计为采集问题。 |
| Windows | 系统版本、构建号、架构、内存提交量和上限、可用内存、SWD 私有内存。仅列出已知游戏、解析器、加速器和代理相关的进程名与可读启动时间。进程存在不能证明加速对象、模式或干扰原因。 |
| 网络 | 活动接口按本次导出匿名编号，附类型、硬件标记、地址族、DNS 类别和接口跃点数。保留默认、半网段及相关回环路由，列出网关、缓存地址和已知数字目标当前的选路接口。硬件标记或选路查询失败时，对应字段为 `null`，同一行的 `hardwareErrorCode` 或 `interfaceErrorCode` 记录错误码，网络检查标记为部分收集。只记录用户代理、PAC、自动发现、WinHTTP 和代理环境变量的配置状态。仅检查管理和网关相关绑定的监听 PID、通配绑定和回环连接数。当前选路无法证明历史请求走向，代理可能只显示第一跳。 |
| 系统事件 | 从现有 System 和 DNS Client Operational 通道读取 DNS Client 1011、1012 与资源耗尽 2004 的事件编号和时间，每个通道最多 64 条。不开启通道或跟踪。通道关闭、记录轮转或无权限时可能查不到故障。 |

环境检查并行执行，最多等待 4 秒。各项带采集时间、状态和可取得的数字错误码，部分成功时保留已有结果。系统架构或 DNS 数据库目录查询失败时，对应检查标记为 `partial`，失败字段为 `null`，可用错误码见 `architectureErrorCode` 或 `standardDatabasePathErrorCode`。

两种 hosts 读取都在关闭文件后才允许 SWD 助手替换文件。助手操作已在等待或执行时，导出跳过相应读取，标记为 `busy` 并继续收集其他资料。`busy` 只表示 SWD 内部操作重叠，不能据此判断其他程序占用了 hosts。

导出不触发网络检测、普通域名查询、端口试绑、提权或系统设置修改。摘要不包含整份 hosts、代理地址与凭据、MAC、SSID、完整路由表、其他进程清单或系统事件正文。原始日志、请求明细、用户说明等仍需在分享前检查。

各来源独立读取。日志按打开时的文件大小截取，导出可在日志持续追加时完成。文本片段统一以 LF 换行。单个来源或文件读取失败时仍导出其余材料，问题记录在包内 `manifest.json` 的 `sources[].issues` 中，环境检查详情见 `environment.json`。超长日志行（超过 4 MiB）停止该文件并记录错误。

接口不接受页面指定路径，收集限时两分钟。SWD 排他创建 `swd-diagnostics-YYYYMMDD-HHmmss-<随机数字>.zip`，直接写入并关闭后才通知资源管理器。成功时接口只返回 JSON 字段 `path`，页面不接收 ZIP 正文。

取消等待时，诊断包可能已经生成，可在 `diagnostics/` 中查看。定位失败会记录 `diagnostic_location_failed`，已生成的文件仍会保留。收集中途取消或生成失败时，SWD 尝试删除本次未完成的 ZIP。删除失败会记录 `diagnostic_cleanup_failed`。文件被占用、缺少删除权限或进程被强制终止时，目录中可能残留含敏感信息的文件，请按需检查和删除。

数据库临时快照位于系统临时目录的独立 `swd-storage-snapshot-*` 子目录，与历史查询、汇总共用[历史读取模块及存储快照机制](storage.md)。副本可能包含完整业务库和私有查询索引，但 ZIP 仅导出所选请求明细，业务库读锁不延续到 JSON／ZIP 输出；缓存副本的复用、临时空间、短期锁竞争和最后读取租约的清理边界以存储规则为准。事务清理及并发验证见[事务与导出验证](validation/diagnostic-storage-transactions-20261115.md)及[历史长读隔离](validation/request-history-write-isolation-20261115.md)。

自动验证和真实 Console 浏览器联调见[诊断包验证](validation/diagnostic-export-20261114.md)。

## 开关与级别

默认 `info`，记录 Info、Warn、Error。Info 保留引擎配置、请求和共享任务结果、完整视频发布及其他操作摘要；下载阶段、进度、共享任务关联及逐块调度等过程细节属于 Debug。桌面在「设置 → 常规 → 程序日志级别」选择，保存为 `logLevel`，重启整个程序后生效。缺失、null 或空字符串使用 info，其余未知值拒绝。

`off` 关闭结构化诊断记录。桌面不会为诊断输出创建、打开、写入或轮转日志文件，已有日志保留，可在文件系统中自行查看。游戏日志读取、请求历史和运行统计不受影响。其他级别表示最低记录级别，例如 warn 保留警告和错误。关闭日志不会取消进度统计或业务状态采样。

配置文件缺失时使用默认日志设置。配置文件无法读取、格式错误或日志级别无效时，通过 stderr 和桌面[故障入口](settings-lifecycle.md)报告错误。预算无效时保留原值并记入 stderr，已启用的文件日志暂停，用户可在常规设置修正预算。日志关闭时预算无效只写入 stderr。已启用的文件日志创建、打开分片或预算清理失败时，程序继续启动，本次会话的诊断输出转到 stderr。运行中写入失败以同一设置区域报告，并在后续写入时按原规则尝试恢复。

桌面块工作区清理先使用遵守该级别的 stderr logger，清理完成后才打开文件日志。配置读取错误暂存到清理之后处理，避免配置损坏或日志目录不可写时跳过残留块回收；`off` 同样关闭这段清理的诊断记录。

保持同步写入和有界轮转，不增加异步队列。Debug 在调度路径记录较多事件，排障后应恢复 Info。当前没有开关前后的性能对照，不能将该设计解释为零开销或帧率保证。

## 如何关联事件

- `session_id`：一次程序日志会话。`application_build` 记录 Go 构建信息中的版本、提交和工作区修改标记（构建器未嵌入时不提供提交）。不同启动不能只靠 PID 区分。
- `service_id`：一个本地资源引擎实例，重新创建会变。`request_id` 和 `flight_id` 都只在这个实例内有效。
- `trace_id`：一次播放请求或歌曲预加载操作。队列启动、上游解析、预加载及结束事件使用同一个值；共享地址查询和共享下载分别使用最初创建它们的操作标识。地址查询只继承该标识，取消责任仍由引擎持有，不随单个等待者退出而取消。
- `resource_key`：视频内容版本的指纹。Debug 下用 `cache_task_attached` 将每个操作连接到 `(service_id, flight_id)`，再查看这一共享任务的下载日志。同一版本重试会产生新的 flight；Info 可按资源查看结果，但不能总是准确关联到共享任务。
- `song_id`：曲库列表中的歌曲 ID。多个歌曲可能共用资源，不能把它与资源指纹混为一谈。历史淘汰事件的 `key` 与 `resource_key` 是同一指纹。
- `host`：请求或下载会话的资源域名；`upstream_host`：建立上游响应时实际选择的域名，可能经过重定向或回退。两者分别记录，不能以重复字段覆盖原始身份。

例如在 Debug 下，两个播放请求共享一个下载时，会看到两个不同 `trace_id` 的 `cache_task_attached` 指向同一 flight；下载和发布只记录一次。客户端中断、移出队列不一定中止共享下载，必须分别检查请求结果和 flight 结果。

## 接入日志

按同一 `session_id` 对照网关、系统解析和实际请求。后台检查沿用[游戏连接的复查规则](console.md#开始加速)，状态接口和导出不触发新查询。系统环境摘要只在导出时采集。

| 事件 | 能确认的事实 |
| --- | --- |
| `cdn_started` / `cdn_start_failed` / `cdn_failed` / `cdn_stopped` | 网关监听、启动失败、运行故障或停止。接入还要看后续 hosts 操作结果 |
| `game_resolution_initial`（Info） | 本次检查启动后的首个结果。记录目标域名、预期监听地址、返回的 IPv4／IPv6 数量和结果。首次不符仍待复查 |
| `game_resolution_issue`（Warn） | 复查确认异常或确认异常类型改变。`mismatch` 表示未返回目标，`mixed` 表示还返回其他地址，`unavailable` 表示查询不可用。`since` 是本段连续未匹配的首次观测时间 |
| `game_resolution_transient` / `game_resolution_recovered`（Info） | 前者表示异常未获确认即复查正常，后者表示已确认的异常恢复。`elapsed_ms` 从本段首次未匹配算到再次仅返回目标地址，包含复查间隔。持续相同结果不刷屏，停止检查不记恢复 |
| `first_playback_request`（Info） | 每轮接入就绪后只记录最先通过本地校验的播放 GET 或 HEAD，`arrived_at` 为该请求的到达时间。并发校验若乱序完成，诊断快照的 `firstRequest` 会回填更早的有效到达时间，日志不补发。通过请求标识关联 `request_finished`。上游失败也算到达，预览、预取和 HTTPS 透传不计入 |

解析记录反映 SWD 进程看到的系统结果。收到请求不能证明来源进程或实际播放成功。尚未收到请求本身不记录警告日志。检测到播放事件后仍未收到请求时的界面提示见[开始加速](console.md#开始加速)。

WebUI、托盘、自动加速和退出清理沿用 `console_action_failed`、`tray_action_failed`、`auto_acceleration_failed` 和 `hosts_cleanup_failed`。涉及 hosts 时，`hosts_enable`、`hosts_prepare`、`hosts_disable`、`hosts_rollback`、`hosts_close` 分别标明接入、准备恢复、恢复直连、撤销本次接入和退出清理。每组记录 `stage` 和能取得的数字 `error_code`，原操作和回滚同时失败时分别保留。比如 `hosts_enable.stage=open hosts_enable.error_code=32` 表示打开时遇到共享冲突，无法据此确认占用程序。`concurrent_change` 表示操作期间文件变化，`replace` 表示最终替换失败。普通状态读取不写这些事件。

## 过程和结果

| 事件 | 用途 |
| --- | --- |
| `cache_engine_ready` | 当前生效的上游、引擎配置摘要、视频预算及启动清理的残留临时文件数。零预算是正常策略，退出原因需查前次进程日志 |
| `temporary_cleanup_removed` / `temporary_cleanup_skipped` / `temporary_cleanup_failed` | 回收、保留或无法清理的暂存路径；单个条目失败后继续检查同一目录 |
| `config_work_cleanup_removed` / `config_work_cleanup_failed` | 配置锁持有者回收已知的原子写入工作槽；失败时保留槽和正式文件，由对应操作报告后续保存失败 |
| `terms_receipt_read_failed` | 启动时同意记录无法读取；条款确认页可用，业务门禁保持关闭 |
| `vrchat_detected` / `vrchat_exited` | 开启「随 VRChat 退出」后，本次首次检测到游戏、随后确认当前会话内游戏进程均已结束；后者请求正常退出 SWD |
| `vrchat_process_check_failed` | 游戏进程状态暂时无法确认，不触发退出；持续失败只在开始时记录一次，成功检查后恢复判定 |
| `snapshot_load_failed` / `monitor_throughput_state_load_failed` | 可重建状态未恢复的原因；不生成连续损坏备份 |
| `proxy_channel_identity_corrupt` / `proxy_channel_identity_unavailable` | 密钥原文件保留，代理使用临时身份；持久样本关联需恢复原密钥 |
| `cache_capacity_wait` / `cache_task_attached`（Debug） | 等待正在退出的共享下载会话清理及附着结果；`wait_ms` 包含此前等待，不是调度器块席位等待时长 |
| `request_finished` | 请求方法、Range、版本，以及最终 HTTP 状态、实际写入字节、Content-Range/Length、耗时、结果和写入错误；`request_started`、`served`、`client_disconnected` 和 `playback_local_hit` 为 Debug |
| `usage_write_retry` / `usage_write_failed` / `usage_dropped` | 后台记录批次的锁冲突有界重试、最终保存失败或队列已满未接收；重试成功不记为漏写，最终失败仍由数据库关闭错误报告 |
| `upstream_response` / `range_unavailable` / `download_first_byte`（Debug） | 初始化或顺序下载响应的实际上游域名、状态、声明长度及回退；从视频准备任务开始到读到第一批正文的毫秒数（包含本地视频检查）。上游响应不是每次块请求的响应清单 |
| `download_stage`（Debug） | 阶段变更及上一阶段耗时：本地视频校验、块或顺序下载、`hash` 合并校验、发布文件、数据库登记；块下载阶段可能包含调度等待 |
| `download_progress`（Debug） | 每个仍活动的 flight 每 15 秒一条；阶段、已读取正文大小、预期大小、最近一个周期平均字节/秒、距最后数据的 `idle_ms` 和阶段耗时。短任务无此事件；时钟未推进时速度记为零，字节留待下一次有效采样 |
| `download_verified`（Debug） / `download_integrity_failed`（Warn） | 完整视频的大小和 MD5 是否满足预期；`hash` 阶段读取完整块快照、写入发布暂存文件并计算 MD5，与下载阶段分别计时 |
| `download_published` | 完整校验、正式文件发布和数据库登记均已成功；发布后的保留按容量策略管理 |
| `cache_task_finished` | 共享任务最终阶段、耗时和 `completed` / `failed` / `canceled` / `timeout` / `not_retained` 结果；成功命中也会出现，不能将它单独当作新下载成功 |
| `download_started` / `local_blocks_reused` / `cache_not_retained` / `cache_task_canceled`（Debug） | 下载开始、复用块及任务未保留或取消的细节；最终结果仍见 `cache_task_finished` |
| `prefetch_resolved` / `prefetch_started`（Debug） / `prefetch_finished`（Info） | 共用播放地址查询的结果与耗时、资源域名及 MD5，以及预加载结果；`success=false` 表示本次地址解析失败。解析日志的 song_id 是实际查询歌曲，固定资源反查的歌曲不改变下载操作的歌曲身份；完整 URL 不入日志 |
| `queue_updated` | 有序 `song_ids`（保留 -1 占位）、房间重置代数；用于更新队列需求，不记录歌名、玩家或房间原文 |
| `queue_song_canceled` / `queue_song_discarded` | 队列变化取消等待或旧结果被丢弃；不是下载失败 |
| `batch_started` / `batch_finished` | 批次开始与结束汇总；结束区分仅扫描、缺失数量、取消和是否处理完列表。扫描完成仍可能存在缺失文件；处理中进度通过运行状态展示 |
| `network_calibration_finished` | 手动测速结束摘要：上游、阶段与原因、已准备视频数／总大小及实际下载字节；区分样本准备不足、取消和下载阶段结果，不记录签名地址或凭据 |
| `network_calibration_local_songs_failed` | 测速未能读取本地歌曲或已有 URL 的原因；该轮只利用已取得的候选，不触发清单同步、不修复或重建本地数据库 |
| `block_schedule`（Debug） | 块排队、开始、结束、期限退出、采样与开放数量变化；`event` / `reason` 说明事件和原因，`block_key` 标识块，附带活动数、开放量及期限等调度信息 |
| `block_demand` / `block_demand_handoff`（Debug） | 单块需求登记或变更时记录摘要，`lease_until` 为零值表示没有固定截止。GET／队首退出交接另记录块范围、退出时刻和固定到期时刻 |
| `playback_timing` / `queue_playback_timing`（Debug） | GET 与队列使用媒体信息推算的播放时间；游戏起止时间由播放器事件记录 |

上游失败沿用 `catalog_source_failed`、`playback_check_failed`、`cache_task_failed`，逐次尝试和转发细节见 Debug 的 `resource_route_attempt`、`block_retry`、`https_forward_failed`。有上游错误证据时补充以下字段，多条错误合并时取其中首个带阶段的错误。单次尝试结束后仍可能重试成功。

- `upstream_mode` 记录实际启用的 `direct`、`external-socks5` 或 `mihomo`。`upstream_stage` 记录可观测的解析、连接、代理握手、TLS、响应头、正文、内容验证或转发 ClientHello 阶段。`upstream_reason` 区分失败、超时、取消、响应头预算用尽或通道不可用。视频合并校验失败另见 `download_integrity_failed`。
- 手动刷新和统一检测共用 HTTPS Udon 清单的失败分类。HTTP 状态异常记为 `headers`，正文读取失败记为 `body`，格式、内容或大小校验失败记为 `validate`。资源线路收到 HTTP 5xx 时，`resource_route_attempt` 保留该次 `status` 和 `upstream_stage=headers`，即使下一候选成功也可查到。此时 `network_failure=false`，该响应不计入线路网络故障。
- 取得已连接的 TCP 对端时，`peer_family` 和 `peer_class` 记录地址族和类别。外部 SOCKS5 只能看到代理这一跳，内嵌 Mihomo 不推断底层节点。未连接或信息不可用时省略对端。不会为补字段再次拨号或查路由。HTTPS 透传看不到歌单正文和更新结果。

`bytes` 在下载进度中表示已从上游读取的正文，在请求结果中表示成功写入响应的数据；二者口径不同。`idle_ms` 在本地视频检查或文件发布阶段也会增长，只有结合 `stage` 才能判断是否在等待网络。进度采样只观测，不改变超时、回退或下载优先级。

## 可判定的验收范围

以下结果证据需要至少启用 Info；共享任务的精确关联、下载过程和调度细节需要 Debug。日志级别过滤导致事件缺失时，应结合业务记录判断实际运行情况。旧报告中的 `cache_capacity_rejected`、`batch_progress`、`metadata_sync_url_reject_failed` 属于当时实现，当前版本不再输出。v9 下载失败只影响本次执行与重试，不保存 URL 失效状态；地址规则见[媒体地址模型](song-catalog-design.md#媒体地址模型)。

1. 本地未命中：核对 `request_finished` 的状态、字节数和结果，并结合 `cache_task_finished` 判断任务结果；仅在预期完整视频持久发布时核对 `download_published`。例如零预算下普通视频的请求可以成功，任务结果为 `not_retained`，无需发布完整视频。需精确关联共享 flight 或查看实际发生的校验细节时启用 Debug，沿 trace 查找 `cache_task_attached` 和 `download_verified`。
2. 本地视频命中和 Range：核对 `request_finished.cache=HIT`、状态 200/206、范围及实际字节；HEAD 正文为 0 是正常情况。
3. 异常和中断：200 只表示响应头已发出。最终 `outcome=aborted/failed/canceled` 或写入错误不能算成功。完整视频的发布以整文件校验与发布事件为准。
4. 队列与回退：以有序队列快照、代数、操作 trace 和实际线路为依据，核对取消、重试和最终结果；`queue_song_ready` 表示当次预加载成功，后续保留按容量和保护策略管理。
5. 正常关闭：桌面主程序应有 `application_stopped`。缺少结束事件只能视为证据不完整或非正常结束的线索，具体原因需结合其他故障证据判断。

**核对切歌时，把服务端写入、游戏起播和实际音画放在同一条时间线上。** 用 `response_headers_ms` 核对解析请求何时发出响应头，用 `first_body_ms` 核对播放器请求何时开始写正文。两项耗时都从各自的请求开始算。[旧歌首块迟到的实机记录](evidence/live-20261222-01/timeline.txt)中，SWD 先写出新歌数据，约 3.4 秒后才写出旧歌数据。随后 VRChat 的 `OnVideoStart` 报告新歌起播，玩家确认声音和画面一直是新歌。

UAC 和托盘交互以 Windows 现场操作结果为准。各批验证的构建和环境见[验收台账](live-acceptance-backlog.md)所列报告。

不记录请求查询参数、鉴权头或原始 VRChat 正文；预加载解析/下载的标准 URL 错误会去掉 URL，保留可用于判断取消和超时的底层错误。日志仍含本机路径、视频路径和网络错误，分享前应检查。容量清理可能丢失早期记录，复现后应及时复制日志目录中的分片，保留从启动到结束的一组证据。强杀、断电或其他 goroutine 的未恢复 panic 可能在原因写入前终止进程。

非法重定向 `Location` 的解析错误可能由 `net/http` 将完整地址嵌入普通错误文本。此类错误统一显示为 `failed to parse Location header (URL details redacted)`，不保留地址或原始解析详情；错误关联仍保留，便于程序判断。地址解析、下载、版本确认、曲库接口与 DNS HTTP 请求都在返回此类错误前脱敏。
