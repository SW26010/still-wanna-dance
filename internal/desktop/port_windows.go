package desktop

import (
	"encoding/binary"
	"net"
	"net/netip"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Both TCP_TABLE_OWNER_PID_LISTENER and TCP_TABLE_OWNER_PID_ALL use MIB_TCPROW_OWNER_PID.
func tcp4Rows(class uintptr) ([]byte, error) {
	proc := windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")
	var size uint32
	r, _, _ := proc.Call(0, uintptr(unsafe.Pointer(&size)), 0, 2, class, 0)
	if r != 122 {
		return nil, syscall.Errno(r)
	}
	for i := 0; i < 3; i++ {
		if size < 4 || size > 16<<20 {
			return nil, windows.ERROR_INVALID_DATA
		}
		b := make([]byte, size)
		r, _, _ = proc.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&size)), 0, 2, class, 0)
		if r == 122 {
			continue
		}
		if r != 0 {
			return nil, syscall.Errno(r)
		}
		count := int(binary.LittleEndian.Uint32(b))
		if count < 0 || count > (len(b)-4)/24 {
			return nil, windows.ERROR_INVALID_DATA
		}
		return b[4 : 4+count*24], nil
	}
	return nil, windows.ERROR_INSUFFICIENT_BUFFER
}

func portOwner(host string, port uint16) *Owner {
	rows, _ := tcp4Rows(3)
	for len(rows) > 0 {
		row := rows[:24]
		rows = rows[24:]
		addr := net.IP(row[4:8])
		if binary.BigEndian.Uint16(row[8:10]) != port || (!addr.IsUnspecified() && addr.String() != host) {
			continue
		}
		pid := binary.LittleEndian.Uint32(row[20:24])
		name := "未知进程"
		h, err := syscall.OpenProcess(0x1000, false, pid)
		if err == nil {
			buf := make([]uint16, 32768)
			length := uint32(len(buf))
			ok, _, _ := kernel32.NewProc("QueryFullProcessImageNameW").Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&length)))
			syscall.CloseHandle(h)
			if ok != 0 {
				name = filepath.Base(syscall.UTF16ToString(buf[:length]))
			}
		}
		return &Owner{PID: pid, Name: name}
	}
	return nil
}

type LocalTCPStatus struct {
	ListenerPIDs    []uint32 `json:"listenerPIDs"`
	Wildcard        bool     `json:"wildcard"`
	LoopbackClients int      `json:"loopbackClients"`
}

// LocalTCP4 reports only the requested bindings, without exposing other
// processes, remote addresses or the full connection table.
func LocalTCP4(endpoints map[string]netip.AddrPort) (map[string]LocalTCPStatus, error) {
	rows, err := tcp4Rows(5)
	if err != nil {
		return nil, err
	}
	out := make(map[string]LocalTCPStatus)
	for key, ep := range endpoints {
		if !ep.Addr().IsLoopback() || ep.Port() == 0 {
			continue
		}
		var status LocalTCPStatus
		for b := rows; len(b) > 0; b = b[24:] {
			if binary.BigEndian.Uint16(b[8:10]) != ep.Port() {
				continue
			}
			ip := netip.AddrFrom4([4]byte(b[4:8]))
			switch binary.LittleEndian.Uint32(b) {
			case 2: // LISTEN
				if ip == ep.Addr() || ip.IsUnspecified() {
					status.ListenerPIDs = append(status.ListenerPIDs, binary.LittleEndian.Uint32(b[20:24]))
					status.Wildcard = status.Wildcard || ip.IsUnspecified()
				}
			case 5: // ESTABLISHED
				if ip == ep.Addr() && b[12] == 127 {
					status.LoopbackClients++
				}
			}
		}
		out[key] = status
	}
	return out, nil
}
