#include "openvr.h"
#include <algorithm>
#include <stdexcept>
constexpr char key[] = "org.still-wanna-dance.dashboard";
struct Dashboard
{
    vr::IVROverlay *o = nullptr;
    vr::VROverlayHandle_t panel = 0, thumb = 0;
    bool initialized = false;
    bool visible = false;
    int submits = 0;
    winrt::com_ptr<ID3D11Texture2D> boundTexture;
    void check(vr::EVROverlayError code)
    {
        if (code) {
            report("warn steamvr_overlay_failed SteamVR接口调用失败 stage=%s code=%d reason=%s",
                   stage, (int)code, o->GetOverlayErrorNameFromEnum(code));
            throw std::runtime_error("overlay");
        }
    }
    bool start(vr::EVRInitError &error)
    {
        auto sys = vr::VR_Init(&error, vr::VRApplication_Background);
        if (!sys)
            return false;
        initialized = true;
        report("info steamvr_connected SteamVR已连接 runtime=%s", sys->GetRuntimeVersion());
        stage = "register";
        o = vr::VROverlay();
        if (!o)
            throw std::runtime_error("missing overlay interface");
        check(o->CreateDashboardOverlay(key, "Still Wanna Dance", &panel, &thumb));
        auto widthError = o->SetOverlayWidthInMeters(panel, 3.0f);
        report("info steamvr_width 面板宽度请求 meters=3 code=%d", (int)widthError);
        check(o->SetOverlayInputMethod(panel, vr::VROverlayInputMethod_Mouse));
        check(o->SetOverlayFlag(panel, vr::VROverlayFlags_SendVRDiscreteScrollEvents, true));
        vr::HmdVector2_t scale{{1280, 800}};
        check(o->SetOverlayMouseScale(panel, &scale));
        BITMAPINFO info{};
        info.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
        info.bmiHeader.biWidth = 128;
        info.bmiHeader.biHeight = -128;
        info.bmiHeader.biPlanes = 1;
        info.bmiHeader.biBitCount = 32;
        void *data = nullptr;
        auto dc = CreateCompatibleDC(nullptr);
        auto bmp = CreateDIBSection(dc, &info, DIB_RGB_COLORS, &data, nullptr, 0);
        if (!bmp)
            throw_last_error();
        auto old = SelectObject(dc, bmp);
        auto logo = (HICON)LoadImageW(GetModuleHandleW(nullptr), MAKEINTRESOURCEW(101), IMAGE_ICON, 128, 128,
                                      LR_SHARED);
        if (!logo || !DrawIconEx(dc, 0, 0, logo, 128, 128, 0, nullptr, DI_NORMAL))
            throw_last_error();
        GdiFlush();
        auto bytes = (BYTE *)data;
        for (int i = 0; i < 128 * 128 * 4; i += 4)
            std::swap(bytes[i], bytes[i + 2]);
        auto result = o->SetOverlayRaw(thumb, data, 128, 128, 4);
        SelectObject(dc, old);
        DeleteObject(bmp);
        DeleteDC(dc);
        check(result);
        visible = o->IsOverlayVisible(panel);
        report("info steamvr_registered SteamVR菜单入口已注册 notifications=1");
        return true;
    }
    // The parent signals shutdown by closing stdin. Read at most one
    // NUL-padded UTF-8 frame per iteration, including while the page is closed.
    static_assert(vr::k_unNotificationTextMaxSize == 256,
                  "Keep notification frame size in sync with Go vrtoast");
    char notification[vr::k_unNotificationTextMaxSize]{};
    DWORD received = 0;
    bool pollInput()
    {
        HANDLE input = GetStdHandle(STD_INPUT_HANDLE);
        DWORD available = 0;
        if (!PeekNamedPipe(input, nullptr, 0, nullptr, &available, nullptr))
            return false;
        if (!panel || !available)
            return true;
        DWORD count = 0;
        if (!ReadFile(input, notification + received, std::min<DWORD>(available, sizeof(notification) - received),
                      &count, nullptr))
            return false;
        received += count;
        if (received != sizeof(notification))
            return true;
        received = 0;
        notification[sizeof(notification) - 1] = 0;
        auto api = vr::VRNotifications();
        vr::VRNotificationId id{};
        auto code = api ? api->CreateNotification(panel, 0, vr::EVRNotificationType_Transient, notification,
                                                  vr::EVRNotificationStyle_Application, nullptr, &id)
                        : vr::VRNotificationError_ServiceUnavailable;
        if (code == vr::VRNotificationError_OK)
            report("info steamvr_notification SteamVR已接受通知 code=0");
        else
            report("warn steamvr_notification SteamVR通知投递失败 code=%d", (int)code);
        return true;
    }
    bool pollEvent(vr::VREvent_t &event)
    {
        if (!o->PollNextOverlayEvent(panel, &event, sizeof(event)))
            return false;
        if (event.eventType == vr::VREvent_OverlayShown)
            visible = true;
        else if (event.eventType == vr::VREvent_OverlayHidden)
            visible = false;
        return true;
    }
    void submit(ID3D11Texture2D *gpu, HANDLE sharedHandle)
    {
        vr::Texture_t tex{sharedHandle, vr::TextureType_DXGISharedHandle, vr::ColorSpace_Gamma};
        check(o->SetOverlayTexture(panel, &tex));
        boundTexture.copy_from(gpu);
        submits++;
    }
    bool clearTexture()
    {
        if (boundTexture && o->ClearOverlayTexture(panel) != vr::VROverlayError_None)
            return false;
        boundTexture = nullptr;
        return true;
    }
    ~Dashboard()
    {
        if (o && panel)
        {
            o->ClearOverlayTexture(panel);
            o->DestroyOverlay(panel);
        }
        if (o && thumb)
            o->DestroyOverlay(thumb);
        if (initialized)
            vr::VR_Shutdown();
    }
};
struct Pointer
{
    ICoreWebView2CompositionController *comp;
    POINT p{};
    bool positioned = false;
    UINT flags = 0;
    unsigned clicks = 0, wheels = 0;
    void send(COREWEBVIEW2_MOUSE_EVENT_KIND kind, UINT data = 0)
    {
        check_hresult(comp->SendMouseInput(kind, (COREWEBVIEW2_MOUSE_EVENT_VIRTUAL_KEYS)flags, data, p));
    }
    void hide()
    {
        if (flags & MK_LBUTTON)
        {
            // Release outside the page so hiding over a button cannot activate it.
            flags = 0;
            p = {-1, -1};
            send(COREWEBVIEW2_MOUSE_EVENT_KIND_LEFT_BUTTON_UP);
        }
        positioned = false;
    }
    void event(const vr::VREvent_t &ev)
    {
        switch (ev.eventType)
        {
        case vr::VREvent_MouseLeave:
            check_hresult(comp->SendMouseInput(COREWEBVIEW2_MOUSE_EVENT_KIND_LEAVE,
                                               COREWEBVIEW2_MOUSE_EVENT_VIRTUAL_KEYS_NONE, 0, {}));
            positioned = false;
            break;
        case vr::VREvent_MouseMove:
        case vr::VREvent_MouseButtonDown:
        case vr::VREvent_MouseButtonUp:
        {
            const auto &m = ev.data.mouse;
            if (!positioned || ev.eventType == vr::VREvent_MouseMove)
                p = {std::clamp((int)m.x, 0, 1279), std::clamp(799 - (int)m.y, 0, 799)};
            positioned = true;
            if (ev.eventType == vr::VREvent_MouseMove)
                send(COREWEBVIEW2_MOUSE_EVENT_KIND_MOVE);
            else if (m.button == vr::VRMouseButton_Left)
            {
                if (ev.eventType == vr::VREvent_MouseButtonUp && !(flags & MK_LBUTTON))
                    break;
                report("info steamvr_button 手柄按键位置 phase=%s hover_x=%ld hover_y=%ld event_x=%d event_y=%d",
                    ev.eventType == vr::VREvent_MouseButtonDown ? "down" : "up", p.x,p.y,(int)m.x,799-(int)m.y);
                if (ev.eventType == vr::VREvent_MouseButtonDown) clicks++;
                flags = ev.eventType == vr::VREvent_MouseButtonDown ? MK_LBUTTON : 0;
                send(flags ? COREWEBVIEW2_MOUSE_EVENT_KIND_LEFT_BUTTON_DOWN
                           : COREWEBVIEW2_MOUSE_EVENT_KIND_LEFT_BUTTON_UP);
            }
            break;
        }
        case vr::VREvent_ScrollDiscrete:
            if (!positioned) break;
            wheels++;
            send(COREWEBVIEW2_MOUSE_EVENT_KIND_WHEEL, (UINT)(int)(ev.data.scroll.ydelta * WHEEL_DELTA));
            break;
        }
    }
};
