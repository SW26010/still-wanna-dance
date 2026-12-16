# 雷神加速器 Windows 版的加速模式与网络行为

**客户端 11.3.3.5 · 2026-12-16 至 17 日 · Windows 11 IoT Enterprise LTSC（内部版本 26100，Hyper-V）**

本次实际开启了 AI 智能、模式一至四、模式八和 AI 防丢包一至三，共九种选项。最容易混淆的是**模式三与模式四**。两者都启用了虚拟网卡，但 Windows 对相同公网地址的选路相反。模式三通过八条更具体的路由选中 Wintun。模式四增加了优先级较低的 TAP 默认路由，测试地址仍选原网卡，加速期间系统 `hosts` 路径下的文件却变为 0 字节。

**模式八**在电脑端安装了 Npcap 并给出主机专用的网关和 DNS。已验证到客户端等待主机接入，未连接实体游戏主机。模式七、九、十有客户端说明，本次查看的节点中没有可供启动的样本。五、六缺少可核实的定义。下表把官方用途、客户端提示和实际观察分开，编号不表示性能排序。

## 各模式如何工作

雷神的[加速模式区分](https://www.leigod.com/help-center/84481)发表于 [2023-12-04](https://www.leigod.com/m/help/84481.html)，列出 AI 与一、二、三、九、十。其他模式结合游戏帮助页与本版「选择节点」中的模式提示核对。客户端将一和三的适用范围标为 95% 的用户环境，未给出统计依据。表中网卡、监听和路由的变化均以同一台电脑每次开始加速前的状态为基准。

| 选择项 | 官方说明或客户端提示 | 11.3.3.5 的实际行为与限制 |
| --- | --- | --- |
| AI 智能 | 客户端自动判断采用哪种加速模式。另有[按地区、网络及区服选线路和节点](https://www.leigod.com/help-center/84490)的过程。 | **已加速**。SDK 多监听两个 TCP 端口，未见新增活动网卡或大范围路由。表现接近模式一，界面未显示最终采用的编号。 |
| 一 | 进程模式，适合多数普通网络。雷神[隐私保护指引](https://www.leigod.com/legal/privacy-agreement)说明会根据进程名及签名识别游戏。 | **已加速**。两个游戏样本都出现两个额外的 SDK TCP 监听端口。原网卡继续承担默认路由，已有本机域名映射仍有效。 |
| 二 | 官方称「半路由」，与一相近，适用于部分兼容性场景。客户端提示适合个人或家庭网络。未公开哪些连接按进程或按地址处理。 | **已加速**。首次开启时观察到 `NNDivert` 驱动启动。未见新增活动网卡、大范围路由或模式一的两个监听端口。补测中 `hosts` 末尾少了一个换行，已有回环映射仍有效。 |
| 三 | 路由模式，官方说明需要虚拟网卡并使用加密。 | **已加速**。Wintun 启用，新增八条 IPv4 路由。三个公网查询都选中隧道，回环仍在本机。补测中 `hosts` 末尾少了一个换行，已有回环映射仍有效。暂停后隧道路由撤销，原网卡保留部分单地址路由。加密协议未验证。 |
| 四 | 客户端提示部分校园网可能不适用。[网吧指引](https://www.leigod.com/help-center/65850)将它列为特殊网络区服不可用时的选择，[Apex 帮助](https://www.leigod.com/help-center/69092)也有两者搭配的例子。 | **两个节点已加速**。TAP 上线，增加第二条默认路由。普通读取 `hosts` 遇到共享冲突，允许共享读取时文件长为零。暂停后恢复。未见雷神监听 80 或 443。 |
| 五、六 | 本版模式提示和所查官方资料均未给出可核实的名称或用途。 | **未确认存在可选节点**。保留编号空缺，无法判断历史上是否使用过。 |
| 七 | 客户端提示部分校园网可能不适用。[英雄联盟国服帮助](https://www.leigod.com/help-center/68033)记载了模式七匹配无响应时改试特殊网络区服或模式四的场景。 | **仅说明**。本次查看英雄联盟国服电信区「艾欧尼亚」的完整节点列表，只见 AI 和一至四。没有证据说明七与四共用 TAP 或相同的文件处理方式。 |
| 八 | 主机加速。电脑运行雷神，游戏主机与电脑须[局域网互通](https://www.leigod.com/help-center/84491)。按电脑提供的参数在 [Switch](https://www.leigod.com/help-center/67241) 或 [PlayStation](https://www.leigod.com/help-center/67239) 配置 IP、掩码、网关与 DNS，让主机流量经电脑转发。 | **电脑端已加速两次**。首次安装 Npcap，原网卡增加驱动绑定。界面提示的网关与 DNS 相同，均未出现在电脑的 IPv4 地址列表中。未验证实体主机联网。 |
| 九 | 官方归为更底层的进程模式。一、二所需驱动无法使用时可尝试，支持的功能较少。客户端提示部分校园网可能不适用。 | **仅说明**。未确认对应的驱动、Windows 过滤层或具体缺少的功能。 |
| 十 | 进程模式，面向网吧及系统、网络配置复杂的个人电脑。客户端还提到有安全限制的环境。 | **仅说明**。缺少可运行节点，无法确认与模式一在进程识别、端口或驱动上的差异。 |
| AI 防丢包一 | 弱网或网络波动场景。 | **已加速**。与一相似，新增两个 SDK TCP 监听端口，无新增活动网卡或大范围路由。 |
| AI 防丢包二 | 同上。 | **已加速**。与二相似，未增加上述监听或大范围路由。启动前 `NNDivert` 已在运行。 |
| AI 防丢包三 | 同上。 | **已加速**。与三使用同名 Wintun 接口，八条路由及四个地址的选路结果均一致。 |

雷神的 [Apex 防丢包说明](https://www.leigod.com/apex/2713.html)确认部分游戏区服有防丢包专线。三种防丢包选项在本机表现出与普通一、二、三相似的差异。这只能说明网卡、路由和监听的对应关系。未对游戏流量施加丢包，也未验证重传、冗余发包、前向纠错或多路径传输等算法。

## 模式二至四的对照

### 路由表如何影响选路

Windows 先匹配[最具体的目标前缀](https://learn.microsoft.com/en-us/windows-hardware/customize/desktop/unattend/microsoft-windows-tcpip-interfaces-interface-routes-route-metric)。同样具体的路由之间，再比较[路由跃点数与接口跃点数之和](https://learn.microsoft.com/en-us/windows/win32/api/netioapi/ns-netioapi-mib_ipforward_row2)。本次原网卡的 IPv4 默认路由一直存在，综合跃点数为 20。仅检查默认路由会漏掉模式三的变化。

模式三和 AI 防丢包三启用的接口描述均为 `utun233 Tunnel`。[Wintun](https://www.wintun.net/) 是三层虚拟网卡，使用户态程序能够收发 IP 包。以下八条路由共同覆盖首字节为 1 到 255 的 IPv4 地址。已有的更具体路由仍可优先匹配，包括局域网、回环和特定主机路由。

```text
1.0.0.0/8    2.0.0.0/7    4.0.0.0/6     8.0.0.0/5
16.0.0.0/4   32.0.0.0/3   64.0.0.0/2    128.0.0.0/1
```

模式四启用 `TAP-Windows Adapter V9`，新增的 `0.0.0.0/0` 综合跃点数为 9999。它和原网卡的默认路由前缀等长，原网卡的 20 更低。以下为 [Find-NetRoute](https://learn.microsoft.com/en-us/powershell/module/nettcpip/find-netroute) 对目标地址的实际查询结果。

| 目标 IPv4 | 模式三、AI 防丢包三 | 模式四 |
| --- | --- | --- |
| `1.1.1.1` | Wintun，`1.0.0.0/8` | 原网卡，`0.0.0.0/0` |
| `8.8.8.8` | Wintun，`8.0.0.0/5` | 原网卡，`0.0.0.0/0` |
| `223.5.5.5` | Wintun，`128.0.0.0/1` | 原网卡，`0.0.0.0/0` |
| `127.0.0.1` | 回环，`127.0.0.1/32` | 回环，`127.0.0.1/32` |

查询结果表示 Windows 路由表选出的下一步。驱动仍可能针对进程或目的地址处理流量，隧道程序也可以再次分流。仅凭选中虚拟网卡，无法推断某款游戏或全部网页最终从哪个公网地址出站。

**暂停后的单地址路由。** 原网卡上的手动 IPv4 `/32` 路由从 0 条开始。两次开启模式三后分别为 7、14 条，再开启 AI 防丢包三后为 17 条。期间模式四曾使数量从 14 增至 15，暂停后回到 14。最后一次暂停数分钟后仍能看到 17 条，Windows 记录的路由加入或变更时间与这三次开启的时间相符，下一跳均与原默认网关一致，持久路由表中没有对应条目。这类路由能让特定地址优先走原网卡。未识别这些地址的用途，也未测试退出客户端或重启后的状态。

### hosts 的内容与访问权限

普通读取失败时，另用只读句柄允许其他进程读、写、删除，核对文件流长度及路径元数据。用已知域名的回环映射做对照，同时检查系统解析和 HTTP 的实际连接目标。

| 条件 | 加速期间 | 暂停后 |
| --- | --- | --- |
| 模式一，已有一条回环映射 | 文件可读，普通请求仍到达本机 | 本轮未观察到映射丢失 |
| 模式二、三，原文件只有注释和空行 | 从 824 字节变为 822 字节，文件可读。加速稳定后可正常追加和移除回环映射 | 仍为 822 字节，逐字节比对仅少了末尾一个 CRLF |
| 模式二、三，最后一行为有效回环映射 | 从 866 字节变为 864 字节，仅少了文件末尾的 CRLF。系统解析与普通请求仍指向本机 | 模式二暂停后末尾换行仍缺失。模式三暂停前已手动补回换行并移除测试映射，未验证暂停能否自动恢复末尾换行 |
| 模式四，只有注释和空行 | 普通读取报 Win32 错误 32（共享冲突），共享读取为 0 字节 | 恢复到本次开启前的长度 |
| 模式四，原文件 866 字节，含一条有效回环映射 | 连续五次共享读取均为 0 字节。系统解析不再包含回环，普通请求连接外部地址。对同一域名显式指定回环后，本机服务仍可达 | 文件恢复为 866 字节，SHA-256 与加速前一致。解析与普通请求均回到本机 |

这里有两个独立的可观察结果。文件的共享状态会影响其他程序能否打开它，文件的可见内容会影响依赖本地映射的域名。实验未追踪雷神内部如何暂存、替换或恢复文件，也未覆盖加速期间异常退出的情况。

## 模式八如何接入游戏主机

Switch 通用节点第一次启动时要求安装主机驱动，并提示少数环境可能因此断网。确认安装后，电脑端显示加速已开启，弹出网络设置，等待检测 Switch 配置。第二次加速直接进入配置检测。两次给出的参数相同。

| 检查项 | 安装前、加速中及暂停后的差异 |
| --- | --- |
| 网络驱动 | 原网卡新增 `INSECURE_NPCAP` 绑定，显示名称为 Npcap Packet Driver (NPCAP)。暂停后驱动仍在运行，绑定和客户端的「主机驱动」开关均保持开启。 |
| 主机配置 | 提示 Switch 与电脑接在同一路由器或交换机下。建议的主机地址和网关地址在同一个 `/16` 内，网关兼作 DNS。电脑实际联网网卡位于另一个私网。 |
| 地址和路由 | 加速期间检查 Windows 的所有网络隔离区，未发现建议的网关地址或针对该 `/16` 的路由。原网卡的 IPv4 地址、默认网关及 DNS 保持不变，未见 TAP 或 Wintun 上线。 |
| 转发与端口 | 原网卡的 IPv4 转发关闭，Internet 连接共享服务未运行，`Get-NetNat` 未列出实例，未见本机 TCP 或 UDP 53 端口绑定。原网卡 IPv6 绑定仍开启。 |
| `hosts` | 从只有注释和空行的 824 字节文件开始，变为 822 字节，仍可普通读取。暂停后仍为 822 字节。补回末尾 CRLF 后，SHA-256 的前 64 位与加速前一致。模式三也出现过这一变化，无法据此区分两种模式。 |

**机制推断。** [Npcap](https://npcap.com/) 支持从网卡接收和发送数据包。结合单独给出的网关及 DNS、原网卡的新绑定和未改变的系统选路，一种与观察相符的解释是雷神在局域网链路上为主机提供虚拟网关，单独处理发往该网关的报文。这能解释电脑端没有对应的常规网卡地址或 DNS 监听。未采集实体主机的地址解析、DNS 应答或游戏数据包，无法确认由哪个模块应答、如何转换地址，也没有验证客户端提示的 NAT 类型。

## 版本、节点及复核条件

### 版本与设置

客户端「关于雷神」、Windows 安装登记和核对当日的[下载中心](https://www.leigod.com/download)均为 **11.3.3.5**。组件有独立的版本号。下表中的驱动版本取自测试系统实际登记的文件，安装目录中还有其他版本。

| 组件 | 文件版本 | 观察结果 |
| --- | --- | --- |
| `leigod.exe` | 11.2.0.7 | 文件属性中的产品版本为 11.0.23.0 |
| `leishenSdk.exe` | 11.3.3.2 | 未加速时已监听 TCP 10908 |
| `nfwfp.sys` | 1.7.1.2 | Leigod WFP Driver，未加速时已运行 |
| `tap0901.sys` | 9.27.0 9/27 | 驱动已运行，TAP 网卡在模式四时才变为已连接 |
| `wintun.sys` | 0.14 | 模式三、AI 防丢包三时运行，暂停后停止 |
| `NNDivert64.sys` | 2.2 | 文件描述为 WinDivert。首次观察到运行是在开启模式二时，暂停后仍运行 |
| `npcap.sys` | 1.60 | 通过主机驱动安装流程新增，启动类型为 System，第二次启用模式八时已运行 |

[Windows 筛选平台（WFP）](https://learn.microsoft.com/en-us/windows/win32/fwp/windows-filtering-platform-start-page)允许程序在网络栈多个位置过滤流量。[WinDivert](https://reqrypt.org/windivert.html) 支持拦截、筛选、修改及重新注入网络包。因此，进程模式可以在系统默认路由保持不变时处理选定连接。驱动已加载只能说明组件可用，不能确定哪条规则命中了哪个进程。本次也没有证据支持将「半路由」解释为固定的 TCP 与 UDP 分工。

本机「系统设置 → 加速优化」中，动态多线、IPv6 禁用、节点选择方式和关闭系统代理均开启，主机驱动在模式八安装前关闭，安装后开启。界面说明 IPv6 选项允许加速期间禁用 IPv6，停止时自动还原。关闭系统代理选项允许客户端在加速时关闭原有代理。测试开始时代理已关闭，未验证已有代理配置的处理，也未逐模式验证 IPv6。

- **动态多线**按游戏服务器所在区域为新流量调整线路。[雷神的说明](https://www.leigod.com/help-center/84451)以部分游戏配合模式一、二为例。仅凭开关开启无法判断当前游戏是否触发切线。
- **特殊网络**是可以和编号模式组合选择的区服。[绝地求生指引](https://www.leigod.com/help-center/51589)有搭配模式四的示例。
- **独享 IP**按游戏、区服与期限提供专用地址，适用范围见[用户协议](https://www.leigod.com/legal/user-server)。仅凭此服务名称无法判断本机使用的驱动。

### 实测节点

| 游戏与区服 | 线路及节点编号 | 同步加速项或范围 |
| --- | --- | --- |
| VRChat，中国港服 | 华中至香港，智能 3948、一 3732、二 2931 与 2997、三 2535 与 2375、四 2316。西南至香港，四 2085 | Steam、Twitch。3732、2997、2375、2316 用于回环映射对照 |
| 英雄联盟国服，电信区艾欧尼亚 | 华中 3213，模式一 | 与另一游戏的模式一比较 |
| 绝地求生，Steam / Epic，进不去游戏专用区服 | 华北至韩国，AI 防丢包一 2977、二 2470、三 2317 | Steam、Epic、Twitch |
| Switch 游戏通用，中国港服 | 华北至香港，模式八 3704 | 电脑端两次进入主机配置检测，未接实体主机 |

节点与模式一起变化，不能把特定节点的行为外推到所有区服。测试只启动加速，没有启动游戏、抓取游戏数据包或评估延迟和丢包率。

### 采样方法与共性

在启动前、加速期间、暂停后比较活动接口、IPv4 路由和下一跳、驱动状态、TCP 监听、UDP 端点、主网卡 DNS、当前用户的系统代理与 PAC、`hosts` 可读性和内容。加速过程中按状态变化和间隔采样，短于采样间隔的操作可能遗漏。

- 九种已开启的选项均取得过百度首页 HTTPS 200 响应。使用 `curl.exe` 禁用自身代理请求单个站点，不能代表浏览器、其他站点或特定游戏的可用性。
- 单独加速采样中，主网卡 DNS 配置保持不变，未见启用手动代理或 PAC，未见新增本地 53、80、443 的 TCP 监听或 UDP 绑定。这些观察无法排除驱动分流或针对特定进程的 DNS 处理。
- 模式一的两组额外 TCP 端口分别是 59290、59291 和 64959、64960。智能样本为 64528、64529，AI 防丢包一为 64755、64756。观察时应按进程比较端口变化，不能依赖某个固定端口号。

以下 PowerShell 命令只读检查选路、监听和文件状态。对照时应记下客户端版本、游戏、区服、模式、节点、同步加速项及当前加速状态。输出中的本机地址和网卡名称仅供本地核对。

```powershell
Get-NetIPInterface -AddressFamily IPv4 -ConnectionState Connected
Get-NetRoute -AddressFamily IPv4 -PolicyStore ActiveStore |
    Select-Object InterfaceAlias, DestinationPrefix, NextHop, RouteMetric, InterfaceMetric
Get-NetRoute -PolicyStore PersistentStore -ErrorAction SilentlyContinue |
    Where-Object AddressFamily -eq IPv4
'1.1.1.1', '8.8.8.8', '223.5.5.5', '127.0.0.1' | ForEach-Object {
    Find-NetRoute -RemoteIPAddress $_ | Where-Object DestinationPrefix |
        Select-Object InterfaceAlias, DestinationPrefix, NextHop
}
Get-CimInstance Win32_SystemDriver |
    Where-Object Name -in 'nfwfp', 'NNDivert', 'wintun', 'tap0901', 'npcap' |
    Select-Object Name, State
Get-NetTCPConnection -State Listen -OwningProcess (Get-Process leishenSdk).Id
Get-NetAdapterBinding -ComponentID INSECURE_NPCAP -ErrorAction SilentlyContinue
Get-NetIPAddress -AddressFamily IPv4 -IncludeAllCompartments |
    Select-Object InterfaceAlias, IPAddress, PrefixLength
Get-Service -Name SharedAccess
Get-NetTCPConnection -State Listen | Where-Object LocalPort -in 53, 80, 443
Get-NetUDPEndpoint | Where-Object LocalPort -in 53, 80, 443

$path = Join-Path $env:SystemRoot 'System32\drivers\etc\hosts'
foreach ($share in @([IO.FileShare]::Read, ([IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete))) {
    $stream = $null
    try {
        $stream = [IO.File]::Open($path, [IO.FileMode]::Open, [IO.FileAccess]::Read, $share)
        [pscustomobject]@{ Share = $share; Bytes = $stream.Length }
    } catch {
        [pscustomobject]@{ Share = $share; Win32Error = ($_.Exception.GetBaseException().HResult -band 0xffff) }
    } finally {
        if ($stream) { $stream.Dispose() }
    }
}
```
