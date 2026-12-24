package desktop

import "golang.org/x/sys/windows"

// Use the same Windows session filter as the VRChat watcher.
func SteamVRCompositor() (uint32, error) {
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return 0, err
	}
	ids, err := processIDsInSession("vrcompositor.exe", session)
	if len(ids) == 0 {
		return 0, err
	}
	return ids[0], nil
}
