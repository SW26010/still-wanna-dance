# SteamVR Dashboard 面板

Windows x64 桌面程序在托盘模式下，从 `SWD.exe` 所在目录查找 `runtime/steamvr/SWD-VR.exe`。面板存在时，SWD 监测当前 Windows 会话里的 SteamVR 合成器，注册 Dashboard 入口，并在 SteamVR 重启后重连。面板首次显示时才创建 WebView2 与捕获纹理。运行阶段与输入诊断写入当前实例的程序日志。

## 面板显隐与画面更新

注册时读取一次主面板可见性，之后从同一条 OpenVR 事件队列接收显隐和手柄输入。面板可见时，宿主通过 `WaitFrameSync` 跟随 SteamVR 合成帧处理消息和输入，捕获池有新帧才更新纹理。同步等待最长 50 ms，以便合成帧暂停时仍能处理隐藏和退出事件。

首次显示前，宿主每 100 ms 检查面板事件。切回游戏或切到其他标签页时，宿主关闭捕获会话和帧池，成功解除主面板的纹理绑定后才释放目标纹理。宿主随后通知 D3D11 回收空闲缓存，尝试挂起 WebView2，每 40 ms 检查面板事件。重新选中面板会恢复原网页并重建捕获。收到新帧时，宿主复用已有目标纹理，或按需创建纹理，再向 SteamVR 提交画面。

## 渲染分辨率与网页缩放

当前版本将以下两个值固定在实现中，不提供用户配置项。后续可根据实机上的文字清晰度、控件可读性和渲染开销调整取值。

- **渲染分辨率为 1280 × 800 像素**，决定提交给 SteamVR 的面板纹理尺寸。
- **网页缩放为 100%**，沿用 WebView2 的默认倍率（1.0），决定文字和控件在面板内的显示比例。

用户仍可在 SteamVR 中调整面板的物理大小。拉大或缩小面板时，渲染分辨率和网页缩放均保持上述取值。

当前使用默认 D3D11 适配器。SteamVR 合成器使用另一块 GPU 时可能提交纹理失败；多显卡支持待按 OpenVR 的 `GetDXGIOutputInfo` 选择适配器并进行实机验证。

## 新窗口与导航

SteamVR Dashboard 只显示主 WebView 的画面。WebView2 默认打开的桌面弹窗在面板内不可见，还会为新页面占用资源。因此宿主统一处理 `NewWindowRequested`，将请求标记为已处理。这个规则同时覆盖 `target="_blank"` 链接和脚本的 `window.open()`，以后新增入口也适用。宿主只需维护一个处理点，WebUI 可以继续与桌面版共用链接和文案。

这一选择接受一个交互取舍：用户仍能看到“独立窗口打开”等入口，点击后停留在原页，没有额外提示。规则按打开方式生效，同源帮助页请求新窗口时也会被拦截。当前窗口的导航继续由已有的本地地址限制处理。

Canary 4 已用真实 SteamVR 运行时、虚拟头显和本地测试页做过对照。拦截前，链接和脚本请求的两个弹窗都加载了目标页；拦截后，两者均未加载目标页，同窗口链接仍能完成导航。

## VR 拖放规则

VR 页面默认关闭 HTML 原生拖放，包括链接、图片和已选文字。菜单文字关闭划选，普通正文和输入框保留选区。滑块、视频进度条、滚动条和时间轴平移继续使用各自的指针处理。桌面浏览器沿用原页面行为。

当前业务组件的白名单为空。增加需要原生拖放的功能时，在实际拖动源上同时声明 `draggable="true"` 和 `data-swd-vr-drag`，例如排序把手。面板嵌入的 [panel.js](panel.js) 将拖放规则应用于顶层 SWD 页面及其同源子页面。SteamVR 虚拟键盘仅支持顶层页面的输入框；网络页内嵌的代理面板使用自身的输入交互。

## 开发与验证

面板静态链接 OpenVR 客户端与 WebView2 Loader。运行时仍由本机提供 SteamVR 和 Evergreen WebView2 Runtime。使用 Windows x64、Visual Studio 2022 的 C++ 桌面开发工具、Windows SDK 和 C++ CMake 工具（CMake 3.24 以上、Ninja）。在仓库根目录运行以下命令。

```powershell
# 单独构建面板，默认安装到 artifacts/steamvr-panel/SWD
./experiments/steamvr/build.cmd

# 浏览器交互回归，需先安装 WebUI 的 Playwright 依赖和 Edge
node experiments/steamvr/test-drag.cjs

# 包含主程序的开发版，主程序构建依赖见开发说明
./scripts/package-portable.ps1 -SteamVR -Suffix canary.steamvr.6
```

也可将全新暂存目录的路径作为 `build.cmd` 唯一参数。脚本按 MSVC 工具集版本复用 `artifacts/steamvr-build/` 中的构建目录，直接使用 Valve 的静态库目标，两端统一 Release /MT。构建后用 dumpbin 检查导入表，安装时只将 `SWD-VR.exe` 写入 `runtime/steamvr/`，OpenVR、JsonCpp 和 WebView2 的声明写入 `licenses/`。旧版测试包请解压到新目录，避免残留旧文件。

## 依赖维护

- [CMakeLists.txt](CMakeLists.txt) 统一指定 SDK 版本、下载地址及 SHA-256。首次构建下载两个原包到 `artifacts/steamvr-deps/`，以后的配置复核哈希。离线构建可提前复制这两份原包。校验失败时先核对来源，确认缓存损坏后仅移除受影响的原包。
- 升级时从上游核对版本、源码、校验值和许可。保留原包，在干净构建目录验证首次构建和缓存复用。SDK 解压到构建树，避免 Valve 将库写回共享原包目录。若上游变更目标名、静态选项或 JsonCpp 声明格式，需复核后同步调整。
- 测试打包结果时，在未放置 `openvr_api.dll` 的新目录中启动 SWD，检查菜单注册、显隐、重连和退出。SteamVR 提供的 `vrclient_x64.dll` 仍会在运行时加载。真实手柄输入、最终画质及多显卡场景需要实机验证。

`-SteamVR` 仅用于开发包。当前 [正式发行流程](../../docs/packaging.md) 和[源码归档](../../docs/corresponding-source.md)不含实验面板，正式接入前还需覆盖原生依赖归档、离线重建和旧版升级。主程序构建见[开发说明](../../docs/development.md)，原型数据及链接方案对比见[面板可行性研究](../../docs/research/steamvr-webview2.md)。
