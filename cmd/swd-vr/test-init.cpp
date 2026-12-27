#include <openvr.h>
#include <ivrclientcore.h>

// Isolated OpenVR runtime for the panel startup test.
struct ShuttingDown : vr::IVRClientCore
{
    vr::EVRInitError Init(vr::EVRApplicationType, const char *) override
    {
        return vr::VRInitError_Init_ShuttingDown;
    }
    void Cleanup() override {}
    vr::EVRInitError IsInterfaceVersionValid(const char *) override { return vr::VRInitError_Init_NotInitialized; }
    void *GetGenericInterface(const char *, vr::EVRInitError *) override { return nullptr; }
    bool BIsHmdPresent() override { return false; }
    const char *GetEnglishStringForHmdError(vr::EVRInitError) override { return ""; }
    const char *GetIDForVRInitError(vr::EVRInitError) override { return ""; }
};

extern "C" __declspec(dllexport) void *VRClientCoreFactory(const char *, int *)
{
    static ShuttingDown runtime;
    return &runtime;
}
