# SteamVR Dashboard 复用 WebView2 的可行性

当前实现、构建方式与 VR 拖放规则见 [SteamVR Dashboard 面板](../../cmd/swd-vr/README.md)。下文保留原型阶段的测量与判断。

后续[连续滚动验证与取舍](../validation/steamvr-scroll-20261226.md)分别测量了网页变化、Windows 捕获、纹理提交和 SteamVR 合成镜像，并对照了 CEF 共享纹理。下文的动画探针和静态取帧次数仅适用于当时的负载。

本记录覆盖公开接口与本机 Windows 原型。范围仅限打开 SteamVR 菜单后查看 SWD，游戏中常驻的悬浮窗需要另行评估。

**本机已验证同一个原生客户端从 WebView2 取得 D3D11 纹理、提交 SteamVR Dashboard，并随菜单显隐暂停与恢复。** 采用虚拟头显和模拟业务数据，未验证头显最终合成画面。微软的 [WPF WebView2CompositionControl](https://learn.microsoft.com/en-us/dotnet/api/microsoft.web.webview2.wpf.webview2compositioncontrol) 也使用 `GraphicsCaptureSession` 取得浏览器画面，并提示帧率可能下降。

## 无头显实验

Windows 10.0.26300，MSVC x64，WebView2 SDK 1.0.3650.58，本机安装的 Runtime 为 159.0.4402.72。独立 C++ 探针使用从未显示的普通 Win32 窗口，加载现有 React 构建产物。回环服务沿用[内存夹具](../../webui/test-support/fixture.mjs)与[模拟状态](../../webui/e2e/api.ts)，模拟加速已启动。未连接实际下载服务、SteamVR 或 VRChat。

| 操作 | 观测 |
| --- | --- |
| 保持控制器可见，每 100 ms 改变测试标记颜色 | 两次 3 秒采样均收到 32 帧，1280 × 800 BGRA8，复制到独立 GPU 纹理后回读同一像素得到 31 种红色分量。标记更新频率限定了测试负载，无法推算帧率上限 |
| 调用 SendMouseInput | 标记收到点击与滚轮各一次。移除标记后点击“历史”再点“加速”，路由和服务端订阅均随之切换 |
| 保留捕获会话，隐藏网页并挂起 | 三轮均收到 hidden、断开块订阅、挂起成功。排空帧池后每轮 2 秒内仍收到 1 帧。恢复后每轮 2 秒收到 21、21、22 帧，订阅恢复 |
| 先关闭捕获会话和帧池，再隐藏并挂起 | 三轮均挂起成功、断开订阅。恢复后重建捕获，每轮静态首页 2 秒收到 3 帧，订阅恢复，最终纹理可读 |

第二组实验在每次请求挂起 600 ms 后开始采样。五个 WebView2 进程在三个 4 秒区间内的累计 CPU 时间分别增加约 15.6、15.6、0 ms，区间末私有提交量合计分别为 347、312、338 MiB。探针退出后五个进程均已退出。私有提交量不等于物理驻留内存。短测未覆盖长期泄漏、宿主开销、GPU 利用率或显存。原型为验证像素而额外回读，正式路径可移除此步骤。

建议面板隐藏时主动关闭捕获并挂起网页。若长期闲置，应评估释放实例与保留草稿的取舍。

## SteamVR 虚拟头显与桌面复测

使用 SteamVR 2.19.7 自带的 null 驱动，独立配置目录、日志目录和路径注册表，启动前确认没有活动 VR 会话。测试结束后确认相关进程已退出，日常使用的 steamvr.vrsettings 和 openvrpaths.vrpath 文件哈希与测试前一致。实验未启动 VRChat。

| 验证 | 结果和限制 |
| --- | --- |
| Dashboard 纹理 | 创建主面板和缩略图成功。首次收到 36 次成功提交，尺寸为 1280 × 800。后续通过 GetOverlayTexture 取得 D3D11 资源视图，比较第 0 级纹理和提交前的 BGRA 数据。核对的是面板纹理，未经过头显最终合成 |
| 静态画面更新 | 初次回读仍见已移除的动态标记。延长虚拟头显唤醒时间、关闭待机暂停、增加动画负载并补交 8 帧后，回读一致。保留其他条件、取消补交、等待 650 ms 后再次比较，1,024,000 个像素全部一致。无法单独归因于待机，当前证据也不足以要求静态页重复提交 |
| 系统菜单初测 | ShowDashboard 调用后三项可见性查询均为假。系统网页组件日志显示 CEF 消息循环启动后立即结束。后续分离启动与面板显示，见下方复测 |
| 普通 Overlay 对照 | 最后一轮两次显示和隐藏均收到 500、501 事件。另做 5 轮普通 Overlay 显隐查询，逐轮关闭捕获、挂起、恢复、重建并重新提交成功。此对照无法替代系统菜单切页 |
| 桌面预览与输入 | 隐藏的 DXGI 交换链完成 9 次呈现。把 960 × 600 客户区点击转换为 OpenVR 左下原点坐标，再转回 1280 × 800 网页坐标，确认历史页和加速页路由与订阅切换。未验证真实手柄、文字输入和显示器切换 |
| 持续变化画面 | 用 requestAnimationFrame 改变页边框，跳过逐帧 CPU 回读，2 秒内取得 97 帧。该结果包含探针轮询开销，不能推算头显帧率或游戏性能 |
| 桌面反复挂起 | 30 轮均挂起并恢复，块订阅打开和关闭各 32 次（含初次加载和导航）。从开始轮询重建后的帧池到取到首帧，中位数 16 ms，P95 和最大值均为 31 ms。未计入创建 WebView2、重建帧池及重新取得业务数据的时间 |

### Dashboard 激活复测

判断标准为系统菜单可见、指定面板被选中、主面板可见，即 `IsDashboardVisible`、`IsActiveDashboardOverlay`、`IsOverlayVisible` 同时为真。按以下顺序定位失败。

1. 移除 WebView2，改用两个纯色面板，仍连续 10 秒三项均为假。初测诊断程序处于 Windows 低完整性级别，查询本地应用数据目录返回拒绝访问。由探针带起的 SteamVR 网页组件使用相对缓存路径，CEF 消息循环立即结束。后续确认了完整性级别的来源，未单独证明缓存路径是唯一原因。
2. 先用官方 `vrstartup.exe` 启动隔离的 null 驱动会话。此时 SteamVR 网页组件使用本地应用数据目录并持续运行。原生探针连接该服务仍收到 Windows 错误 5。改用 Python OpenVR 绑定以 `VRApplication_Background` 连接已运行的服务，避免探针启动另一个服务。未改变系统权限。
3. 首次房间设置向导运行时，菜单可见，但两个面板都不能选中。仅关闭本次隔离会话的向导，不执行校准，保留虚拟设备校准状态 201。再请求 SWD、对照面板、SWD，三次均满足全部判断条件。此结论仅适用于无头显实验，使用真实设备时应正常完成房间设置。
4. 以隐藏 WebView2 实时输出代替保存的画面。通过测试文件传递 1280 × 800 像素并由 `SetOverlayRaw` 提交。模拟点击转到历史页后，切换到对照面板、切回、关闭整个菜单、重开并返回加速页。两次隐藏均验证网页挂起、历史订阅断开，恢复后重新订阅并取得新帧。该通路有 CPU 回读和文件开销，不用于评估正式渲染性能。

### 原生 D3D11 与菜单联动复测

初测 EXE 继承了构建目录的低完整性标签。对照同一份诊断源码，原位置进程的完整性值为 4096，查询本地应用数据目录返回 `0x80070005`。在普通 Windows 用户临时目录构建时，进程完整性值为 8192，查询成功。未更改目录权限或系统策略。保留官方启动方式，原生客户端通过 `VRApplication_Background` 连接已有运行时，避免自动拉起另一套服务。

原生探针直接从捕获帧复制到自有 D3D11 纹理并调用 `SetOverlayTexture`。正常传帧无需文件中转或 CPU 像素上传，仅在测试检查点回读比对。先创建网页再打开面板的版本通过全流程，但启动时多了一次挂起与恢复。改为注册面板后等待可见，再创建 WebView2，也通过全流程。后者从观察到面板可见到首次纹理提交的单次记录为 703 ms，未计量页面可操作时间。

| 检查点 | 结果 |
| --- | --- |
| 初次打开加速页、模拟点击进入历史页、切回 SWD、关闭菜单再打开、返回加速页 | 五次均为菜单可见、SWD 选中且面板可见。逐次核对 1280 × 800 像素，差异均为 0，另确认导航后画面和路由有变化 |
| 切到对照面板 | 系统菜单仍可见，历史订阅关闭，网页挂起，提交计数保持在 43，切回后恢复订阅并收到新帧 |
| 关闭系统菜单 | 系统菜单不可见，历史订阅关闭，网页挂起，提交计数保持在 46，重新打开后恢复订阅并收到新帧 |

计数来自按需创建网页的单次运行，判断依据是隐藏期间计数不变。头显中的文字清晰度、实际手柄坐标与焦点、多显卡、设备重建、显存和游戏帧时间尚未覆盖。

## 画面路径

以下是依照接口设计的候选组合，各环节能否在同一设备上稳定协作仍需实测。

1. **承载网页。** 在带消息循环的 [STA 线程](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/threading-model)上创建普通 Win32 宿主窗口。[CreateCoreWebView2CompositionController](https://learn.microsoft.com/en-us/microsoft-edge/webview2/reference/win32/icorewebview2environment3) 要求有效父窗口，明确排除仅接收消息的 `HWND_MESSAGE`。实验时先保留可见宿主作为对照，再隐藏宿主，保持网页控制器可见。测试目标是让用户无需看到桌面窗口。
2. **指定捕获对象。** 将 [RootVisualTarget](https://learn.microsoft.com/en-us/microsoft-edge/webview2/reference/win32/icorewebview2compositioncontroller) 设为 `Windows.UI.Composition.ContainerVisual`，用 `Bounds` 设置网页大小。选择这种合成对象，便于将它传给 [GraphicsCaptureItem.CreateFromVisual](https://learn.microsoft.com/en-us/uwp/api/windows.graphics.capture.graphicscaptureitem)（Windows 10 1809 起提供），只捕获自己的网页视觉树。不要把同样可用于 WebView2 的传统 `IDCompositionVisual` 当作该方法的入参。
3. **取得画面并提交。** 用 [Windows Graphics Capture 帧池](https://learn.microsoft.com/en-us/windows/uwp/audio-video-camera/screen-capture)接收 [Direct3D 表面](https://learn.microsoft.com/en-us/uwp/api/windows.graphics.capture.direct3d11captureframe)，通过 [DXGI 互操作](https://learn.microsoft.com/en-us/windows/win32/api/windows.graphics.directx.direct3d11.interop/ns-windows-graphics-directx-direct3d11-interop-idirect3ddxgiinterfaceaccess) 取得 D3D11 纹理。原型可先在 GPU 上复制到应用管理的纹理，验证格式、帧池回收和同步后，再考虑减少复制。用 [OpenVR 的 CreateDashboardOverlay 和 SetOverlayTexture](https://github.com/ValveSoftware/openvr/blob/master/headers/openvr.h) 提交主面板画面。此路径有机会避免逐帧 CPU 回读，不能预设零复制。
4. **传递输入。** 通过 [OpenVR](https://github.com/ValveSoftware/openvr/blob/master/headers/openvr.h) 设置鼠标输入和 `SetOverlayMouseScale`，从 `PollNextOverlayEvent` 读取事件。转换到网页控制器坐标，经 [SendMouseInput](https://learn.microsoft.com/en-us/microsoft-edge/webview2/reference/win32/icorewebview2compositioncontroller) 传递移动、按下、释放和滚轮。用四角点击、滚动列表和下拉菜单核对坐标、缩放与焦点。文本输入、系统文件选择器和新窗口应分别验证。

两个容易混淆的接口都不宜作为首选。[实验性 TextureStream](https://learn.microsoft.com/en-us/microsoft-edge/webview2/reference/win32/icorewebview2experimentaltexturestream?view=webview2-1.0.4015-prerelease) 让宿主向网页提供纹理，无法据此取得合成后的整页画面。[CapturePreview](https://learn.microsoft.com/en-us/microsoft-edge/webview2/reference/win32/icorewebview2#capturepreview) 异步写入编码图像流，适合单张截图。连续提交给 OpenVR 还需要解码转换。

## 可参考的实现与分发成本

- [C++ 取帧示例](https://gist.github.com/pabloko/5b5bfb71ac52d20dfad714c666a0c428)演示了从 WebView2 合成对象取得 D3D11 纹理的过程。示例使用桌面窗口接收输入，不能证明隐藏宿主和 SteamVR 输入同时可用。
- [flutter-webview-windows](https://github.com/jnschulze/flutter-webview-windows) 采用类似的捕获路径。其[窗口创建代码](https://github.com/jnschulze/flutter-webview-windows/blob/main/windows/webview_windows_plugin.cc#L191-L198)以 `HWND_MESSAGE` 为父级创建窗口，再把**新窗口的句柄**传给[合成控制器](https://github.com/jnschulze/flutter-webview-windows/blob/main/windows/webview_host.cc#L86-L90)。这与直接传入 `HWND_MESSAGE` 有区别。微软文档没有保证这种窗口层级下的焦点和可访问性行为，原型宜先用普通宿主窗口。
- SWD 的[产品构建](../development.md)关闭了 cgo，[Portable 包](../packaging.md)无需外部运行库。建议先用独立的 Windows x64 小程序请求现有本地 Console 地址，验证捕获、输入和显存释放，保持 Go 主程序的构建方式。若正式采用，需另行评估原生组件的构建、许可和打包成本。
- 使用 [Evergreen Runtime](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/distribution) 可免于随包携带完整浏览器。按需检测运行时，缺失时仍允许照常使用桌面版。显式选择可写的[用户数据目录](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/user-data-folder)，并检查依赖 [localStorage](../../webui/src/hooks.tsx) 和 [sessionStorage](../../webui/src/app.tsx) 的提示。嵌入页和桌面浏览器可能分别保存这些状态。

## 便携版面板的启动方式

便携版保留每两秒一次的轮询。托盘模式下，若随包提供面板程序，SWD 会在启动时立即检查当前 Windows 会话，随后定时检查。发现 SteamVR 合成器后，SWD 启动面板并传入本次 WebUI 地址。这种方式兼容两种启动顺序，移动便携目录也无需更新 SteamVR 应用清单。复用 VRChat 的进程句柄等待可以获知已发现的进程何时退出，但首次发现仍需检查。

在 SteamVR 未运行、系统约有 255 个进程和 16 个逻辑核的 Windows 机器上，连续调用 `SteamVRCompositor` 三轮，每轮 600 次。各轮平均每次消耗 1.38～1.46 ms 进程 CPU 时间。按两秒一次折算，每小时约消耗 2.5 秒 CPU 时间，相当于单个逻辑核的约 0.07%，或整机 CPU 容量的约 0.004%～0.005%。另按实际间隔采样 40 秒，共 20 次，单次调用从开始到返回平均耗时 2.55 ms。该轮进程 CPU 计数器报告的增量为零，因此占用率取自连续测量的折算值。本次未测整机功耗。

可选方案是向 SteamVR 注册 Dashboard Overlay 应用清单。先开 SWD 时，由 SteamVR 通过 `SetApplicationAutoLaunch` 配置的自动启动机制拉起面板；先开 SteamVR 时，SWD 可在启动时调用 `LaunchDashboardOverlay`。这样可以省去定时检查，但需要让独立启动的面板找到当前 SWD 会话，并在便携目录移动后更新清单注册路径。这两种启动顺序尚未用注册方案验证。参见 [Valve OpenVR 应用接口](https://github.com/ValveSoftware/openvr/blob/v2.18.4/headers/openvr.h)。

## 回到游戏后的开销

以 [OpenVR 主面板的 IsOverlayVisible 与 OverlayShown / OverlayHidden](https://github.com/ValveSoftware/openvr/blob/master/headers/openvr.h) 为准。仅判断整个菜单是否打开会遗漏用户切换到其他标签页的情形。缩略图不适用这一可见性查询，可使用静态图标。

| 状态 | 建议动作 | 验证依据 |
| --- | --- | --- |
| 尚未打开 | 仅注册面板，推迟创建网页和捕获会话 | 测首次打开到可操作的延迟 |
| 正在查看 | 恢复网页、开启捕获，收到新帧才提交 | 对照网页时间戳、捕获帧和头显显示，确认交互后仍有更新 |
| 切到其他页或关闭菜单 | 停止捕获和提交，设置 [IsVisible=false](https://learn.microsoft.com/en-us/microsoft-edge/webview2/reference/win32/icorewebview2controller)，按需尝试 [TrySuspend](https://learn.microsoft.com/en-us/microsoft-edge/webview2/reference/win32/icorewebview2_3) | 验证捕获、提交计数停止增长，记录挂起结果、CPU、GPU、显存和进程组内存 |
| 再次打开 | 恢复可见并重新获取最新状态，避免旧帧误导 | 反复切换，检查订阅重连、首帧延迟及资源是否累积 |

控制器隐藏会停止网页绘制并限制部分活动。挂起可能失败，也可能要等脚本运行完。保留页面仍可能占用内存。是否在闲置时销毁页面，应结合实际内存收益、重新加载延迟及未保存表单的影响决定。

现有 [实时订阅](../../webui/src/realtime-stream.ts) 在收到页面隐藏通知后关闭 WebSocket。应在真实 WebView2 中记录 `visibilitychange`、`document.hidden` 和服务端连接数，特别检查挂起前是否完成断开。不能仅依据 SteamVR 面板消失推断网页已停。以上实验可先在隔离 Console 和 SteamVR Dashboard 中完成，无需启动 VRChat。

## 可见面板的输入与取帧节奏

在 SteamVR 2.19.7 的 null 驱动下，用恒定双眼画面的 D3D11 场景、当前 WebUI 和模拟首页数据做了三组交叉对照。每次运行重新启动面板，采集约 24 秒静态页面并测量 24 次模拟点击。每组内的每种方式各运行两次，因此下表每个 P95 值汇总 48 次点击。第一组比较四种方式，共 8 次运行、192 次点击；第二组和第三组各比较两种方式，各 4 次运行、96 次点击。合计 16 次运行，384 次点击均匹配到预期变色像素。

从向 OpenVR 队列投递模拟手柄按键开始计时，以首次成功提交包含预期变色像素的纹理为终点。回读只用于确认点击结果。每次运行还覆盖首次打开、切换 Dashboard 标签、关闭菜单及快速切回。预实验曾因虚拟手柄移出小靶区、系统菜单尚未识别新注册的面板而失败；正式采样使用全页测试命中区，并先确认菜单登记完成。

| 组别 | 同一会话内比较的两种方式 | 静态取帧尝试次数/秒 | 点击反馈 P95 |
| --- | --- | ---: | ---: |
| 第一组 | 5 ms 等待、反复查询可见性 → 5 ms 等待、使用显隐事件 | 62.8 → 62.9 | 45.4 → 42.1 ms |
| 第一组 | 16 ms 等待、使用显隐事件，定时取帧 → 帧到达时唤醒宿主取帧 | 36.0 → 0 | 64.2 → 50.6 ms |
| 第二组 | 使用显隐事件，5 ms 等待 → OpenVR 帧同步 | 62.8 → 78.7 | 46.6 → 37.1 ms |
| 第三组 | OpenVR 帧同步，每帧尝试读取 → 收到宿主线程的帧通知才读取 | 78.7 → 0 | 36.8 → 38.1 ms |

三组的静态采样窗口内均未提交新纹理。最后一组的两种方式都随合成器每秒醒来约 79 次，宿主 CPU 分别占单个逻辑核的 0.59% 和 0.72%。为此增加帧通知订阅没有测出额外 CPU 收益。面板采用显隐事件和 OpenVR 帧同步，继续在宿主线程尝试读取新帧。上述延迟未包含真实手柄和头显最终显示。现行运行规则见[面板显隐与画面更新](../../cmd/swd-vr/README.md#面板显隐与画面更新)。

### 恢复已挂起网页时的首击

另做一次输入顺序回归。交替从其他 Dashboard 标签和已关闭的菜单重开面板，各 8 次。外部客户端一观察到主面板可见，就向其 OpenVR 队列投递一次按下和释放，以网页收到 `click` 为准。原循环在 WebView2 恢复前取走了输入，首击到达 0/16 次；改为读到显示事件后先恢复 WebView2，再继续读取队列，首击到达 16/16 次。两版在页面稳定显示后的对照点击都到达 16/16 次，挂起期间的对照点击都到达 0/16 次。这次回归单独计数。

### 隐藏后释放纹理与显存

以 `b8d01b43` 为基线，在 SteamVR 2.19.7 的 null 驱动、RTX 5090 D v2 和 D3D11 双眼测试场景中测量。每次启动独立的面板和 WebView2 配置，加载同一模拟首页，关闭菜单并确认场景取得焦点、首页订阅断开、网页已挂起。四次运行均在挂起至少 32 秒后做两次空操作，再对同一个隐藏面板分步释放资源。全部资源采样结束后才回读纹理。

| 操作 | 宿主 WDDM 专用显存计数（MiB） | 宿主 DXGI 本地显存用量（MiB） |
| --- | ---: | ---: |
| 两次空操作 | 四轮均为 45.6 | 两轮为 36.0，另两轮为 11.0 |
| 只清除 OpenVR 绑定并释放目标纹理 | 与操作前相同 | 与操作前相同 |
| 保留目标纹理，清除上下文状态并调用 `Trim`（其中两轮） | 45.6 → 36.8 | 36.0 → 27.2 或 11.0 → 11.0 |
| 释放目标纹理后调用 `Trim`（四轮最终状态） | 45.6 → 32.8 | 两轮 36.0 → 23.1，另两轮在 11.0 附近 |

WebView2 子进程的专用显存计数在各轮分步操作期间维持原值（174–188 MiB）。反复开合 12 次时，四轮宿主 WDDM 进程计数均持续增长，DXGI 本地用量在第 6 到第 12 次之间均持平。整卡同期有其他负载，无法从整卡波动计算面板独占的物理显存。[DXGI 用量口径](https://learn.microsoft.com/en-us/windows/win32/api/dxgi1_4/ns-dxgi1_4-dxgi_query_video_memory_info) · [Windows 进程显存计数的已知限制](https://learn.microsoft.com/en-us/troubleshoot/windows-client/performance/gpu-process-memory-counters-report-wrong-value)

隐藏面板时，成功解除 OpenVR 绑定后才释放目标纹理。无论解绑是否成功，宿主都会清除 D3D11 上下文绑定并通知驱动回收缓存。重新显示时，现有取帧路径按需创建目标纹理。驱动可以在恢复渲染时重建缓存。[DXGI 的空闲缓存回收说明](https://learn.microsoft.com/en-us/windows/win32/api/dxgi1_3/nf-dxgi1_3-idxgidevice3-trim)

另用两个进程交叉对照保留与释放纹理，两种方式各做 16 次正式重开，覆盖关闭菜单和切换标签。32 次均恢复原文档、未保存的测试输入及首页订阅，实际提交到 OpenVR 的纹理中也都读到了本次显示的新颜色。调用 `ShowDashboard` 到成功提交首帧的中位数分别为 163、126 ms。像素校验在提交后执行，计时终点未包含真实头显显示。

又启动两个独立面板，分别在清理 D3D 资源之前和之后断开 WebView2 可视树，两轮均未看到这一步额外降低宿主本地显存或浏览器进程专用显存计数。随后在每个进程中交错测试三种隐藏策略，共 36 次重开，均核对了草稿和新颜色。

| 隐藏策略 | 重开次数 | 首帧提交中位数 | 范围 |
| --- | ---: | ---: | ---: |
| 保留纹理和缓存 | 12 | 128 ms | 101–204 ms |
| 保留纹理，回收缓存 | 12 | 144 ms | 92–192 ms |
| 释放纹理并回收缓存 | 12 | 104 ms | 96–151 ms |

最后在这两个进程内关闭已挂起的 WebView2 控制器并释放其引用，保留原生宿主和 OpenVR 面板。两次均观察到六个 WebView2 子进程退出。进程组私有提交量分别减少 305.5、306.0 MiB，工作集之和仅减少 18.6、16.9 MiB，进程组专用显存计数分别减少 176.8、176.2 MiB。工作集可能重复统计共享页。关闭控制器会结束原页面，两次独立配置的冷启动从请求显示到测试输入和首页订阅均就绪耗时 817、856 ms。日常切回游戏保留网页和未保存的编辑。

用未加探针的优化版 Release 包再测，从未打开时，面板进程组工作集为 21.5 MiB，私有提交为 5.8 MiB，专用显存计数为零。打开一次、切回场景并挂起 32 秒后，两次采样均约为 86.8、341.5、4.9 MiB。此时整卡专用显存已用约 24,020 MiB，单次显存读数不能外推为日常值。在原网页仍保留的热恢复测试中，面板重新可见时立即投递的 16 次首击全部到达，挂起时的 16 次对照点击均未到达。该轮有 4 次从宿主恢复到首帧提交耗时 1.7–2.4 秒。

为复核慢帧，在同一会话同时注册基线和优化版面板，两批交换 OpenVR 注册键，交错从场景和控制标签重开。去掉每批每版的首次冷启动后，各计 24 次。重开前整卡已用 23,909–23,991 MiB，总量 24,455 MiB。基线与优化版从请求显示到提交首帧的中位数分别为 129、167 ms，最长为 660、796 ms。从宿主收到显示事件开始计时，两版中位数均为 31 ms。这次未复现秒级慢帧，其原因仍未定位。隐藏时释放资源可减少宿主显存占用，显存紧张时重开可能更慢。本测试使用虚拟头显，未测游戏帧时间。

以上数据来自隐藏期间持续保留网页的版本或分步关闭控制器的实验。当前采用[固定一分钟的保留期限](../../cmd/swd-vr/README.md#面板显隐与画面更新)。

在隔离的虚拟头显中，用独立的 OpenVR 注册键验证 Release 构建。切到其他标签 35 秒后返回，仍是同一文档、同一份测试输入和原来的 6 个 WebView2 子进程。随后连续两次关闭菜单，以外部请求隐藏为起点，分别在 60.23、60.17 秒观察到网页关闭。期间打开其他标签没有延后关闭。两轮的 WebView2 子进程都降至零，宿主 PID 和菜单入口保持不变。从原入口重新请求显示，到确认新文档、1280 × 800 纹理和首页订阅就绪，分别耗时 437、474 ms，随后投递的点击均送达。这是同一宿主和浏览器配置下的两次重建，耗时未包含头显最终显示。

另一次在收到超时关闭日志后立即从原入口打开，未等待浏览器子进程退出。从请求显示到首帧提交并恢复首页订阅耗时 608 ms。

另用测试构建在第一次隐藏时向 OpenVR 传入无效的解绑句柄，使真实面板继续绑定原纹理。连续隐藏一分钟后，WebView2 子进程退出，仍可通过宿主持有的引用读取旧纹理描述。冷重开后，新 D3D11 设备成功提交替代纹理，再次隐藏时正常解绑。另一组在第一次解绑失败后直接退出，确认销毁面板时仍持有旧纹理。该实验覆盖宿主引用的生命周期，未测解绑失败在真实头显中的视觉表现。

## Windows 面板项目的 OpenVR 分发方式

- OVR Advanced Settings 的 [CMake 配置](https://github.com/OpenVR-Advanced-Settings/OpenVR-AdvancedSettings/blob/master/CMakeLists.txt#L319-L324)将 OpenVR 声明为共享库，分别指定 Windows 导入库和 DLL。[安装规则](https://github.com/OpenVR-Advanced-Settings/OpenVR-AdvancedSettings/blob/master/CMakeLists.txt#L641-L648)将 DLL 放到可执行文件旁。
- Desktop+ [链接 openvr_api.lib](https://github.com/elvissteinjr/DesktopPlus/blob/master/src/DesktopPlus/DesktopPlus.vcxproj#L98)，并将[含 openvr_api.dll 的资源目录](https://github.com/elvissteinjr/DesktopPlus/tree/master/assets)按[项目构建规则](https://github.com/elvissteinjr/DesktopPlus/blob/master/src/DesktopPlus/DesktopPlus.vcxproj#L231-L235)复制到输出目录。

两个项目都随程序提供 OpenVR 客户端 DLL。判断链接方式时要同时核对库定义和分发文件，单看 Windows 的工具链参数或 .lib 扩展名无法区分静态库和导入库。

## OpenVR 静态链接试编

[Valve 的顶层 CMake](https://github.com/ValveSoftware/openvr/blob/v2.18.4/CMakeLists.txt) 默认关闭 `BUILD_SHARED`，在 Windows 静态构建时定义 `OPENVR_BUILD_STATIC`。[库目标](https://github.com/ValveSoftware/openvr/blob/v2.18.4/src/CMakeLists.txt)包含客户端入口、路径处理和 JsonCpp 等源码。Canary 5 曾通过 DLL 导出定义生成导入库。`/MT` 控制 MSVC 运行库的链接方式。

以 Canary 5 的 Windows x64 面板为基线，使用 MSVC 14.44、`/O2 /MT` 和相同面板资源。单独编译 OpenVR 2.18.4 的九个 C++ 源文件，定义 `WIN32`、`WIN64`、`VR_API_PUBLIC`、`VRCORE_NO_PLATFORM`、`OPENVR_BUILD_STATIC`，再给面板定义 `OPENVR_BUILD_STATIC` 并用生成的静态库替换导入库。两组均按 ZIP 条目压缩长度统计，仅计面板及 OpenVR 客户端。

| 构建 | 解压后字节 | 压缩后字节 |
| --- | ---: | ---: |
| 原面板和 Valve DLL | 1,176,216 | 560,695 |
| 静态面板 | 743,424 | 334,666 |

静态样本的 PE 导入表和实际进程模块均未出现 `openvr_api.dll`。虚拟头显下验证了菜单注册、1280 × 800 纹理、隐藏、重开及退出。进程仍然加载 SteamVR 的 `vrclient_x64.dll`，符合 [Valve 运行时加载代码](https://github.com/ValveSoftware/openvr/blob/v2.18.4/src/openvr_api_public.cpp)。没有对比帧率、内存或冷启动耗时。体积差包含预编译 DLL 与本地编译选项的差异。

Canary 6 起，开发包采用静态链接。构建和维护步骤以[面板开发说明](../../cmd/swd-vr/README.md)为准。

### 静态链接的长期维护

抽查 Valve 的 [v1.26.7](https://github.com/ValveSoftware/openvr/blob/v1.26.7/src/CMakeLists.txt)、[v2.2.3](https://github.com/ValveSoftware/openvr/blob/v2.2.3/src/CMakeLists.txt)、[v2.5.1](https://github.com/ValveSoftware/openvr/blob/v2.5.1/src/CMakeLists.txt)、[v2.12.14](https://github.com/ValveSoftware/openvr/blob/v2.12.14/src/CMakeLists.txt)、[v2.15.6](https://github.com/ValveSoftware/openvr/blob/v2.15.6/src/CMakeLists.txt) 和 [v2.18.4](https://github.com/ValveSoftware/openvr/blob/v2.18.4/src/CMakeLists.txt)。六份 `src/CMakeLists.txt` 内容相同，顶层构建文件的差异仅为最低 CMake 版本从 2.8 升至 3.12。此比较限于构建规则，不代表接口或实现相同。

另用 v2.18.4 原版 CMake 文件、CMake 3.31、Ninja 和 MSVC x64 验证。沙盒中默认编译器探测报 C1902，普通用户环境指定 Release 探测后生成 `bin/win64/openvr_api64.lib`，与定义 `OPENVR_BUILD_STATIC` 的面板链接成功，导入表无 OpenVR DLL。该产物仅做链接检查，前述虚拟头显测试使用手工编译的静态库。

以上为切换前的试编记录。当前构建直接复用上游静态库目标，试编的手工源码清单和导入库生成步骤已停用。
