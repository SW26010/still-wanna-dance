package console

import (
	"context"
	"debug/pe"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func platformDiagnosticProbes(input diagnosticRange, t diagnosticTargets) map[string]diagnosticProbe {
	return map[string]diagnosticProbe{
		"windows":        diagnosticWindows,
		"hostsWideShare": func(context.Context) (any, error) { return diagnosticHosts(t, openSharedHostsReadOnly) },
		"dnsClient":      diagnosticDNSClient,
		"network":        func(ctx context.Context) (any, error) { return diagnosticNetwork(ctx, t) },
		"userProxy":      diagnosticUserProxy,
		"winHttp":        diagnosticWinHTTP,
		"processes":      diagnosticProcesses,
		"listeners":      func(context.Context) (any, error) { return diagnosticListeners(t) },
		"systemEvents":   func(ctx context.Context) (any, error) { return diagnosticEvents(ctx, "System", input) },
		"dnsEvents": func(ctx context.Context) (any, error) {
			return diagnosticEvents(ctx, "Microsoft-Windows-DNS-Client/Operational", input)
		},
	}
}

func openSharedHostsReadOnly(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// Preserve the other fields and expose only a numeric system error, never
// the text of a file, registry or network error.
func (row diagnosticFields) fieldError(field string, err error) error {
	row[field] = nil
	row[field+"ErrorCode"] = diagnosticErrorCode(err)
	return err
}

func diagnosticWindows(context.Context) (any, error) {
	v := windows.RtlGetVersion()
	data := diagnosticFields{"major": v.MajorVersion, "minor": v.MinorVersion, "build": v.BuildNumber}
	var process, machine uint16
	err := windows.IsWow64Process2(windows.CurrentProcess(), &process, &machine)
	return data, errors.Join(diagnosticArchitecture(data, machine, err), diagnosticMemory(data))
}

func diagnosticArchitecture(data diagnosticFields, machine uint16, err error) error {
	if err != nil {
		return data.fieldError("architecture", err)
	}
	arch := map[uint16]string{pe.IMAGE_FILE_MACHINE_AMD64: "amd64", pe.IMAGE_FILE_MACHINE_I386: "386", pe.IMAGE_FILE_MACHINE_ARM64: "arm64"}[machine]
	if arch == "" {
		return data.fieldError("architecture", errors.New("unknown Windows architecture"))
	}
	data["architecture"] = arch
	return nil
}

func diagnosticMemory(data diagnosticFields) error {
	// PERFORMANCE_INFORMATION reports system commit in pages. The per-process
	// pagefile counters in PROCESS_MEMORY_COUNTERS_EX cannot substitute for it.
	var perf struct {
		size                                                                            uint32
		commit, limit, peak, total, available, cache, kernel, paged, nonPaged, pageSize uintptr
		handles, processes, threads                                                     uint32
	}
	api := windows.NewLazySystemDLL("psapi.dll")
	perf.size = uint32(unsafe.Sizeof(perf))
	if ok, _, err := api.NewProc("GetPerformanceInfo").Call(uintptr(unsafe.Pointer(&perf)), uintptr(perf.size)); ok == 0 {
		return err
	}
	data["commitBytes"] = uint64(perf.commit) * uint64(perf.pageSize)
	data["commitLimitBytes"] = uint64(perf.limit) * uint64(perf.pageSize)
	data["availableBytes"] = uint64(perf.available) * uint64(perf.pageSize)
	var memory struct {
		size, faults                                                                                    uint32
		peakWorking, working, peakPaged, paged, peakNonPaged, nonPaged, pageFile, peakPageFile, private uintptr
	}
	memory.size = uint32(unsafe.Sizeof(memory))
	if ok, _, err := api.NewProc("GetProcessMemoryInfo").Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&memory)), uintptr(memory.size)); ok == 0 {
		return err
	}
	data["privateBytes"] = memory.private
	return nil
}

func diagnosticDNSClient(context.Context) (any, error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return nil, err
	}
	defer windows.CloseServiceHandle(manager)
	name, _ := windows.UTF16PtrFromString("Dnscache")
	service, err := windows.OpenService(manager, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return nil, err
	}
	defer windows.CloseServiceHandle(service)
	var status windows.SERVICE_STATUS
	if err = windows.QueryServiceStatus(service, &status); err != nil {
		return nil, err
	}
	result := diagnosticFields{"state": status.CurrentState, "running": status.CurrentState == windows.SERVICE_RUNNING}
	return result, diagnosticDatabasePath(result, registry.LOCAL_MACHINE)
}

func diagnosticDatabasePath(result diagnosticFields, root registry.Key) error {
	// Compare configured directories without opening a redirected path.
	key, err := registry.OpenKey(root, `SYSTEM\CurrentControlSet\Services\Tcpip\Parameters`, registry.QUERY_VALUE)
	if err != nil {
		return result.fieldError("standardDatabasePath", err)
	}
	defer key.Close()
	dir, kind, err := key.GetStringValue("DataBasePath")
	if err == nil && kind == registry.EXPAND_SZ {
		dir, err = registry.ExpandString(dir)
	}
	if err == nil && dir == "" {
		err = errors.New("empty DNS database path")
	}
	if err != nil {
		return result.fieldError("standardDatabasePath", err)
	}
	result["standardDatabasePath"] = strings.EqualFold(filepath.Clean(dir), filepath.Dir(hostsPath()))
	return nil
}

var winHTTP = windows.NewLazySystemDLL("winhttp.dll")
var globalFree = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")

// Inspect only the configured scopes. Never evaluate PAC, discover a proxy
// or copy the URL, server list or bypass rules into a Go string.
func diagnosticUserProxy(context.Context) (any, error) {
	var config struct {
		autoDetect         int32
		pac, proxy, bypass uintptr
	}
	if ok, _, err := winHTTP.NewProc("WinHttpGetIEProxyConfigForCurrentUser").Call(uintptr(unsafe.Pointer(&config))); ok == 0 {
		return nil, err
	}
	for _, value := range []uintptr{config.pac, config.proxy, config.bypass} {
		if value != 0 {
			globalFree.Call(value)
		}
	}
	return diagnosticFields{"autoDetect": config.autoDetect != 0, "pac": config.pac != 0, "proxy": config.proxy != 0, "bypass": config.bypass != 0}, nil
}

func diagnosticWinHTTP(context.Context) (any, error) {
	var config struct {
		accessType    uint32
		proxy, bypass uintptr
	}
	if ok, _, err := winHTTP.NewProc("WinHttpGetDefaultProxyConfiguration").Call(uintptr(unsafe.Pointer(&config))); ok == 0 {
		return nil, err
	}
	if config.proxy != 0 {
		globalFree.Call(config.proxy)
	}
	if config.bypass != 0 {
		globalFree.Call(config.bypass)
	}
	return diagnosticFields{"accessType": config.accessType, "proxy": config.proxy != 0, "bypass": config.bypass != 0}, nil
}

func diagnosticProcesses(ctx context.Context) (any, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	rows := []diagnosticFields{}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		name := strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
		switch name {
		case "vrchat.exe", "yt-dlp.exe", "uu.exe", "uu_neths_helper.exe", "xunyou.exe", "xyprotectservice.exe", "leigod.exe", "leishensdk.exe", "heyboxacc.exe", "heyboxhookhelper.exe", "mihomo.exe", "clash.exe":
		default:
			continue
		}
		if len(rows) == 64 {
			return rows, errDiagnosticTruncated
		}
		row := diagnosticFields{"name": name, "started": nil}
		if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID); err == nil {
			var creation, exit, kernel, user windows.Filetime
			if windows.GetProcessTimes(h, &creation, &exit, &kernel, &user) == nil {
				row["started"] = time.Unix(0, creation.Nanoseconds()).UTC()
			}
			windows.CloseHandle(h)
		}
		rows = append(rows, row)
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return rows, err
	}
	return rows, nil
}
