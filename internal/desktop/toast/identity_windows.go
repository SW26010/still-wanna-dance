package toast

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"still-wanna-dance/internal/branding"
	"still-wanna-dance/internal/workfiles"
)

const (
	appIDs      = `Software\Classes\AppUserModelId`
	displayName = "Still Wanna Dance"
)

var (
	identityMu sync.Mutex
	createKey  = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegCreateKeyExW")
)

// Keep the name available to Notification Center after Show returns, without
// installing a shortcut or persisting a path to a portable executable.
func ensureIdentity(id string) error {
	identityMu.Lock()
	defer identityMu.Unlock()

	// Only our leaf may be volatile. The parent is shared with other apps.
	parent, _, err := registry.CreateKey(registry.CURRENT_USER, appIDs, registry.CREATE_SUB_KEY)
	if err != nil {
		return err
	}
	defer parent.Close()
	name, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return err
	}
	const (
		regOptionVolatile = 1
		regCreatedNewKey  = 1
	)
	var key registry.Key
	var disposition uint32
	status, _, _ := createKey.Call(uintptr(parent), uintptr(unsafe.Pointer(name)), 0, 0,
		regOptionVolatile, registry.QUERY_VALUE|registry.SET_VALUE, 0,
		uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&disposition)))
	if status != 0 {
		return windows.Errno(status)
	}
	defer key.Close()
	if disposition != regCreatedNewKey {
		current, _, err := key.GetStringValue("DisplayName")
		if err != nil {
			return err
		}
		if current != displayName {
			return fmt.Errorf("toast: application ID %q already in use", id)
		}
	} else if err := key.SetStringValue("DisplayName", displayName); err != nil {
		registry.DeleteKey(parent, id)
		return err
	}
	// Artwork is optional so cache failures do not suppress notifications.
	if path, err := notificationIcon(); err == nil {
		current, kind, _ := key.GetStringValue("IconUri")
		if current != path || kind != registry.EXPAND_SZ {
			_ = key.SetExpandStringValue("IconUri", path)
		}
	}
	return nil
}

func notificationIcon() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	// The 128px frame in the executable icon is a complete PNG.
	data, err := branding.IconResource(128, false)
	if err != nil {
		return "", err
	}
	path := filepath.Join(cache, "SWD", "notification.png")
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, data) {
		return path, nil
	}
	if err := workfiles.Write(path, data); err != nil {
		return "", err
	}
	return path, nil
}
