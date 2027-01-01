package toast

import (
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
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
		return nil
	}
	if err := key.SetStringValue("DisplayName", displayName); err != nil {
		registry.DeleteKey(parent, id)
		return err
	}
	return nil
}
