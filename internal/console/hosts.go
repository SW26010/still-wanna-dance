package console

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"still-wanna-dance/internal/catalogmeta"
)

const (
	marker           = "# SWD managed"
	gatewayIP        = "127.115.119.100" // ASCII for s, w, d.
	legacyGatewayIP  = "127.0.0.1"
	retiredGatewayIP = "127.83.87.68" // Cleanup only. This address now serves the WebUI.
)

func hostsPath() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(os.Getenv("SystemRoot"), "System32", "drivers", "etc", "hosts")
	}
	return "/etc/hosts"
}

type HostsStatus struct {
	Managed             bool   `json:"managed"`
	ExitRestorePrepared bool   `json:"exitRestorePrepared"`
	AuthorizationID     string `json:"authorizationID,omitempty"`
	Ready               bool   `json:"ready"`
	Conflict            bool   `json:"conflict"`
	Message             string `json:"message"`
	mappedIP            string
	readErr             error
}

func (s HostsStatus) problem() error {
	if s.readErr != nil {
		return s.readErr
	}
	return errors.New(s.Message)
}

func (s HostsStatus) listenIP() string {
	if s.mappedIP == legacyGatewayIP && !s.Conflict {
		return legacyGatewayIP
	}
	return gatewayIP
}

// An external edit can switch between two otherwise valid addresses.
func (s HostsStatus) forGateway(listener net.Listener) HostsStatus {
	if listener != nil && s.readErr == nil && !s.Conflict && listener.Addr().(*net.TCPAddr).IP.String() != s.listenIP() {
		s.Ready, s.Conflict = false, true
		s.Message = "播放网关与游戏接入地址不一致，请停止加速后重试。"
	}
	return s
}

func hasManagedHosts(data string) bool { return inspectHosts(data).Managed }

// Only the playback API is mapped. Keep recognizing edited managed entries
// even in a conflict so restoration can report unsafe changes.
func inspectHosts(data string) HostsStatus {
	s, _ := inspectHostMappings(data)
	return s
}

func inspectHostMappings(data string) (HostsStatus, int) {
	var s HostsStatus
	entries := 0
	for _, line := range strings.Split(data, "\n") {
		body, _, _ := strings.Cut(line, "#")
		fields := strings.Fields(body)
		if len(fields) < 2 {
			continue
		}
		for _, host := range fields[1:] {
			if !strings.EqualFold(strings.TrimSuffix(host, "."), catalogmeta.UdonHost) {
				continue
			}
			entries++
			s.Managed = s.Managed || strings.Contains(line, marker)
			ip := fields[0]
			if (ip != gatewayIP && ip != legacyGatewayIP) || (s.mappedIP != "" && s.mappedIP != ip) {
				s.Conflict = true
			}
			s.mappedIP = ip
			break
		}
	}
	switch {
	case s.Conflict:
		s.Message = "发现已有冲突映射，请先检查 hosts；不会覆盖其他程序的配置。"
	case s.mappedIP != "":
		s.Ready = true
		s.Message = "播放 API 已接入本地；资源域名由 API 返回。"
	default:
		s.Message = "尚未接入游戏。"
	}
	return s, entries
}

func (h *hostsController) status() HostsStatus {
	var s HostsStatus
	h.fileMu.RLock()
	b, err := os.ReadFile(h.path)
	h.fileMu.RUnlock()
	if err != nil {
		s.readErr = err
		s.Message = err.Error()
	} else {
		s = inspectHosts(string(b))
	}
	s.ExitRestorePrepared = h.prepared.Load()
	if id := h.authorizationID.Load(); id != nil {
		s.AuthorizationID = *id
	}
	return s
}

// SWD always adds the leading separator. Only the final CRLF can be absent at EOF.
func managedHostsEntry(ip string) string {
	return "\r\n" + ip + " " + catalogmeta.UdonHost + " " + marker
}

func transformHosts(data, action string) (string, error) {
	if action == "enable" {
		s := inspectHosts(data)
		if s.Conflict {
			return "", fmt.Errorf("%s", s.Message)
		}
		if s.Ready {
			return data, nil
		}
		return data + managedHostsEntry(gatewayIP) + "\r\n", nil
	}
	if action != "disable" {
		return "", fmt.Errorf("unknown hosts action")
	}
	for _, ip := range []string{gatewayIP, legacyGatewayIP, retiredGatewayIP} {
		entry := managedHostsEntry(ip)
		data = strings.TrimSuffix(data, entry)
		for {
			before, after, found := strings.Cut(data, entry+"\r\n")
			if !found {
				break
			}
			// A later append may rely on SWD's separator if the original
			// last line was unterminated. At EOF restore the exact prefix.
			if before != "" && after != "" && !strings.HasSuffix(before, "\n") && !strings.HasPrefix(after, "\n") && !strings.HasPrefix(after, "\r\n") {
				before += "\r\n"
			}
			data = before + after
		}
	}
	if hasManagedHosts(data) {
		return "", fmt.Errorf("Still Wanna Dance 的标记条目已被修改，请手动检查 hosts")
	}
	return data, nil
}

func planHostsChange(p, action string) ([]byte, string, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, "", hostsError(action, "read", err)
	}
	next, err := transformHosts(string(b), action)
	return b, next, hostsError(action, "validate", err)
}

func applyHosts(p, action string) error {
	b, next, err := planHostsChange(p, action)
	if err != nil || next == string(b) {
		return err
	}
	return writeHostsChange(p, b, []byte(next))
}

func writeHostsChange(p string, before, after []byte) error {
	return replaceHostsFile(p, before, bytes.NewReader(after))
}

func portAvailable(address string) error {
	l, err := net.Listen("tcp4", address)
	if err != nil {
		return err
	}
	return l.Close()
}
