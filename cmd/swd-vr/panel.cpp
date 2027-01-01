#include <windows.h>
#include <d3d11.h>
#include <dxgi1_3.h>
#include <shlobj.h>
#include <dispatcherqueue.h>
#include <windows.graphics.directx.direct3d11.interop.h>
#include <winrt/Windows.Foundation.h>
#include <winrt/Windows.UI.Composition.h>
#include <winrt/Windows.Graphics.Capture.h>
#include <winrt/Windows.Graphics.DirectX.Direct3D11.h>
#include <winrt/Windows.System.h>
#include <wrl.h>
#include <WebView2.h>
#include <chrono>
#include <cstdio>
#include <string>
#include <string_view>
#include <utility>
using namespace winrt;
using namespace winrt::Windows::Graphics::Capture;
using Microsoft::WRL::Callback;
void pump(int ms)
{
    auto end = GetTickCount64() + ms;
    do
    {
        MSG m;
        while (PeekMessage(&m, nullptr, 0, 0, PM_REMOVE))
        {
            TranslateMessage(&m);
            DispatchMessage(&m);
        }
        auto now = GetTickCount64();
        if (now < end)
            MsgWaitForMultipleObjectsEx(0, nullptr, (DWORD)(end - now), QS_ALLINPUT, MWMO_INPUTAVAILABLE);
    } while (GetTickCount64() < end);
}
#include <cstdarg>
static const char *stage = "startup";
static void report(const char *format, ...)
{
    char line[1024];
    va_list args;
    va_start(args, format);
    int len = vsnprintf(line, sizeof(line)-1, format, args);
    va_end(args);
    if (len < 0 || len >= sizeof(line)-1)
        return;
    line[len++] = '\n';
    DWORD written;
    WriteFile(GetStdHandle(STD_OUTPUT_HANDLE), line, len, &written, nullptr);
}
#include "overlay.h"

bool running()
{
    DWORD available = 0;
    return PeekNamedPipe(GetStdHandle(STD_INPUT_HANDLE), nullptr, 0, nullptr, &available, nullptr) != FALSE;
}

bool waitForPanel(Dashboard &dash)
{
    while (!dash.visible)
    {
        if (!running())
            return false;
        vr::VREvent_t event{};
        while (dash.pollEvent(event))
        {
            if (event.eventType == vr::VREvent_Quit)
            {
                vr::VRSystem()->AcknowledgeQuit_Exiting();
                return false;
            }
        }
        if (!dash.visible)
            pump(100);
    }
    return true;
}

enum class PageResult { idleTimeout, stop, browserFailure };

com_ptr<IDXGIAdapter> getSteamVRAdapter()
{
    int32_t index = -1;
    vr::VRSystem()->GetDXGIOutputInfo(&index);
    if (index < 0)
    {
        report("warn steamvr_adapter_unavailable SteamVR未提供显卡索引，使用默认显卡");
        return {};
    }

    com_ptr<IDXGIFactory1> factory;
    check_hresult(CreateDXGIFactory1(__uuidof(IDXGIFactory1), factory.put_void()));
    com_ptr<IDXGIAdapter> adapter;
    auto result = factory->EnumAdapters(static_cast<UINT>(index), adapter.put());
    if (FAILED(result))
    {
        report("warn steamvr_adapter_failed 无法枚举SteamVR指定的显卡 index=%d hresult=0x%08lx", index, result);
        throw_hresult(result);
    }
    DXGI_ADAPTER_DESC desc{};
    auto name = SUCCEEDED(adapter->GetDesc(&desc)) ? to_string(desc.Description) : std::string{};
    report("info steamvr_adapter 使用SteamVR指定的显卡 index=%d name=%s", index, name.c_str());
    return adapter;
}

bool isLocalUrl(const wchar_t *uri, const std::wstring &baseUrl)
{
    return uri && std::wstring_view(uri).starts_with(baseUrl);
}

PageResult runPage(Dashboard &dash, HWND h, const std::wstring &baseUrl, std::wstring &pageUrl,
                   uint64_t &keyboardSequence)
{
    auto shown = GetTickCount64();
    report("info steamvr_visible SteamVR面板已显示");
    stage = "dxgi_adapter";
    auto adapter = getSteamVRAdapter();
    stage = "d3d11";
    com_ptr<ID3D11Device> dev;
    com_ptr<ID3D11DeviceContext> ctx;
    auto driverType = adapter ? D3D_DRIVER_TYPE_UNKNOWN : D3D_DRIVER_TYPE_HARDWARE;
    check_hresult(D3D11CreateDevice(adapter.get(), driverType, nullptr,
                                    D3D11_CREATE_DEVICE_BGRA_SUPPORT, nullptr, 0, D3D11_SDK_VERSION,
                                    dev.put(), nullptr, ctx.put()));
    winrt::Windows::Graphics::DirectX::Direct3D11::IDirect3DDevice device{nullptr};
    check_hresult(CreateDirect3D11DeviceFromDXGIDevice(dev.as<IDXGIDevice>().get(),
                                                       reinterpret_cast<IInspectable **>(put_abi(device))));
    winrt::Windows::UI::Composition::Compositor compositor;
    auto root = compositor.CreateContainerVisual();
    root.Size({1280, 800});
    com_ptr<ICoreWebView2Environment> env;
    com_ptr<ICoreWebView2CompositionController> comp;
    stage = "webview_environment";
    HRESULT status = E_PENDING;
    PWSTR local = nullptr;
    check_hresult(SHGetKnownFolderPath(FOLDERID_LocalAppData, 0, nullptr, &local));
    std::wstring path = std::wstring(local) + L"\\SWD\\SteamVR-Canary";
    CoTaskMemFree(local);
    check_hresult(CreateCoreWebView2EnvironmentWithOptions(
        nullptr, path.c_str(), nullptr,
        Callback<ICoreWebView2CreateCoreWebView2EnvironmentCompletedHandler>(
            [&](HRESULT hr, ICoreWebView2Environment *e) {
                status = hr;
                env.copy_from(e);
                return S_OK;
            })
            .Get()));
    for (int i = 0; i < 500 && !env && status == E_PENDING && running(); i++)
        pump(20);
    if (!running()) return PageResult::stop;
    check_hresult(status);
    if (!env) throw_hresult(E_POINTER);
    stage = "webview_controller";
    status = E_PENDING;
    check_hresult(env.as<ICoreWebView2Environment3>()->CreateCoreWebView2CompositionController(
        h, Callback<ICoreWebView2CreateCoreWebView2CompositionControllerCompletedHandler>(
               [&](HRESULT hr, ICoreWebView2CompositionController *c) {
                   status = hr;
                   comp.copy_from(c);
                   return S_OK;
               })
               .Get()));
    for (int i = 0; i < 500 && !comp && status == E_PENDING && running(); i++)
        pump(20);
    if (!running()) return PageResult::stop;
    check_hresult(status);
    if (!comp) throw_hresult(E_POINTER);
    auto ctl = comp.as<ICoreWebView2Controller>();
    com_ptr<ICoreWebView2> web;
    check_hresult(ctl->get_CoreWebView2(web.put()));
    check_hresult(ctl->put_Bounds({0, 0, 1280, 800}));
    check_hresult(comp->put_RootVisualTarget(root.as<IUnknown>().get()));
    check_hresult(ctl->put_IsVisible(TRUE));

    report("info steamvr_webview WebView2已就绪 elapsed_ms=%llu", GetTickCount64()-shown);
    stage = "capture";
    Pointer pointer{comp.get()};
    auto item = GraphicsCaptureItem::CreateFromVisual(root);
    Direct3D11CaptureFramePool pool{nullptr};
    GraphicsCaptureSession session{nullptr};
    auto startCapture = [&]() {
        pool = Direct3D11CaptureFramePool::CreateFreeThreaded(
            device, winrt::Windows::Graphics::DirectX::DirectXPixelFormat::B8G8R8A8UIntNormalized, 2,
            item.Size());
        session = pool.CreateCaptureSession(item);
        if (auto settings = session.try_as<IGraphicsCaptureSession5>())
            settings.MinUpdateInterval(std::chrono::milliseconds(1));
        session.StartCapture();
    };
    startCapture();
    EventRegistrationToken newWindow{};
    check_hresult(web->add_NewWindowRequested(
        Callback<ICoreWebView2NewWindowRequestedEventHandler>(
            [](ICoreWebView2 *, ICoreWebView2NewWindowRequestedEventArgs *args) -> HRESULT {
                return args->put_Handled(TRUE);
            }).Get(), &newWindow));
    EventRegistrationToken navigation{};
    check_hresult(web->add_NavigationStarting(
        Callback<ICoreWebView2NavigationStartingEventHandler>(
            [baseUrl](ICoreWebView2 *, ICoreWebView2NavigationStartingEventArgs *args) -> HRESULT {
                LPWSTR dest = nullptr;
                if (FAILED(args->get_Uri(&dest)) || !isLocalUrl(dest, baseUrl))
                    args->put_Cancel(TRUE);
                CoTaskMemFree(dest);
                return S_OK;
            })
            .Get(),
        &navigation));
    stage = "navigation";
    EventRegistrationToken completed{}, failed{};
    bool browserFailed = false;
    check_hresult(web->add_NavigationCompleted(
        Callback<ICoreWebView2NavigationCompletedEventHandler>(
            [](ICoreWebView2 *, ICoreWebView2NavigationCompletedEventArgs *a) {
                BOOL ok = FALSE;
                COREWEBVIEW2_WEB_ERROR_STATUS status{};
                a->get_IsSuccess(&ok);
                a->get_WebErrorStatus(&status);
                if (ok)
                    report("info steamvr_loaded SteamVR网页加载完成");
                else
                    report("warn steamvr_navigation_failed SteamVR网页加载失败 web_error=%d", (int)status);
                return S_OK;
            }).Get(), &completed));
    check_hresult(web->add_ProcessFailed(
        Callback<ICoreWebView2ProcessFailedEventHandler>(
            [&browserFailed](ICoreWebView2 *, ICoreWebView2ProcessFailedEventArgs *a) {
                COREWEBVIEW2_PROCESS_FAILED_KIND kind{};
                a->get_ProcessFailedKind(&kind);
                report("warn steamvr_browser_failed WebView2进程异常 kind=%d", (int)kind);
                browserFailed = true;
                return S_OK;
            }).Get(), &failed));
    uint64_t keyboardActive = 0;
    EventRegistrationToken messages{};
    check_hresult(web->add_WebMessageReceived(Callback<ICoreWebView2WebMessageReceivedEventHandler>(
        [&](ICoreWebView2*, ICoreWebView2WebMessageReceivedEventArgs* args) -> HRESULT {
            PWSTR source = nullptr, raw = nullptr;
            if (FAILED(args->get_Source(&source))) return S_OK;
            bool local = isLocalUrl(source, baseUrl);
            CoTaskMemFree(source);
            if (!local || FAILED(args->TryGetWebMessageAsString(&raw)) || !raw) return S_OK;
            std::wstring msg(raw);
            CoTaskMemFree(raw);
            if (msg.rfind(L"trace:",0)==0) {
                // Two small enum indices from the page. Never log arbitrary page data.
                unsigned phase=0, area=0; wchar_t extra=0;
                if (swscanf_s(msg.c_str(),L"trace:%u:%u%c",&phase,&area,&extra,1u)==2 &&
                    phase<7 && area<10) {
                    static const char* phases[]={"down","up","click","drag","cancel","route","selected"};
                    static const char* areas[]={"other","home","timeline","library","network","settings","about","toggle","sidebar","content"};
                    report("info steamvr_input 网页输入诊断 phase=%s area=%s",phases[phase],areas[area]);
                }
                return S_OK;
            }
            if (msg.size()<4 || msg[1]!=L':' ||
                (msg[0]!=L'm' && msg[0]!=L's' && msg[0]!=L'p') || keyboardActive) return S_OK;
            // Keyboard request: mode:UTF-16 limit:initial text (which may contain colons).
            const auto separator = msg.find(L':', 2);
            if (separator < 3 || separator > 7) return S_OK;
            uint32_t limit = 0;
            for (size_t i = 2; i < separator; ++i) {
                if (msg[i] < L'0' || msg[i] > L'9') return S_OK;
                limit = limit * 10 + (msg[i] - L'0');
            }
            if (!limit || limit > 65536 || msg.size() - separator - 1 > limit) return S_OK;
            auto existing = to_string(msg.substr(separator + 1));
            auto id = ++keyboardSequence;
            auto error = dash.o->ShowKeyboardForOverlay(dash.panel,
                msg[0]==L'p' ? vr::k_EGamepadTextInputModePassword : vr::k_EGamepadTextInputModeNormal,
                msg[0]==L'm' ? vr::k_EGamepadTextInputLineModeMultipleLines : vr::k_EGamepadTextInputLineModeSingleLine,
                vr::KeyboardFlag_Modal, "Still Wanna Dance", limit, existing.c_str(), id);
            if (!error) keyboardActive = id;
            report("info steamvr_keyboard SteamVR键盘打开请求 code=%d", (int)error);
            return S_OK;
        }).Get(), &messages));
    // Register before navigation so fast local documents receive the listeners.
    auto resource = FindResourceW(nullptr, MAKEINTRESOURCEW(102), MAKEINTRESOURCEW(10));
    if (!resource) throw_last_error();
    auto data = LoadResource(nullptr, resource);
    if (!data) throw_last_error();
    auto script = to_hstring(std::string_view(static_cast<const char*>(LockResource(data)),
                                              SizeofResource(nullptr, resource)));
    HRESULT injected = E_PENDING;
    check_hresult(web->AddScriptToExecuteOnDocumentCreated(script.c_str(),Callback<ICoreWebView2AddScriptToExecuteOnDocumentCreatedCompletedHandler>(
        [&](HRESULT hr,LPCWSTR){injected=hr;return S_OK;}).Get()));
    while(injected==E_PENDING && running())pump(10);
    if(!running())return PageResult::stop;
    check_hresult(injected);

    check_hresult(web->Navigate(pageUrl.c_str()));
    auto ext = web.as<ICoreWebView2_3>();
    com_ptr<ID3D11Texture2D> target;
    HANDLE sharedHandle{}; // Borrowed from the texture. Do not call CloseHandle.
    auto summary = [&]() {
        report("info steamvr_summary SteamVR面板本次显示统计 elapsed_ms=%llu frames=%d clicks=%u wheels=%u",
               GetTickCount64()-shown, dash.submits, pointer.clicks, pointer.wheels);
        dash.submits = 0;
        pointer.clicks = pointer.wheels = 0;
    };
    bool warned = false;
    auto capture = [&]() {
        stage = "capture";
        if (!dash.submits && !warned && GetTickCount64()-shown > 5000) {
            warned = true;
            report("warn steamvr_frame_timeout SteamVR面板仍在等待首帧");
        }
        auto frame = pool.TryGetNextFrame();
        if (!frame)
            return;
        // The pool has two buffers. Keep the newer frame if both are ready.
        if (auto newer = pool.TryGetNextFrame()) {
            frame.Close();
            frame = std::move(newer);
        }
        com_ptr<ID3D11Texture2D> src;
        check_hresult(frame.Surface()
                          .as<::Windows::Graphics::DirectX::Direct3D11::IDirect3DDxgiInterfaceAccess>()
                          ->GetInterface(__uuidof(ID3D11Texture2D), src.put_void()));
        if (!target)
        {
            D3D11_TEXTURE2D_DESC desc;
            src->GetDesc(&desc);
            if (desc.Width != 1280 || desc.Height != 800 || desc.Format != DXGI_FORMAT_B8G8R8A8_UNORM)
                throw std::runtime_error("unexpected capture format");
            desc.MiscFlags = D3D11_RESOURCE_MISC_SHARED;
            desc.BindFlags = D3D11_BIND_SHADER_RESOURCE;
            check_hresult(dev->CreateTexture2D(&desc, nullptr, target.put()));
            check_hresult(target.as<IDXGIResource>()->GetSharedHandle(&sharedHandle));
            if (!sharedHandle)
                throw std::runtime_error("missing shared texture handle");
        }
        ctx->CopyResource(target.get(), src.get());
        ctx->Flush();
        stage = "submit";
        dash.submit(target.get(), sharedHandle);
        if (dash.submits == 1)
            report("info steamvr_first_frame SteamVR首帧已提交 width=1280 height=800 elapsed_ms=%llu", GetTickCount64()-shown);
        frame.Close();
    };
    constexpr ULONGLONG idleTimeoutMs = 60'000;
    ULONGLONG closeAt = 0;
    bool active = true, quit = false;
    while (!quit && running() && !browserFailed)
    {
        if (active)
        {
            stage = "frame_sync";
            // Keep dispatching window messages and VR events if frame signals pause.
            auto result = dash.o->WaitFrameSync(50);
            if (result != vr::VROverlayError_TimedOut)
                dash.check(result);
            pump(0);
        }
        else
            pump(40);
        stage = "input";
        vr::VREvent_t e{};
        while (dash.pollEvent(e))
        {
            // Resume the WebView before consuming input queued after the show event.
            if (!active && e.eventType == vr::VREvent_OverlayShown)
                break;
            if (e.eventType == vr::VREvent_Quit)
                quit = true;
            if (keyboardActive && (e.eventType == vr::VREvent_KeyboardDone || e.eventType == vr::VREvent_KeyboardClosed) &&
                keyboardActive == e.data.keyboard.uUserValue) {
                if (e.eventType == vr::VREvent_KeyboardDone) {
                    std::string value(262145, 0);
                    dash.o->GetKeyboardText(value.data(), (uint32_t)value.size());
                    check_hresult(web->PostWebMessageAsString(to_hstring(value.c_str()).c_str()));
                }
                keyboardActive = 0;
            }
            if (active && e.eventType == vr::VREvent_OverlayHidden)
                pointer.hide();
            if (active && dash.visible)
                pointer.event(e);
        }
        if (quit)
            break;
        if (dash.visible != active)
        {
            active = dash.visible;
            if (active)
            {
                stage = "resume";
                shown = GetTickCount64();
                warned = false;
                report("info steamvr_visible SteamVR面板重新显示");
                check_hresult(ext->Resume());
                check_hresult(ctl->put_IsVisible(TRUE));
                startCapture();
            }
            else
            {
                closeAt = GetTickCount64() + idleTimeoutMs;
                summary();
                stage = "suspend";
                session.Close();
                pool.Close();
                if (dash.clearTexture())
                    target = nullptr;
                ctx->ClearState();
                dev.as<IDXGIDevice3>()->Trim();
                check_hresult(ctl->put_IsVisible(FALSE));
                report("info steamvr_hidden SteamVR面板已隐藏并停止采集");
                pump(120);
                check_hresult(ext->TrySuspend(
                    Callback<ICoreWebView2TrySuspendCompletedHandler>([](HRESULT hr, BOOL ok) {
                        if (SUCCEEDED(hr) && ok)
                            report("info steamvr_suspended WebView2已挂起");
                        else
                            report("warn steamvr_suspend_failed WebView2挂起失败 hresult=0x%08lx", hr);
                        return S_OK;
                    }).Get()));
            }
        }
        if (active)
            capture();
        else if (GetTickCount64() >= closeAt)
        {
            // Keep the top-level URL (including the WebUI route) across WebView rebuilds.
            PWSTR source = nullptr;
            pageUrl = SUCCEEDED(web->get_Source(&source)) && isLocalUrl(source, baseUrl) ? source : baseUrl.c_str();
            CoTaskMemFree(source);
            check_hresult(ctl->Close());
            return PageResult::idleTimeout;
        }
    }
    if (active)
    {
        summary();
        session.Close();
        pool.Close();
    }
    if (quit)
        vr::VRSystem()->AcknowledgeQuit_Exiting();
    ctl->Close();
    return browserFailed ? PageResult::browserFailure : PageResult::stop;
}

int main(int argc, char **argv)
try
{
    if (argc != 2 || !running())
        return 1;
    std::string address = argv[1];
    auto port = address.find(':', 7);
    auto origin = address.substr(0, port);
    if (origin != "http://127.83.87.68" && origin != "http://127.0.0.1")
        return 1;
    if (port != std::string::npos && (port + 1 == address.size() ||
                                      address.find_first_not_of("0123456789", port + 1) != std::string::npos))
        return 1;
    const std::wstring baseUrl = std::wstring(address.begin(), address.end()) + L"/";
    std::wstring pageUrl = baseUrl;

    init_apartment(apartment_type::single_threaded);
    winrt::Windows::System::DispatcherQueueController q{nullptr};
    check_hresult(CreateDispatcherQueueController(
        {sizeof(DispatcherQueueOptions), DQTYPE_THREAD_CURRENT, DQTAT_COM_STA},
        reinterpret_cast<ABI::Windows::System::IDispatcherQueueController **>(put_abi(q))));
    HWND h = CreateWindowExW(0, L"STATIC", L"Still Wanna Dance", WS_OVERLAPPEDWINDOW, 0, 0, 1280, 800,
                             nullptr, nullptr, GetModuleHandle(nullptr), nullptr);

    stage = "openvr";
    Dashboard dash;
    vr::EVRInitError error;
    if (!dash.start(error))
    {
        if (error == vr::VRInitError_Init_ShuttingDown)
        {
            report("info steamvr_shutting_down SteamVR正在关闭 code=%d", (int)error);
            return 0;
        }
        report("warn steamvr_init_failed SteamVR连接失败 code=%d", (int)error);
        return 5;
    }
    uint64_t keyboardSequence = 0;
    while (running() && waitForPanel(dash))
    {
        auto result = runPage(dash, h, baseUrl, pageUrl, keyboardSequence);
        if (result == PageResult::browserFailure)
            return 6;
        if (result == PageResult::stop)
            break;
        report("info steamvr_idle_closed SteamVR面板持续隐藏，网页已关闭");
    }
    return 0;
}
catch (std::exception const &e)
{
    report("warn steamvr_failed SteamVR面板运行失败 stage=%s", stage);
    return 4;
}
catch (hresult_error const &e)
{
    report("warn steamvr_failed SteamVR面板运行失败 stage=%s hresult=0x%08lx", stage, (long)e.code());
    return 1;
}
