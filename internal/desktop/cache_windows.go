package desktop

import (
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// OpenLocation opens a trusted local directory or selects a file without executing it.
func OpenLocation(path string, selectFile bool) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	if !selectFile {
		return windows.ShellExecute(0, wide("open"), name, nil, nil, windows.SW_SHOWNORMAL)
	}

	// Shell item APIs preserve file selection without Explorer command-line
	// parsing. COM initialization and cleanup must stay on the same OS thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// S_FALSE means COM was already initialized; it still needs balancing.
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(windows.S_FALSE) {
		return err
	}
	defer windows.CoUninitialize()
	var item unsafe.Pointer
	hr, _, _ := shell32.NewProc("SHParseDisplayName").Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&item)), 0, 0)
	if int32(hr) < 0 {
		return fmt.Errorf("无法解析本地文件 (0x%08x)", uint32(hr))
	}
	defer windows.CoTaskMemFree(item)
	// An existing folder view may not have seen a newly written ZIP yet.
	const shcneUpdateItem, shcnfFlush = 0x2000, 0x1000
	shell32.NewProc("SHChangeNotify").Call(shcneUpdateItem, shcnfFlush, uintptr(item), 0)

	foreground := windows.GetForegroundWindow()
	// With no child array, the absolute item identifies the file to select.
	hr, _, _ = shell32.NewProc("SHOpenFolderAndSelectItems").Call(uintptr(item), 0, 0, 0)
	if int32(hr) < 0 {
		return fmt.Errorf("无法定位本地文件 (0x%08x)", uint32(hr))
	}
	if foreground != 0 && foreground == windows.GetForegroundWindow() {
		raiseFolderOverWebUI(item, foreground)
	}
	return nil
}

// Windows can leave Explorer behind the browser that initiated the request.
// Only adjust stacking while the WebUI is still in front. Never take keyboard
// focus or change an existing always-on-top preference.
func raiseFolderOverWebUI(item unsafe.Pointer, foreground windows.HWND) {
	var title [256]uint16
	user32.NewProc("GetWindowTextW").Call(uintptr(foreground), uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
	if !strings.Contains(windows.UTF16ToString(title[:]), " · Still Wanna Dance") {
		return
	}
	hwnd := explorerWindowForItem(item)
	if hwnd == 0 || hwnd == uintptr(foreground) || windows.GetForegroundWindow() != foreground {
		return
	}
	const gwlExStyle, wsExTopmost = ^uintptr(19), 0x8
	style, _, _ := user32.NewProc("GetWindowLongW").Call(hwnd, gwlExStyle)
	if style&wsExTopmost != 0 {
		return
	}
	// HWND_TOP alone can leave the window below the active browser. Return
	// immediately to the normal window group, above its other windows.
	const topmost, notTopmost = ^uintptr(0), ^uintptr(1)
	const flags = 0x1 | 0x2 | 0x10 | 0x200 // NOSIZE | NOMOVE | NOACTIVATE | NOOWNERZORDER
	position := user32.NewProc("SetWindowPos")
	if ok, _, _ := position.Call(hwnd, topmost, 0, 0, 0, 0, flags); ok != 0 {
		position.Call(hwnd, notTopmost, 0, 0, 0, 0, flags)
	}
}

// Find the exact parent folder via IShellWindows::FindWindowSW (exdisp.h).
// Consumes the last component of the PIDL after Shell selection is complete.
func explorerWindowForItem(item unsafe.Pointer) uintptr {
	if ok, _, _ := shell32.NewProc("ILRemoveLastID").Call(uintptr(item)); ok == 0 {
		return 0
	}
	type shellWindowsVtbl struct {
		QueryInterface, AddRef, Release                         uintptr
		GetTypeInfoCount, GetTypeInfo, GetIDsOfNames, Invoke    uintptr
		Count, Item, NewEnum, Register, RegisterPending, Revoke uintptr
		OnNavigate, OnActivated, FindWindowSW                   uintptr
	}
	clsid := windows.GUID{Data1: 0x9ba05972, Data2: 0xf6a8, Data3: 0x11cf, Data4: [8]byte{0xa4, 0x42, 0, 0xa0, 0xc9, 0x0a, 0x8f, 0x39}}
	iid := windows.GUID{Data1: 0x85cb6900, Data2: 0x4d95, Data3: 0x11cf, Data4: [8]byte{0x96, 0x0c, 0, 0x80, 0xc7, 0xf4, 0xee, 0x85}}
	var shell *struct{ vtbl *shellWindowsVtbl }
	hr, _, _ := windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance").Call(
		uintptr(unsafe.Pointer(&clsid)), 0, 4, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&shell))) // CLSCTX_LOCAL_SERVER
	if int32(hr) < 0 {
		return 0
	}
	defer syscall.SyscallN(shell.vtbl.Release, uintptr(unsafe.Pointer(shell)))

	size, _, _ := shell32.NewProc("ILGetSize").Call(uintptr(item))
	var folder, empty struct {
		header uint64
		data   [2]uintptr
	} // VARIANT
	hr, _, _ = windows.NewLazySystemDLL("propsys.dll").NewProc("InitVariantFromBuffer").Call(
		uintptr(item), size, uintptr(unsafe.Pointer(&folder)))
	if int32(hr) < 0 {
		return 0
	}
	defer windows.NewLazySystemDLL("oleaut32.dll").NewProc("VariantClear").Call(uintptr(unsafe.Pointer(&folder)))

	var tab int32
	var dispatch unsafe.Pointer
	const swcBrowser = 1
	hr, _, _ = syscall.SyscallN(shell.vtbl.FindWindowSW, uintptr(unsafe.Pointer(shell)),
		uintptr(unsafe.Pointer(&folder)), uintptr(unsafe.Pointer(&empty)), swcBrowser,
		uintptr(unsafe.Pointer(&tab)), 0, uintptr(unsafe.Pointer(&dispatch))) // no SWFO_NEEDDISPATCH
	if hr != 0 || tab == 0 || !windows.IsWindowVisible(windows.HWND(tab)) {
		return 0
	}
	// On Windows 11 the returned handle can belong to an Explorer tab.
	root, _, _ := user32.NewProc("GetAncestor").Call(uintptr(tab), 2) // GA_ROOT
	return root
}
