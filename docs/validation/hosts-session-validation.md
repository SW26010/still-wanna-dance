# 游戏接入退出策略与权限助手验证（2026-10-21）

现行行为以[游戏接入与恢复](../console.md#hosts)为准。下文按日期记录各版本的验证结果，早期的单次 `-hosts-action` 入口已移除。当前[专用提权助手](../console.md#专用提权助手)的操作范围和拒绝条件见[Windows 隔离验证](#2026-12-22-专用提权助手与接入范围)。

后续补证： [2026-10-26 Windows 原生验收](windows-native-validation.md)已实际完成托盘启动、UAC 取消/同意、默认恢复策略的托盘与网页退出，且修复取消提示乱码。下方保留 2026-10-21 的历史实现与限制；其中引导和保存后重启策略已被现行契约替代，不能沿用为当前验收预期。

## 实现

- `restoreHostsOnExit` 默认开启，缺失/null 采用默认值；显式关闭后退出保留接入。沿用配置格式 5 和 saved/active 分离，保存后重启生效，旧进程按当前策略退出。首次引导保留该高级选项，不增加模式选择步骤。
- 两种策略共用按需创建、会话内复用的助手。接入、恢复或显式启用时先检查实际 hosts；默认策略复用已有托管映射时也准备退出恢复权限。自动启动服务与状态读取不触发授权，页面明确提示未准备恢复的旧映射，并保留可用的接入按钮。
- 退出、托盘清理及重启共用 `Console.Close`，只使用已有助手，不启动新的 UAC。默认恢复后停止网关；持久化保留映射。助手连接丢失、回执无法解析及条目被外部修改均不冒报恢复成功，不通过再次提权兜底。
- 复用已有 go-winio 依赖，实现随机命名管道、当前用户/管理员 ACL、拒绝远程连接和双方进程 ID 核验。协议仅允许固定操作，不接受文件路径、文件内容或任意命令。旧单次 `-hosts-action` 入口保留用于已有人工修复工具，日常控制台改用会话助手；文件转换、备份与精确标记恢复继续共用原实现。

## 已执行

| 检查 | 结果与实际覆盖 |
| --- | --- |
| 控制台与桌面程序入口整包测试 | `go test -tags=no_easytier ./internal/console ./cmd/still-wanna-dance-console -count=1` 通过；覆盖原有设置、引导、独立队列、退出和配置清理行为 |
| 新增助手与配置回归 | 同一助手反复接入/恢复、两种退出策略、空操作不提权、已有托管与用户映射区别、冲突先拒绝、注入 UAC 拒绝、待授权时退出取消、恢复失败保留原内容、丢失/异常回执后不复用旧流、显式网关启动准备权限、saved/active 与缺失/null/false 配置均通过 |
| Windows 真实进程和命名管道 | 非提权测试子进程运行生产会话循环，覆盖两种策略的正常关闭、主端连接断开、助手退出等待，以及错误父进程 ID / 非本机或无效管道名拒绝；只写临时 hosts 文件 |
| Windows race | 使用已有 w64devkit/GCC，`go test -race -tags=no_easytier ./internal/console -run 'Test(Hosts\|WindowsHosts\|RestoreHosts\|ExplicitGateway\|Activation\|OwnedLegacy)' -count=1` 通过；包括取消授权与退出并发、真实子进程及通信 |
| Edge 内存接口回归 | acceleration、settings-help、setup、copy、console、recovery 六组，共 39 项通过；含默认/持久化确认文案、旧映射补授权入口、设置草稿与保存、320/390px、引导和队列独立性 |
| Edge + 真实 Go Console | `TestHostsPolicyBrowser` 通过：页面主动接入私有 hosts 文件，保存关闭自动恢复并刷新，确认本次仍按 active 默认恢复；关闭并从同一磁盘配置新建 Console，确认持久化设置生效且退出保留映射。HTTP 未模拟，助手使用隔离文件会话；这不是桌面入口自动拉起或真实 UAC 验证 |
| 构建与静态检查 | 前端 build/check、内嵌资源一致性、Go vet、Windows 控制台构建和标准桌面脚本构建（`dev-hosts-session`）通过 |

浏览器截图已检查；最初退出截图截到了 Fluent 弹窗过渡，改为禁用截图动画后重新采集，最终对话框、背景遮罩及窄屏换行正常。没有因此修改产品动画。

审查后修正帮助页「连接恢复说明」遗留的“退出不会恢复”表述，明确停止网关保留接入、正常退出按当前生效设置处理，系统注销、关机、断电或强制终止均可能中断恢复。前端重新 build/check、差异检查及 settings-help/copy 两组 9 项浏览器回归通过。首次沙箱内 Edge 启动因 `TransactNamedPipe` 失败，尚未执行页面断言；保留 `review-copy-sandbox-failure.md` 后在沙箱外以普通用户运行相同隔离回归通过。

## 失败记录与边界

初次沙箱内定向测试出现已有的 `renameat ... The handle is invalid` 配置原子替换错误，以及命名管道 `Access is denied`。沿用仓库临时目录包装器，在普通 Windows 用户权限下执行同一组隔离测试后通过；没有修改产品文件写入或安全策略绕过沙箱。

本轮没有修改系统 hosts、启动游戏、请求真实 UAC 或更改用户设置。真实 UAC 同意/取消、使用另一管理员账户凭据、交互托盘、注销/关机及断电仍未验证，属于 Windows 环境边界，不新增 VRC 台账项。主端管道断开测试证明助手在仍存活时的清理行为，同时终止两个进程和断电均未在本轮测试。

本地日志、截图和隔离开发构建保存在忽略目录 `artifacts/hosts-session-validation/`：`go-targeted.txt`、`go-console.txt`、`go-race.txt`、`browser.txt`、`live-browser*.txt`、`live-browser/`、`build.txt`。运行路径和原始资料不入 Git。

## 授权成功后的退出设置提示（2026-10-27）

新助手授权成功并连接后发布公共 hosts 状态中的 `authorizationID`，网页使用现有状态读取显示信息 Toast，并链接到「退出时恢复游戏直连」字段。触发规则与文案以[内容约定](../webui-content.md)为准；没有改变 UAC、hosts 写入或退出策略。每次授权生成独立随机标识，标签页只保存该标识去重，刷新不重放已显示的提示。初版的进程身份与授权序号组合已被该标识替代，不再将鉴权 token 用于通知或写入浏览器存储；Toast 的正文、操作链接、关闭和超时统一由公共 `Notification` 呈现。

- 前端 `build` / `check` 和 `git diff --check` 通过，内嵌资源已重建。
- Go 定向回归 `Test(Hosts|RestoreHosts|ExplicitGateway|Activation|WindowsHosts)` 通过；验证新助手成功授权的记录、复用不重复、拒绝/冲突不报告成功及现有接入/退出行为。包含私有文件和非提权子进程的命名管道检查。
- Edge 四组定向回归共 24 项通过：`hosts-notice`、`settings-help`、`acceleration`、`settings-structure`。新增覆盖成功状态的后台通知、取消后重试成功、操作结果并存、刷新去重、新授权再次提示、320px 深色与 1280px 浅色、跨设置标签定位/焦点与未保存草稿保持；截图已检查。
- `TestHostsPolicyBrowser` 真实 Console 联调通过：HTTP 未模拟，私有 hosts 助手成功建立后展示 Toast，点击直达设置，保存、刷新、重新创建 Console 及两种退出策略均通过；390px 截图已检查。

首次沙箱内 Edge 因 `TransactNamedPipe` 失败而未进入页面断言，Go 回归出现 `renameat ... The handle is invalid` 及命名管道 `Access is denied`。停止本轮残留的测试服务器后，在普通用户环境执行相同隔离检查通过。失败摘要、浏览器原始失败、重试日志及联调截图保存在忽略目录 `artifacts/hosts-notice-validation/`。本轮未启动游戏、修改系统 hosts 或请求真实 UAC；本轮验证隔离助手连接与浏览器联调，原生授权路径沿用文首所引既有证据。

同日收敛复验：独立授权标识与公共通知复用完成后，前端 `build` / `check`、上述 Go 定向回归（含真实 Console 浏览器联调）及 24 项 Edge 回归再次通过。额外核对不同助手会话的授权标识不同、复用时保持不变，以及关闭 Toast 后状态轮询不重复展示；联调截图布局保持一致。记录位于 `artifacts/hosts-notice-validation/refinement/`，前次失败和验证记录保留。

同日 P2 修复：对 `sessionStorage` 属性访问、`getItem` 与 `setItem` 分别注入异常，修复前 3 项均失败并复现 WebUI 白屏。通知模块仅在存储读写处局部捕获异常，继续显示 Toast 和操作链接，保留当前页面内去重，仅放弃刷新去重。修复后 `hosts-notice` 全部 7 项 Edge 回归通过，覆盖页面存活、链接定位、轮询不重复、新授权再次提示及刷新降级，且无未捕获页面异常；前端 `build` / `check` 与差异检查通过。失败日志、白屏截图和成功日志位于 `artifacts/hosts-notice-validation/storage-failure/`。本次仅修改前端存储异常处理，沿用既有后端与隔离服务证据，未触及原生授权或系统 hosts。

## 开始／停止加速（2026-10-27）

首页与托盘统一显示「开始加速／停止加速」。停止按当前配置处理 hosts，关闭 HTTP／HTTPS 网关及随动队列；助手与共享引擎继续存活，独立下载不受影响。现行行为见[配置生命周期](../settings-lifecycle.md)，本节替代上文历史版本中“停止只保留接入”或“只能退出”的适用预期。

- Go 定向回归通过：恢复直连与队列随动的四种组合各连续两轮启停，包含托盘与 HTTP 入口、端口释放、助手只启动一次、共享引擎保留；恢复失败仍停止服务、无助手时不提权、被修改的映射不覆盖、重复停止、并发操作拒绝和接口鉴权均已覆盖。原接入回滚、自动启动、退出策略保存及队列生命周期回归通过。
- Windows 命名管道及非提权助手子进程回归、托盘菜单和命令门禁通过；未将这些检查视为真实 UAC 或交互托盘验收。
- Edge 的 `acceleration`、`hosts-notice`、`settings-help`、`regressions` 共 31 项覆盖已通过。首轮 29 项通过，两项新增悬停检查因点击后鼠标未离开按钮而未触发 Tooltip；调整测试为先移开再悬停后，完整加速组 12 项通过。320／1280px 状态、按钮、策略说明与失败反馈正常，截图已检查。
- `TestHostsPolicyBrowser` 使用真实 Console HTTP、私有 hosts 文件和真实 Edge 完成保存、刷新、重开 Console、两种策略各两轮停止／开始及退出；每种策略助手只启动一次。390px 截图已检查。前端 build/check、Go vet、`no_easytier` 桌面构建和差异检查通过。

首次沙箱内 Go 测试在条款夹具初始化时出现 `renameat ... The handle is invalid`；沙箱内 Edge 用例启动即失败、未进入页面断言，结束阶段停滞后终止。沙箱外隔离检查正常执行。原退出策略测试曾通过“无助手直接恢复”构造已授权状态，已改为从空映射正常接入以符合停止不提权的契约，后续回归通过。原始失败、通过日志及联调截图保存在忽略目录 `artifacts/acceleration-stop/`，未修改产品文件写入逻辑绕过环境限制。

本轮未修改系统 hosts、请求真实 UAC 或启动 VRC；授权及原生环境边界沿用既有记录，不新增游戏待验事项。

## 2026-10-28：hosts 写入失败保留原文件

首发审查通过隔离故障注入确认：原地截断写入发生部分写入错误时，74 字节的 hosts 会只剩 20 字节；会话回滚把残缺内容视为外部修改而拒绝恢复，退出也无法还原，已有首次备份不包含后续用户映射。原始证据保留在忽略目录 `artifacts/release-review-hosts/`，属于确定性短写注入，不是真实系统盘耗尽。

接入、停止／退出恢复及本次接入撤销现在共用 `hosts_file.go`：同目录独立暂存，完整写入、Sync、关闭，核对操作前内容后替换。Windows 使用已有 x/sys 的安全描述符接口保留 DACL 和继承状态，再调用同卷 [MoveFileEx](https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-movefileexw)，不启用跨卷复制／删除，也不提前移除原文件。权限准备共用暂存与替换权限检查；没有新增配置、永久恢复状态或通用持久化框架。首次备份仍只保留第一份，正常恢复不回放该文件。

- 修复前新增回归分别复现了过期快照覆盖以及替换权限被拒绝时仍原地改写。修复后 hosts 定向回归通过，覆盖暂存中断、提交前并发修改、准备后发生的真实 Windows 共享冲突、失败后的重试与回滚、只读属性，以及 protected／unprotected DACL 在接入、撤销、恢复后的保持；结束时检查本次暂存清理。
- 另用 Go overlay 只替换暂存复制步骤：实际向暂存写入部分字节后返回 ENOSPC，执行真实 controller/helper 的失败、回滚及退出流程，当前 hosts 的 96 字节始终完整，旧备份未改变，暂存已清理。证据为 `artifacts/release-readiness-fixes/short-write.log`，源码副本以 `.txt` 保存，不参与正常包扫描。
- `go test -tags=no_easytier ./cmd/... ./internal/...` 产品包回归通过，包含真实子进程／命名管道检查；相关包 `go vet`、Linux 交叉构建通过。Windows 命令均经 `scripts/with-test-temp.ps1`；完整日志分别为同目录 `go-tests.log`、`go-vet.log`、`linux-build.log`，专项结果为 `hosts-targeted-verified.log`。

过程失败保留：首轮新增代码有安全信息标志类型编译错误；修正后发现 `os.CreateTemp` 的句柄不含 WRITE_DAC，在沙箱外也拒绝设置 DACL。改为在暂存句柄仍阻止文件替换时按名称设置安全描述符，专项复验通过；初次日志为 `hosts-targeted.log`，未将这次实现错误归咎于沙箱。沙箱内另有已知权限及原子替换限制。浏览器专项、非 Windows 的权限运行测试按环境跳过；Linux 仅验证构建。本轮没有触碰系统 hosts、请求真实 UAC、测试真实断电或启动游戏，也不据隔离测试声称这些场景已通过。

## 2026-10-29：已有映射的恢复权限由用户主动准备

现行行为见 [hosts 契约](../console.md#hosts)，本节替代上文将“已有正确 SWD 映射必须在加速前取得恢复权限”视为要求的部分。启动、自动及手动加速直接复用正确映射；黄色游戏连接浮层提供蓝色“修复”，单独准备恢复能力。缺少映射、冲突保护、设置由关闭改为开启时的授权及停止／退出策略保持原有范围。

- Go 定向回归通过：`Hosts|Acceleration|Activation|AutoStart|AutoAcceleration|Desktop|ExitPolicy|Management|Terms`，覆盖无授权启动和自动／手动加速、取消及助手预检失败后继续加速、主动重试复用助手、准备不改 hosts／网关／检测窗口、正常退出恢复，以及入口 Token／Origin／Host／条款门禁。`go vet -tags=no_easytier ./internal/console ./internal/desktop` 通过。
- Edge 加速组最终 13/13 通过；授权通知、设置与通用操作回归另 19 项通过。新增检查覆盖 320px 深色／1280px 浅色、鼠标移入浮层点击修复、取消后保留黄色提示、键盘打开与 Escape 焦点恢复、成功后清除恢复提醒及停止提示。截图已检查。
- `TestHostsRestorePermissionBrowser` 使用真实 Console HTTP、真实 Edge、私有 hosts 文件及非提权测试助手完成“取消修复 → 开启加速 → 主动修复 → 退出恢复”。授权尝试两次、助手仅成功启动一次，修复不改 hosts，退出只移除本程序条目。既有 `TestHostsPolicyBrowser` 两种保存策略、重开配置、停止／开始循环及退出联调通过。390px 联调截图已检查。
- 前端 build/check 与差异检查通过，嵌入产物已重建。原始日志和截图位于忽略目录 `artifacts/hosts-permission/`，最终主要结果为 `go-targeted-final.log`、`browser-acceleration-final.log`、`go-browser-live-final.log` 及 `live/`。

过程失败保留：沙箱内 Go 条款夹具发生已知 `renameat ... The handle is invalid`，浏览器在打开页面前失败、退出阶段停滞后终止；同一隔离流程在沙箱外可执行。首轮曾扩展无助手退出的错误返回，影响原有首启测试，已撤回这项超出本次范围的修改。浮层初次用例误按 dialog 查找标准非模态 group；进一步发现修复按钮禁用时失焦，改用有条件的 `disabledFocusable`，并区分鼠标悬停与键盘打开的焦点恢复。新联调首次因退出过渡期两个同文 Toast 的严格定位失败，改为核对后台未连接状态与 Go 退出请求，复验通过；上述失败日志均保留。

未修改系统 hosts，未请求真实 Windows UAC，未启动 VRC。取消与失败由隔离助手注入；不将这些检查当作真实 UAC、系统注销／关机或断电验证，本次不新增 VRC 待验事项。

### 同日复核：修复成功清理旧权限错误，其他失败保留反馈

新增回归先确认两处问题：缺权限导致停止失败后，取得权限仍保留旧 `connectionError`；助手断连的修复失败被页面静默。修复后仅按内部来源清除已解决的权限错误，检测窗口、历史操作错误及其他组件故障均保留。PowerShell 根据原生 `ERROR_CANCELLED`（含内部异常链）识别取消，经 API 的 `uac_canceled` 错误码传给前端；其他失败保留原有说明，不根据“可能取消”等文案猜测。

- Go 定向回归及上述较大范围回归复跑通过。新增检查覆盖停止失败后修复、取消不清除旧错误、其他接入错误和组件故障不被清除，以及成功、原生取消、包装异常中的取消、访问被拒绝和含“取消”字样的普通错误。PowerShell 使用实际分类脚本并替换 `Start-Process`，没有运行真正的提权命令。
- Edge 加速组现为 15/15 通过，确认取消不重复报错、助手断连的重启指引及含“可能取消”的非取消故障仍显示。
- 真实 Console HTTP 与 Edge 联调扩展为“取消修复 → 开始加速 → 缺权限停止失败 → 修复成功清除黄色提示 → 再次加速 → 退出恢复”；修复成功时网关保持停止，既有 hosts 保持不变。390px 修复前后截图已检查。
- 前端 build/check、Go vet 和差异检查通过，嵌入产物已更新。原始证据仍在 `artifacts/hosts-permission/`：`review-error-clear-red.log`、`review-feedback-red.log` 为修复前失败，`review-targeted.log`、`review-browser.log`、`review-go-regression-final.log`、`review-live.log` 与 `review-live/` 为修复后结果。

较大范围回归首轮出现一次 `TestHostsSessionReuseAndExitPolicy/persist` 私有文件替换 `Access is denied`，保留在 `review-go-regression.log`；该用例单独连续 10 次及相关回归复跑均通过，原因尚未确定，未通过重试逻辑掩盖错误。上述未执行真实 UAC／系统 hosts／游戏验证的边界仍适用。

### 同日原生复测：修复 PowerShell 丢失取消码

上述隔离分类测试未覆盖 Windows PowerShell `Start-Process` 将原生异常替换为普通异常的行为。真实点「否」仍弹出授权失败，已在[本机原生报告](windows-native-validation.md#2026-10-29恢复权限原生复测与取消识别修复)保留失败和修复前截图。

启动器改用 `ProcessStartInfo` / `Process.Start` 的相同 `runas` 路径，保留原生错误链；权限、隐藏窗口、命名管道与用户反馈规则不变。新增无 UAC 的真实 Shell 错误回归先失败后通过，原取消/非取消分类及启停、退出回归通过。修复版实际拒绝授权后不再弹错误，仍可加速；缺权限停止、主动授权修复、清除连接错误及正常退出恢复均完成，hosts 哈希和进程/端口清理已核对。仅此前“本次未请求真实 UAC”的边界由该增量补齐，其他历史限制不扩大为通过。

## 卸载时直接恢复游戏连接（2026-11-16）

帮助的「备份与升级 → 卸载」提供「恢复游戏直连」操作，共用停止加速编排与权限助手，结果复用右下角 Fluent Toast。当前规则见[hosts 契约](../console.md#hosts)。普通停止／退出的策略及不重新提权规则保持不变。

- 新增后端回归覆盖无 SWD 映射、保留用户 API 映射、复用已有助手、缺少助手时准备一次权限、重复恢复、两种退出策略、配置原字节不变、保留共享引擎及独立批量任务。取消授权和被改写的标记均保留 hosts 与运行状态；实际恢复失败仍停止网关、保留原因；未授权、忙碌及退出中的请求不执行恢复。
- 帮助与页面反馈 32 项浏览器回归通过，新增 320／1280px 恢复、无需恢复、键盘操作、右下角 Toast 位置、重复提交禁用、取消与失败反馈；状态不可读时正文仍可访问，恢复操作禁用。权限通知与加速的 21 项回归通过，覆盖原设置入口、存储不可用时的通知、两种停止策略及恢复修复。
- `TestHostsUninstallBrowser` 使用真实 Console、Edge、真实 helper 协议和私有 hosts 文件，完成一次取消、重试恢复、无需恢复、重新接入后复用助手再次恢复；核对用户映射保留、停止网关及房间队列、退出设置未改变，实际助手仅创建一次。390px 截图已检查；结果位于忽略目录 `artifacts/hosts-uninstall-validation/uninstall/`。
- 现有 hosts、加速及退出策略 Go 回归、Console 的 Go vet、前端 build/check、产物登记检查与 Windows 桌面构建通过。`TestHostsRestorePermissionBrowser` 和 `TestHostsPolicyBrowser` 的真实 Console／Edge 联调通过，覆盖原恢复权限修复、保存与重开设置、两种停止策略各两轮启停及正常退出。

首轮沙箱内 Go 测试在条款夹具初始化时出现已有的 `renameat ... The handle is invalid`，普通权限下的隔离复验通过。首次浏览器组中，6 项旧权限通知夹具只提供授权 ID、未提供托管映射，已补齐与实际授权场景一致的状态后通过；新增帮助与页面反馈检查当轮通过。首次真实联调的第二次同文案成功断言命中正在退出的旧 Toast 与新 Toast，已在再次操作前等待旧 Toast 移除，复验通过；没有放宽断言期限或修改通知组件。

补充验证复现了新助手授权成功、随后准备或实际恢复失败时误显示「可在退出后保留游戏接入」的情况。助手创建现在统一复用同一入口，卸载恢复创建的助手不发布接入授权通知 ID；正常接入与权限修复仍发布，复用助手不产生新事件。两个新增后端场景先失败、修正后通过；`TestHostsUninstallFailureBrowser` 在真实 Console／Edge 中分别注入准备和恢复失败，核对 hosts 保留、网关状态和失败 Toast，刷新后仍不显示保留接入建议。原卸载成功、取消／重试、助手复用及恢复权限修复联调、相关 Go 回归与 vet 通过。

本轮未修改系统 hosts、请求真实 UAC 或启动游戏。新入口的授权启动与原生取消识别复用既有实现；此次授权取消由受控启动器注入。

## 2026-12-17 状态读取与短时替换失败

[日常接入记录](../acceptance/live-acceptance-20261217-01.md)中，预检通过后最终替换收到 Windows 错误 5，约 6 秒后再次接入成功。用[临时文件与真实 Windows 句柄](../../internal/console/hosts_file_windows_test.go)区分了两种时序。现场没有记录占用者，不能把受控复现当作进程归因。

| 场景 | 原行为 | 修复后 |
| --- | --- | --- |
| 四个并发状态读者与同一助手反复接入、恢复 | 出现打开时的共享冲突，错误 32 | 普通状态读取与诊断读取共用现有文件锁，读写错开，最后恢复原文 |
| 预检后只读打开，首次替换时仍持有句柄，随后释放 | 最终替换失败，错误 5 | 同一次操作完成替换 |
| 同上，释放后外部修改原文 | 第一次替换即失败 | 复核发现变化，返回 `concurrent_change`，保留外部修改 |
| 读者始终不释放 | 拒绝替换 | 仍拒绝替换，保留原文件、阶段及错误码，清理暂存文件 |

新增场景修复前连续两轮失败。修复后与原有持续占用、预检冲突用例合跑五轮通过。短时读者通过 Go 虚拟时钟控制释放时刻，文件读写和替换使用实际 Windows 调用。授权、启停、撤销、恢复、退出策略、系统解析及独立子进程命名管道定向回归通过。新增并发场景、助手会话、诊断读取让位及两首歌乱序交付的定向 race 检查通过，真实命名管道仅跑普通回归。

首次扩展回归受沙箱的 `renameat` 及命名管道限制，切换后工作区临时目录的数据库夹具仍报访问被拒。普通用户环境下经测试包装器改用系统临时目录通过。扩展 race 尝试因 GCC 临时文件或目标文件写入失败，随后在工作区隔离目录完成上述定向 race。未改系统 hosts，未请求真实 UAC。重试边界见 [hosts 契约](../console.md#hosts)。

## 2026-12-22 专用提权助手与接入范围

Windows 上使用 `10d06939` 的代码复核，**71 个顶层测试全部通过**。测试使用临时 hosts 和本地测试上游，直接启动独立子进程验证生产代码中的管道通信与会话逻辑。首次运行受沙箱的文件替换和命名管道限制，按相同命令在沙箱外复跑通过。

| 检查 | 结果 |
| --- | --- |
| [授权前的网关检查](../../internal/console/activation_test.go)与[已有映射](../../internal/console/hosts_markers_test.go) | HTTP 或 HTTPS 端口冲突时不调用助手。现用地址和旧版 `127.0.0.1` 的有效用户映射在接入和恢复时保持原文。 |
| [管理入口](../../internal/console/management_test.go)与[操作范围](../../internal/console/hosts_session_test.go) | 准备权限的请求缺少令牌、令牌错误、Host 或 Origin 不匹配时均返回 403。助手拒绝 `run-command` 和携带旧条款版本的接入请求，文件未变。 |
| [Windows 子进程和命名管道](../../internal/console/hosts_session_windows_test.go) | 拒绝远程管道名、无效会话名和错误的主程序进程 ID。恢复开关两档分别测试正常关闭和断连，四种组合中连续接入两次均只启动一个助手，助手退出后文件状态均符合策略。 |
| [文件替换](../../internal/console/hosts_file_windows_test.go)与[接入撤销](../../internal/console/activation_rollback_test.go) | 替换保留原访问控制表及继承设置。接入后外部修改了文件，撤销报告失败并保留该修改。 |
| [HTTPS 透传](../../internal/console/https_test.go) | TLS 1.2 和 1.3 下客户端均验证了测试上游的证书链。上游收到原 SNI、Host、路径和查询参数，GET 和 HEAD 的 Range 请求均返回预期的 206。 |

真实 UAC 的取消、重新授权及退出恢复见[原生复测](#同日原生复测修复-powershell-丢失取消码)。游戏中的[单域名冷播与复播](../acceptance/live-acceptance-20261007.md#验收矩阵)和[中途接入与退出](../acceptance/live-acceptance-20261028-01.md#逐项结果)由对应版本的实机报告记录。本轮未修改系统 hosts、触发 UAC 或启动游戏。

<details>
<summary>在 Windows 运行这组定向测试</summary>

```powershell
$run = '^Test(Hosts|WindowsHosts|Activation|Acceleration|AutoAcceleration|RestoreHosts|' +
       'RestoreDirectConnection|HTTPSRelay|HTTPSPortConflict|HTTPSStartup|ClientHello|' +
       'QueueFollowsGateway|TermsRestoreOnlyManagedHosts|ManagementAdmissionThroughRouter)'
$skip = 'Browser|^TestHostsSessionChildProcess$|^TestHostsReplacementKeepsUnixPermissions$'
./scripts/with-test-temp.ps1 node scripts/go-patches.mjs test '-tags=no_easytier' `
    ./internal/console -count=1 -v -run $run -skip $skip
```

`TestHostsSessionChildProcess` 由父测试单独启动，不计入顶层测试数。

</details>
