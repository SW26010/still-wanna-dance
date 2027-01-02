package toast

import (
	"errors"
	"image/png"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func testIdentity(t *testing.T) string {
	t.Helper()
	guid, err := windows.GenerateGUID()
	if err != nil {
		t.Fatal(err)
	}
	return "SWD.ToastTest." + strings.Trim(guid.String(), "{}")
}

func TestInvalidXMLBeforeRegistration(t *testing.T) {
	id := testIdentity(t)
	err := show(id, "<toast>")
	if err == nil || !strings.Contains(err.Error(), "LoadXml") {
		t.Fatalf("expected XML error, got %v", err)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, appIDs+"\\"+id, registry.QUERY_VALUE)
	if err == nil {
		k.Close()
	}
	if !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("unexpected registry access result: %v", err)
	}
}

func TestNativeToast(t *testing.T) {
	if os.Getenv("SWD_TOAST_EVIDENCE") != "1" {
		t.Skip("requires an interactive Windows session with notifications enabled")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	id := testIdentity(t)
	path := appIDs + "\\" + id
	t.Cleanup(func() {
		if err := registry.DeleteKey(registry.CURRENT_USER, path); err != nil && !errors.Is(err, registry.ErrNotExist) {
			t.Error(err)
		}
	})

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := roInitialize.Call(1)
	if err := checkHR("RoInitialize", hr); err != nil {
		t.Fatal(err)
	}
	defer roUninitialize.Call()
	manager, err := factory(managerClass, "{7AB93C52-0E48-4750-BA9D-1A4113981847}") // IToastNotificationManagerStatics2
	if err != nil {
		t.Fatal(err)
	}
	defer manager.release()
	var history *object
	hr, _, _ = syscall.SyscallN(manager.vtbl.first, uintptr(unsafe.Pointer(manager)), uintptr(unsafe.Pointer(&history)))
	if err := checkHR("get_History", hr); err != nil {
		t.Fatal(err)
	}
	defer history.release()
	reader, err := history.query("{3BC3D253-2F31-4092-9129-8AD5ABF067DA}") // IToastNotificationHistory2
	if err != nil {
		t.Fatal(err)
	}
	defer reader.release()
	app, err := newString(id)
	if err != nil {
		t.Fatal(err)
	}
	defer deleteString.Call(app)

	// Keep the history reader's apartment separate from the sender's.
	sent := make(chan error, 1)
	go func() {
		sent <- show(id, payload("SWD · 通知测试", "本地验证 🎵 <A & B>，无需操作。"))
	}()
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	// IToastNotificationHistory.ClearWithId is the seventh method after IInspectable.
	defer func() {
		method := (*[13]uintptr)(unsafe.Pointer(history.vtbl))[12]
		hr, _, _ := syscall.SyscallN(method, uintptr(unsafe.Pointer(history)), app)
		if err := checkHR("ClearWithId", hr); err != nil {
			t.Error(err)
			return
		}
		waitHistorySize(t, reader, app, 0)
	}()
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	icon, kind, err := key.GetStringValue("IconUri")
	if err != nil {
		t.Fatal(err)
	}
	if kind != registry.EXPAND_SZ {
		t.Fatalf("IconUri registry type = %d, want REG_EXPAND_SZ", kind)
	}
	file, err := os.Open(icon)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := png.Decode(file); err != nil {
		t.Fatal(err)
	}
	if err := ensureIdentity(id); err != nil {
		t.Fatal(err)
	}
	waitHistorySize(t, reader, app, 1)
}

func waitHistorySize(t *testing.T, reader *object, app uintptr, want uint32) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var items *object
		hr, _, _ := syscall.SyscallN(reader.vtbl.second, uintptr(unsafe.Pointer(reader)), app, uintptr(unsafe.Pointer(&items)))
		if err := checkHR("GetHistoryWithId", hr); err != nil {
			t.Fatal(err)
		}
		var size uint32
		hr, _, _ = syscall.SyscallN(items.vtbl.second, uintptr(unsafe.Pointer(items)), uintptr(unsafe.Pointer(&size)))
		items.release()
		if err := checkHR("IVectorView.get_Size", hr); err != nil {
			t.Fatal(err)
		}
		if size == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected %d test notifications in history, got %d", want, size)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
