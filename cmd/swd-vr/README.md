# SteamVR Dashboard 面板

Windows x64 桌面程序在托盘模式下，从 `SWD.exe` 所在目录查找 `runtime/steamvr/SWD-VR.exe`。面板存在时，SWD 监测当前 Windows 会话里的 SteamVR 合成器，注册 Dashboard 入口，并在 SteamVR 重启后重连。面板首次显示时才创建 WebView2 与捕获纹理。运行阶段与输入诊断写入当前实例的程序日志。

SteamVR 关闭时，合成器进程可能比面板晚退出。此时若重连收到 OpenVR 的 `VRInitError_Init_ShuttingDown`（119），面板记录 `steamvr_shutting_down` 并正常退出。其他初始化失败仍记录 `steamvr_init_failed` 警告并返回退出码 5。主程序继续按原有规则监测和重连。

## 原生通知

桌面主程序持有的 [`vrtoast.Sender`](../../internal/desktop/vrtoast) 提供 `Show(title, body) error`，用于[加速通知](../../docs/console.md#开始加速)。调用时复用已注册的面板和图标，由 SteamVR 展示临时通知，无需打开 Dashboard 或创建 WebView2。标题必填，正文可省略。各行空白合并为空格，标题和正文以换行分隔，合计按 UTF-8 字符边界截到 255 字节。日志只记录投递结果，不含通知内容。

调用方应避开界面线程和播放请求路径。返回成功表示 OpenVR 已接受通知，实际显示和声音由运行时决定。面板未连接或版本不支持时返回 `ErrUnavailable`。同一时间只投递一条，等待回执期间的其他调用返回 `ErrBusy`。写入后等待回执最多 2 秒，超时后仍可能显示，收到迟到的回执或面板断开后解除忙状态。断开后不重发。

通知图标、标题和正文的合成效果优先按下节的[虚拟头显验证](#虚拟头显验证)检查。普通测试不发送通知。使用已连接的实体头显时，先按下文构建面板，确认 SteamVR 正在运行且没有其他 SWD 面板占用菜单入口。在仓库根目录执行以下命令。测试会启动面板、请求一条中文通知、核对投递回执并关闭面板。可同时在头显中查看显示效果。

```powershell
$env:SWD_VR_TOAST_PANEL = (Resolve-Path ./artifacts/steamvr-panel/SWD/runtime/steamvr/SWD-VR.exe).Path
try {
    ./scripts/with-test-temp.ps1 node scripts/go-patches.mjs test -tags=no_easytier ./cmd/still-wanna-dance-console -run '^TestNativeSteamVRNotification$' -count=1 -v
} finally {
    Remove-Item Env:SWD_VR_TOAST_PANEL
}
```

## 虚拟头显验证

验证 SteamVR 行为时优先使用本机运行时和隔离的 `null` 驱动。遇到 `HmdNotFound` 时先检查隔离会话。按[虚拟头显验证指南](../../docs/steamvr-validation.md)选择[面板点击与重开](../../docs/steamvr-validation.md#面板点击与重开)、[通知显示](../../docs/steamvr-validation.md#通知显示)、[画面更新与滚动](../../docs/steamvr-validation.md#画面更新与滚动)或[显卡选择](../../docs/steamvr-validation.md#显卡选择)流程。

## 面板显隐与画面更新

注册时读取一次主面板可见性，之后从同一条 OpenVR 事件队列接收显隐和手柄输入。面板可见时，宿主通过 `WaitFrameSync` 跟随 SteamVR 的更新节奏。每轮先处理消息和输入，再从双缓冲捕获池取最新可用帧，有新帧才提交一次纹理。同步等待最长 50 ms，以便合成帧暂停时仍能处理隐藏和退出事件。

每次开启捕获时，若 Windows 支持 `MinUpdateInterval`，宿主将最短更新间隔设为 1 ms，让连续滚动时的网页变化能及时进入捕获池。较早版本的 Windows 使用系统默认间隔。

1 ms 只缩短允许的更新间隔，静止页面可以没有新帧。选择这个值、优先取最新帧和不另设提交上限的依据见[连续滚动验证与取舍](../../docs/validation/steamvr-scroll-20261226.md)。

切回游戏或其他 Dashboard 标签时，SWD 保留网页 60 秒。期间重新选中 SWD 会恢复原页面，下次离开时重新计时。在其他标签间切换不会续期。

连续隐藏满 60 秒后，宿主关闭网页并保留 SteamVR 菜单入口。下次打开时，面板重新加载关闭前的地址，恢复网址中记录的页面和子标签。仅留在原网页里的筛选条件、滚动位置和未保存输入会丢失。地址只保留在面板进程内存中。面板进程重启、无法读取地址或地址不属于当前 SWD 实例时，面板从首页打开。

隐藏时，宿主关闭捕获会话和帧池，尝试解除主面板的纹理绑定，再通知 D3D11 回收空闲缓存并尝试挂起 WebView2。面板持有最后一次成功提交的纹理，直到成功解绑、成功提交替代纹理或面板销毁。解绑失败时，网页仍按期关闭。页面保留期间每 40 ms 检查面板事件和关闭期限。网页关闭后恢复首次打开前的 100 ms 事件检查。重新显示时按需创建网页和目标纹理，收到新帧后提交。

## 渲染分辨率与网页缩放

当前版本将以下两个值固定在实现中，不提供用户配置项。后续可根据实机上的文字清晰度、控件可读性和渲染开销调整取值。

- **渲染分辨率为 1280 × 800 像素**，决定提交给 SteamVR 的面板纹理尺寸。
- **网页缩放为 100%**，沿用 WebView2 的默认倍率（1.0），决定文字和控件在面板内的显示比例。

用户仍可在 SteamVR 中调整面板的物理大小。拉大或缩小面板时，渲染分辨率和网页缩放均保持上述取值。

每次创建 D3D11 设备时，面板通过 OpenVR 的 `GetDXGIOutputInfo` 查询显卡索引，按 DXGI 枚举顺序选用该显卡创建捕获帧池和提交纹理。程序日志记录选用的索引和显卡名称。SteamVR 未提供有效索引时，面板记录警告并使用 Windows 默认显卡。如果 SteamVR 已指定显卡，但枚举或创建设备失败，面板会记录失败阶段并结束本次运行。

## 新窗口与导航

SteamVR Dashboard 只显示主 WebView 的画面。WebView2 默认打开的桌面弹窗在面板内不可见，还会为新页面占用资源。因此宿主统一处理 `NewWindowRequested`，将请求标记为已处理。这个规则同时覆盖 `target="_blank"` 链接和脚本的 `window.open()`，以后新增入口也适用。宿主只需维护一个处理点，WebUI 可以继续与桌面版共用链接和文案。

这一选择接受一个交互取舍：用户仍能看到“独立窗口打开”等入口，点击后停留在原页，没有额外提示。规则按打开方式生效，同源帮助页请求新窗口时也会被拦截。当前窗口的导航继续由已有的本地地址限制处理。

Canary 4 已用真实 SteamVR 运行时、虚拟头显和本地测试页做过对照。拦截前，链接和脚本请求的两个弹窗都加载了目标页；拦截后，两者均未加载目标页，同窗口链接仍能完成导航。

## VR 下拉菜单

面板只捕获 WebView2 的主画面，系统弹出的下拉列表可能看不到，也无法用手柄点选。面板脚本让 Fluent Select 使用 `appearance: base-select`，将选项绘制在网页内，沿用原有表单事件和 Fluent 下拉箭头。该模式按当前选项文字计算宽度，因此面板统一为下拉框保留至少 8rem，避免切换短选项时相邻控件移动。桌面浏览器继续使用默认下拉列表。

## VR 拖放规则

VR 页面默认关闭 HTML 原生拖放，包括链接、图片和已选文字。菜单文字关闭划选，普通正文和输入框保留选区。滑块、视频进度条、滚动条和时间轴平移继续使用各自的指针处理。桌面浏览器沿用原页面行为。

当前业务组件的白名单为空。增加需要原生拖放的功能时，在实际拖动源上同时声明 `draggable="true"` 和 `data-swd-vr-drag`，例如排序把手。面板嵌入的 [panel.js](panel.js) 将拖放规则应用于顶层 SWD 页面及其同源子页面。SteamVR 虚拟键盘仅支持顶层页面的输入框；网络页内嵌的代理面板使用自身的输入交互。

## 开发与验证

面板从源码编译 OpenVR 客户端和 [OpenWebView2Loader](https://github.com/jchv/OpenWebView2Loader/tree/fb3a1687029b986b235dc64d98b395d0cd581494)。面板和 Loader 均使用同一版微软 SDK 的 WebView2 接口头文件。运行时仍由本机提供 SteamVR 和 Evergreen WebView2 Runtime。使用 Windows x64、Visual Studio 2022 的 C++ 桌面开发工具、Windows SDK 10.0.26100 或更高版本和 C++ CMake 工具（CMake 3.24 以上、Ninja）。

浏览器回归前先按[开发说明](../../docs/development.md#功能完成与实机验收)安装 WebUI 依赖。拖放和键盘脚本使用本机 Edge，下拉菜单用例需要另行安装与项目锁定的 Playwright 版本匹配的 Chromium。以下命令均在仓库根目录运行。

```powershell
# 单独构建面板，默认安装到 artifacts/steamvr-panel/SWD
./cmd/swd-vr/build.cmd

# 在 VS x64 开发者 PowerShell 中，构建后用隔离的 OpenVR 运行时检查退出码和日志
cmake --build "artifacts/swd-vr-build/$env:VCToolsVersion" --target test-init

# 拖放和键盘回归（Edge）
node cmd/swd-vr/test-drag.cjs
node cmd/swd-vr/test-keyboard.cjs

# 下拉菜单回归（Chromium，首次运行前执行安装命令）
pnpm --dir webui exec playwright install --no-shell chromium
pnpm --dir webui exec playwright test steamvr.spec.ts

# 包含主程序的开发版，主程序构建依赖见开发说明
./scripts/package-portable.ps1 -Version dev-local
```

也可将全新暂存目录的路径作为 `build.cmd` 唯一参数。脚本按 MSVC 工具集版本复用 `artifacts/swd-vr-build/` 中的构建目录，直接使用 Valve 的静态库目标，两端统一 Release /MT。构建后用 dumpbin 检查导入表，安装时只将 `SWD-VR.exe` 写入 `runtime/steamvr/`，OpenVR、JsonCpp、WebView2 SDK 和 OpenWebView2Loader 的声明写入 `licenses/`。旧版测试包请解压到新目录，避免残留旧文件。

## 依赖维护

- [SDK 清单](sdk.json) 统一指定 SDK 版本、下载地址及 SHA-256。首次构建下载三个原包到 `artifacts/steamvr-deps/`，以后的配置复核哈希。离线构建可提前复制这三份原包。校验失败时先核对来源，确认缓存损坏后仅移除受影响的原包。
- 升级时从上游核对版本、源码、校验值和许可。保留原包，在干净构建目录验证首次构建和缓存复用。SDK 解压到构建树，避免 Valve 将库写回共享原包目录。若上游变更目标名、静态选项或 JsonCpp 声明格式，需复核后同步调整。
- 测试打包结果时，在未放置 `openvr_api.dll` 的新目录中启动 SWD，检查菜单注册、显隐、重连和退出。SteamVR 提供的 `vrclient_x64.dll` 仍会在运行时加载。真实手柄输入、最终画质及多显卡场景需要实机验证。

默认版与内置 Mihomo 版均交付同一面板。正式发行从对应源码归档中的 SDK 离线重建面板，记录交付及重建哈希，并验证两个 ZIP 的布局和适用的升级路径。[发行流程](../../docs/packaging.md) · [对应源码](../../docs/corresponding-source.md) · [原型研究](../../docs/research/steamvr-webview2.md)
