# SteamVR 虚拟头显验证

验证 SWD 面板行为时，优先在 Windows 交互式桌面上运行本机 SteamVR，使用隔离的 `null` 头显驱动。开发者（含 agent）负责准备环境、执行操作、读取结果和清理。涉及画面时，直接打开本轮截图核对。如果只有桌面背景、黑帧或旧画面，继续定位并复测。

| 要回答的问题 | 从哪里开始 | 用什么判断 |
| --- | --- | --- |
| 拖动、键盘、下拉选项能否操作 | [浏览器与初始化回归](#浏览器与初始化回归) | 选项可见范围、控件位置、选中值、输入结果 |
| 事件有没有到达面板，隐藏后保留了什么 | [面板点击与重开](#面板点击与重开) | 面板进程、网页标识、地址、输入日志及三个阶段的右眼截图 |
| 关闭 Dashboard 后通知能否看见 | [通知显示](#通知显示) | 投递回执、运行时事件、合成后的图标和文字 |
| 静态画面有没有更新，连续滚动卡在哪一层 | [画面更新与滚动](#画面更新与滚动) | 纹理像素、捕获及提交时间、合成镜像中的画面编号 |
| 面板是否用了 SteamVR 指定的显卡 | [显卡选择](#显卡选择) | OpenVR 返回的索引、DXGI 设备、首帧和重开结果 |

## 准备环境

按[面板构建要求](../cmd/swd-vr/README.md#开发与验证)安装 MSVC x64、Windows SDK、CMake、Ninja、WebView2 和 SteamVR。使用仓库的 [Go、Node.js 和 WebUI 环境](development.md#功能完成与实机验收)。在 VS x64 开发者 PowerShell 7 中进入仓库根目录。以下命令使用默认构建目录。设置过 `SWD_PANEL_BUILD_DIR` 时将 `$build` 改为该目录。

```powershell
./cmd/swd-vr/build.cmd
$build = "artifacts/swd-vr-build/$env:VCToolsVersion"
```

先查既有测试和[历史实验](research/steamvr-webview2.md#steamvr-虚拟头显与桌面复测)。本机 `artifacts/` 中可能还有前次的采样脚本、日志和图像。核对当时的源码、运行时、输入和观察点，沿用覆盖当前问题的证据。从全新检出开始时，使用下列仓库入口和文末示例。

### 浏览器与初始化回归

按改动选用[现有测试命令](../cmd/swd-vr/README.md#开发与验证)。拖动与键盘脚本用 Edge 测试网页行为。[下拉菜单用例](../webui/e2e/steamvr.spec.ts)在 Chromium 中检查选项是否完整进入视口、提交后的值和控件位置。`test-init` 使用替代运行时检查 SteamVR 正在退出和运行时缺失两种情况下的日志与退出码。要确认真实 WebView2 输出和 SteamVR 合成效果，继续运行对应的虚拟头显场景。

### 隔离运行时

[启动脚本](../cmd/swd-vr/test-virtual-headset.ps1)检查机器上是否有活动 VR 会话。已有会话时保留现场，先做其他可用检查。运行时空闲后，由脚本完成以下步骤。

1. 在 `artifacts/virtual-headset/<会话>/` 下创建独立的路径注册文件、配置和日志。只在测试进程树中设置 `VR_PATHREG_OVERRIDE`、`VR_CONFIG_PATH`、`VR_LOG_PATH` 和 `VR_OVERRIDE`。独立配置指定 `forcedDriver = "null"`，关闭待机暂停。
2. 通过 `vrpathreg.exe show` 核对目录，先用 `vrstartup.exe` 启动运行时，再让面板和探针以 `VRApplication_Background` 连接。以新进程的启动时间、路径和 `logs/vrserver.txt` 中的 PID、配置目录确认隔离。如出现首次房间设置向导，脚本仅关闭本次隔离会话启动的向导。
3. 在同一进程环境里运行场景。直接启动面板的进程先将自身 PID 写入本轮 `logs/panel-parent.pid`。结束时关闭面板的标准输入管道，让面板正常退出。脚本在 `finally` 中请求测试运行时退出，按启动时间、父 PID 和传入的面板路径检查面板残留，另查 SteamVR 安装目录下的运行时进程和原配置文件哈希。即使测试已输出 `PASS`，也要检查外层命令的退出结果。

## 面板点击与重开

下面的[本地复现实例](#面板复现实例)使用独立回环测试页、真实 SWD-VR、WebView2、OpenVR 和右眼镜像。它覆盖输入转发、挂起、网页重建及地址恢复。涉及 SWD 业务页面时，再用目标页面和相应的测试数据复核。

| 检查点 | 操作 | 预期证据 |
| --- | --- | --- |
| 首次打开 | 传入本地服务源地址，保持 stdin 管道打开。等 `steamvr_registered`，查找 `org.still-wanna-dance.dashboard`，核对渲染 PID 后调用 `ShowDashboard` | 菜单可见、SWD 被选中、面板可见。出现本轮 `steamvr_first_frame`，纹理为 1280 × 800。`first.png` 有按钮和网页创建时间 |
| 点击 | 通过 `IVROverlayView::PostOverlayEvent` 依次发送移动、左键按下和抬起。网页点 `(x, y)` 对应 OpenVR 的 `(x, 799 - y)` | `steamvr_button` 记录按下和抬起，`steamvr_input` 出现 click，检查网页实际变化。只看到按键计数时继续查坐标和网页处理 |
| 短时隐藏 | 收起菜单，等 `steamvr_hidden` 和 `steamvr_suspended`，两秒后重开 | `warm.png` 出现点击后的 `#ready`，网页创建时间相同。`steamvr_webview` 累计一次，重新提交首帧 |
| 连续隐藏 | 再次隐藏，记录时间，等到隐藏满 60 秒后出现的 `steamvr_idle_closed`，从原入口重开 | `cold.png` 仍有 `#ready`，网页创建时间改变。`steamvr_webview` 累计两次。核对原面板进程仍在，网页重新加载 |

验证实际页面恢复时，可参照[浏览器测试服务](../webui/test-support/fixture.mjs)为测试实例提供 WebUI 资源，补齐所测 API（如状态接口）或使用隔离的真实服务。进入「设置 → 存储」，记录顶层地址、当前选中标签和每份文档独立生成的标识。分别用切换 Dashboard 标签和关闭菜单触发隐藏。短时返回核对同一份文档，超时重开核对新文档恢复 `#storage-settings` 和选中标签，再进入历史页检查后续导航。若要判断资源释放，同时观察该面板的 WebView2 子进程退出。只在内存中保存的输入、滚动位置按[面板保留规则](../cmd/swd-vr/README.md#面板显隐与画面更新)判断。

## 通知显示

```powershell
cmake --build $build --target test-virtual-headset
```

此目标运行[原生通知集成测试](../cmd/still-wanna-dance-console/panel_windows_test.go)，在 Dashboard 收起时通过 SWD 面板发送一条中文通知。在终端输出的会话目录中完成以下核对。

1. 在 `test.log` 找到 `steamvr_registered`、`steamvr_notification code=0` 和测试结果，确认请求被接受。
2. 打开 `logs/notification.png`。核对应用名 Still Wanna Dance、左侧绿色 SWD 标志、标题「通知测试」和正文「这是一条中文测试消息」。[发送端](../cmd/swd-vr/overlay.h)使用面板句柄，图片参数为空。记录标志是否出现、文字是否清晰完整、两行有无遮挡。
3. 若目标包括自动消失，用独立探针记录 `CreateNotification` 返回的通知 ID，在该面板的事件循环中按 ID 记录 `VREvent_Notification_Shown`（600）、`VREvent_Notification_Hidden`（601）和 `VREvent_Notification_Destroyed`（603）。从显示到隐藏计算时长，并抓取显示中及消失后的镜像。历史探针测到约 5.5 秒，普通集成测试只检查投递和取图。按实际采样时刻和画面判断，即使文件名为 before，实际采样也可能晚于投递。

## 画面更新与滚动

以下为按需增加诊断采样的复现方法。仓库的 [test-mirror](../cmd/swd-vr/test-mirror.cpp) 每次调用保存一张右眼 PNG，适合检查布局。测时使用连续采样进程，避免反复启动进程和编码 PNG 干扰结果。

- **静态更新**。在已知位置绘制一块纯色标记，提交后更换颜色或移除标记，等下一次提交。保存同一帧的参考 BGRA 数据，通过 `GetOverlayTexture` 取得主面板纹理，复制第 0 级到可读纹理，按行跨度比较并释放引用。记录不同像素的数量、范围和等待时间。若仍看到旧标记，核对虚拟设备待机、网页是否重绘及采样时序。需要判断最终呈现时再看合成镜像。[纹理回读实验](research/steamvr-webview2.md#steamvr-虚拟头显与桌面复测)
- **连续滚动**。用 50 条模拟记录填充请求历史，从列表中段开始。先投递 `MouseMove` 将指针置于列表内，再投递 `ScrollDiscrete`。每秒 60 次、每次 `ydelta` 幅度 0.125，每秒反向一次。对照组每秒 20 次、幅度 0.375，另测静止页。用 `steamvr_summary` 核对输入和提交计数。
- **定位卡顿**。分别记录滚动位置变化、WGC 取到新帧、纹理提交、镜像变化。在页面上将每次滚动位置变化编码为递增的 10 位标记，按 1024 回绕。先确认选中面板能读到标记、切走后标记消失。每轮录 8 秒，比较第 1 至 7 秒相邻有效编号变化次数和间隔。固定桌面刷新率、虚拟头显频率和采样窗口，分开报告各层结果。镜像反映这台机器的合成节奏，物理显示延迟与佩戴感受另测。[采样设计与历史对照](validation/steamvr-scroll-20261226.md#如何测量)

## 显卡选择

在面板首次打开和超时重建时分别取样。用同一会话中 `IVRSystem::GetDXGIOutputInfo` 的返回值对照 `steamvr_adapter` 的索引与名称，核对 `steamvr_first_frame`、纹理尺寸及页面变化后的镜像。短时返回复用已有设备。索引为负时查 `steamvr_adapter_unavailable`。指定设备枚举失败时查 `steamvr_adapter_failed` 和错误码。[设备选择规则](../cmd/swd-vr/README.md#渲染分辨率与网页缩放)

单显卡环境能验证选卡、设备创建与重建。验证跨显卡选择还需要 Windows 默认显卡与 SteamVR 返回的显卡不同，保留两者的索引和名称。

## 遇到失败时

| 现象 | 下一步 |
| --- | --- |
| `HmdNotFound`、合成器未启动 | 先查本轮 `logs/vrserver.txt` 的路径和 `null` 驱动加载结果。确认没有连到日常会话，检查 SteamVR 安装、桌面会话和配置目录。保留失败记录，在隔离环境重试 |
| `KeyInUse` 或看见别的面板 | 核对注册键和渲染 PID。检查旧测试实例、托盘自动注册。需要并行对照时给诊断副本分配独立键，记录差异 |
| 菜单已显示，面板未选中 | 分别检查 `IsDashboardVisible`、`IsActiveDashboardOverlay`、`IsOverlayVisible`。查看本次房间向导、SteamVR 网页组件及用户目录访问错误。[激活失败排查](research/steamvr-webview2.md#dashboard-激活复测) |
| 面板有首帧，截图全黑、陈旧或只有背景 | 核对页面标记、面板可见性、`steamvr_loaded`、`steamvr_frame_timeout` 和 `logs/vrcompositor.txt`。镜像采集器最多重试约 2.5 秒的全黑读数。非黑画面也可能来自上次显示。连续采样并对照应用状态 |
| 退出后还有进程或原配置哈希改变 | 先核对进程归属、时间和配置差异。保留会话目录，处理本轮遗留的进程，避免覆盖使用者的设置 |

报告写清运行时版本、构建差异、输入、实际观察结果及尚缺的条件。分轮记录历史失败与复测。截图可能包含 Steam 头像和用户名，原始会话保留在本地，公开时按[证据与脱敏约定](evidence/README.md)处理。实体手柄、透镜观感和异构显卡依赖对应设备。只有必须进入 VRChat 才能判断的部分按[实机验收机制](live-acceptance-process.md)处理。

## 面板复现实例

下面的示例复用仓库的隔离启动和清理步骤，将通知场景换成面板交互。需要 `uv`，首次运行时由它准备 Python OpenVR 绑定。示例在仓库根目录执行，临时脚本放在 `artifacts/virtual-headset/`。该目录和 `cmd/swd-vr/` 距仓库根目录均为两层，便于保留启动脚本的相对路径。

**构建镜像采集器并创建本地副本。** 同一份副本可以重复执行，每轮自动创建独立会话。

```powershell
cmake --build $build --target test-mirror
$work = "artifacts/virtual-headset"
New-Item -ItemType Directory -Force $work | Out-Null
Copy-Item cmd/swd-vr/test-virtual-headset.ps1 "$work/panel-check.ps1"
```

**替换测试场景。** 在副本中，将调用 `TestNativeSteamVRNotification` 的 `& $test` 行、后续 `Tee-Object` 行和检查 `notification.png` 的 `if` 行一起替换为以下两行。保留紧随其后的 `finally`，将脚本结尾的提示改为 `Write-Host "Review $logs"`。

```powershell
    & uv run --with openvr==2.18.0401 python "$PSScriptRoot/panel-check.py"
    if ($LASTEXITCODE) { throw 'Panel check failed' }
```

**准备测试页和输入。** 将下列内容保存为 `artifacts/virtual-headset/panel-check.py`。使用随机回环端口和独立的 WebView2 用户目录。每次新建文档或地址片段变化时，测试页向本机服务回报 `/state/<创建时间>/<地址片段>`。

<details>
<summary>展开 panel-check.py 示例</summary>

```python
import os, subprocess, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import openvr as vr

logs = Path(os.environ["VR_LOG_PATH"])
key = "org.still-wanna-dance.dashboard"
log = logs / "panel.log"

class Page(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path.startswith("/state/"):
            self.send_response(204)
            self.end_headers()
            return
        self.send_response(200)
        self.send_header("Content-Type", "text/html")
        self.end_headers()
        self.wfile.write(b"""<body style="font:52px sans-serif">
        <button style="width:400px;height:180px;font:inherit"
          onclick="location.hash='ready'">SWD test</button>
        <p id="doc"></p><p id="route"></p>
        <script>
        const id = Date.now()
        document.getElementById('doc').textContent = id
        onhashchange = () => {
            document.getElementById('route').textContent = location.hash
            fetch('/state/' + id + '/' + location.hash.slice(1))
        }
        onhashchange()
        </script>""")

def wait_for(condition, timeout=15):
    deadline = time.monotonic() + timeout
    while not condition():
        if time.monotonic() > deadline:
            raise TimeoutError(log)
        time.sleep(0.1)

def count(event):
    return log.read_bytes().count(event.encode())

def show(name):
    frames = count("steamvr_first_frame")
    overlay.showDashboard(key)
    wait_for(lambda: overlay.isDashboardVisible() and overlay.isActiveDashboardOverlay(handle)
             and overlay.isOverlayVisible(handle) and count("steamvr_first_frame") > frames)
    assert tuple(overlay.getOverlayTextureSize(handle)) == (1280, 800)
    for suffix in ("-early", ""):
        time.sleep(1)
        path = logs / (name + suffix + ".png")
        subprocess.run([os.environ["SWD_VR_TEST_MIRROR"], path], check=True, timeout=10)

def hide():
    hidden = count("steamvr_suspended")
    subprocess.run([Path(os.environ["VR_OVERRIDE"]) / "bin/win64/vrcmd.exe", "--hidedashboard"],
                   check=True, timeout=10)
    wait_for(lambda: count("steamvr_suspended") > hidden)

with ThreadingHTTPServer(("127.0.0.1", 0), Page) as server, log.open("wb") as output:
    threading.Thread(target=server.serve_forever, daemon=True).start()
    url = f"http://127.0.0.1:{server.server_port}"
    os.environ["WEBVIEW2_USER_DATA_FOLDER"] = str(logs.parent / "profile")
    vr.init(vr.VRApplication_Background)
    try:
        overlay = vr.VROverlay()
        (logs / "panel-parent.pid").write_text(str(os.getpid()), encoding="ascii")
        with subprocess.Popen([os.environ["SWD_VR_TOAST_PANEL"], url],
                              stdin=subprocess.PIPE, stdout=output) as panel:
            wait_for(lambda: panel.poll() is not None or count("steamvr_registered"))
            assert panel.poll() is None, log
            handle = overlay.findOverlay(key)
            assert overlay.getOverlayRenderingPid(handle) == panel.pid
            show("first")
            for kind in (vr.VREvent_MouseMove, vr.VREvent_MouseButtonDown, vr.VREvent_MouseButtonUp):
                event = vr.VREvent_t()
                event.eventType = kind
                event.data.mouse.x, event.data.mouse.y = 200, 799 - 90
                event.data.mouse.button = vr.VRMouseButton_Left
                vr.VROverlayView().postOverlayEvent(handle, event)
            wait_for(lambda: count("steamvr_button") >= 2)
            time.sleep(0.5)
            hide()
            time.sleep(2)
            show("warm")
            assert count("steamvr_webview") == 1
            hide()
            wait_for(lambda: count("steamvr_idle_closed"), 75)
            show("cold")
            assert count("steamvr_webview") == 2
        assert panel.returncode == 0
    finally:
        vr.shutdown()
        server.shutdown()
```

</details>

**运行并核对。** 在独立的 PowerShell 进程里运行副本，按[检查点](#面板点击与重开)对照终端中的 `/state/`、本轮 `logs/panel.log` 和 PNG。每次显示后采两张图，文件名含 `-early` 的是较早一次。确认末次画面的编号和地址与新文档回报一致。

```powershell
pwsh -NoProfile -File "$work/panel-check.ps1" "$build/SWD-VR.exe" "$build/test-mirror.exe"
```

在 SteamVR 2.19.7 的一次复测中，超时重开后的测试页已上报新编号和 `ready`，第一张右眼截图仍显示原编号，第二张才与新文档一致。遇到这种情况应保留两次采样及网页上报，必要时延长观察窗口。实际显示延迟需要连续采样才能估计。
