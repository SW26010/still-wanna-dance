// Read one composited eye, including runtime notifications and overlays.
#include <windows.h>
#include <d3d11.h>
#include <DirectXPackedVector.h>
#include <gdiplus.h>
#include <openvr.h>
#include <wrl/client.h>
#include <algorithm>
#include <cstdint>
#include <cstdio>
#include <vector>

using Microsoft::WRL::ComPtr;

static bool saveMirror(ID3D11Device *device, ID3D11DeviceContext *context,
                       ID3D11ShaderResourceView *view, const wchar_t *path)
{
    ComPtr<ID3D11Resource> resource;
    ComPtr<ID3D11Texture2D> texture, staging;
    view->GetResource(&resource);
    if (FAILED(resource.As(&texture)))
        return false;
    D3D11_TEXTURE2D_DESC desc{};
    texture->GetDesc(&desc);
    auto format = desc.Format;
    bool bgra = format == DXGI_FORMAT_B8G8R8A8_UNORM || format == DXGI_FORMAT_B8G8R8A8_TYPELESS || format == DXGI_FORMAT_B8G8R8A8_UNORM_SRGB;
    bool half = format == DXGI_FORMAT_R16G16B16A16_FLOAT || format == DXGI_FORMAT_R16G16B16A16_TYPELESS;
    bool packed = format == DXGI_FORMAT_R10G10B10A2_UNORM || format == DXGI_FORMAT_R10G10B10A2_TYPELESS;
    printf("Right eye: %u x %u, DXGI format %d\n", desc.Width, desc.Height, format);
    if (!bgra && !half && !packed && format != DXGI_FORMAT_R8G8B8A8_TYPELESS &&
        format != DXGI_FORMAT_R8G8B8A8_UNORM && format != DXGI_FORMAT_R8G8B8A8_UNORM_SRGB)
        return false;
    desc.Usage = D3D11_USAGE_STAGING;
    desc.BindFlags = desc.MiscFlags = 0;
    desc.CPUAccessFlags = D3D11_CPU_ACCESS_READ;
    if (FAILED(device->CreateTexture2D(&desc, nullptr, &staging)))
        return false;
    int stride = (desc.Width * 3 + 3) & ~3;
    std::vector<BYTE> pixels(size_t(stride) * desc.Height);
    // A newly requested mirror can be black until the compositor publishes its first frame.
    auto deadline = GetTickCount64() + 2500;
    for (;;) {
        context->CopyResource(staging.Get(), texture.Get());
        D3D11_MAPPED_SUBRESOURCE map{};
        if (FAILED(context->Map(staging.Get(), 0, D3D11_MAP_READ, 0, &map)))
            return false;
        for (UINT y = 0; y < desc.Height; ++y) {
            auto row = static_cast<const BYTE *>(map.pData) + size_t(y) * map.RowPitch;
            auto out = pixels.data() + size_t(y) * stride;
            for (UINT x = 0; x < desc.Width; ++x) {
                for (int rgb = 0; rgb < 3; ++rgb) {
                    BYTE value;
                    if (half) {
                        auto h = reinterpret_cast<const uint16_t *>(row)[4*x + rgb];
                        value = static_cast<BYTE>(std::clamp(DirectX::PackedVector::XMConvertHalfToFloat(h), 0.f, 1.f) * 255);
                    } else if (packed) {
                        auto word = reinterpret_cast<const uint32_t *>(row)[x];
                        value = ((word >> (10 * rgb)) & 1023) >> 2;
                    } else {
                        value = row[4*x + (bgra ? 2-rgb : rgb)];
                    }
                    out[3*x + 2-rgb] = value;
                }
            }
        }
        context->Unmap(staging.Get(), 0);
        if (std::any_of(pixels.begin(), pixels.end(), [](BYTE value) { return value != 0; }))
            break;
        if (GetTickCount64() >= deadline) {
            fprintf(stderr, "Right-eye mirror stayed black\n");
            return false;
        }
        Sleep(50);
    }
    Gdiplus::Bitmap image(desc.Width, desc.Height, stride, PixelFormat24bppRGB, pixels.data());
    const CLSID png{0x557cf406, 0x1a04, 0x11d3, {0x9a,0x73,0,0,0xf8,0x1e,0xf3,0x2e}};
    return image.Save(path, &png) == Gdiplus::Ok;
}

static bool capture(vr::IVRSystem *system, const wchar_t *path)
{
    int index = 0;
    system->GetDXGIOutputInfo(&index);
    ComPtr<IDXGIFactory1> factory;
    ComPtr<IDXGIAdapter1> adapter;
    ComPtr<ID3D11Device> device;
    ComPtr<ID3D11DeviceContext> context;
    if (FAILED(CreateDXGIFactory1(IID_PPV_ARGS(&factory))) ||
        FAILED(factory->EnumAdapters1(index, &adapter)) ||
        FAILED(D3D11CreateDevice(adapter.Get(), D3D_DRIVER_TYPE_UNKNOWN, nullptr, 0, nullptr, 0,
                                 D3D11_SDK_VERSION, &device, nullptr, &context)))
        return false;
    auto compositor = vr::VRCompositor();
    void *mirror = nullptr;
    if (!compositor || compositor->GetMirrorTextureD3D11(vr::Eye_Right, device.Get(), &mirror) || !mirror)
        return false;
    bool saved = saveMirror(device.Get(), context.Get(), static_cast<ID3D11ShaderResourceView *>(mirror), path);
    compositor->ReleaseMirrorTextureD3D11(mirror);
    return saved;
}

int wmain(int argc, wchar_t **argv)
{
    if (argc != 2)
        return 1;
    vr::EVRInitError error;
    auto system = vr::VR_Init(&error, vr::VRApplication_Background);
    if (!system) {
        fprintf(stderr, "%s\n", vr::VR_GetVRInitErrorAsEnglishDescription(error));
        return 1;
    }
    ULONG_PTR token;
    Gdiplus::GdiplusStartupInput input;
    bool saved = false;
    if (Gdiplus::GdiplusStartup(&token, &input, nullptr) == Gdiplus::Ok) {
        saved = capture(system, argv[1]);
        Gdiplus::GdiplusShutdown(token);
    }
    vr::VR_Shutdown();
    return saved ? 0 : 1;
}
