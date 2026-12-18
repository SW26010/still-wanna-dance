package main

import (
	"log/slog"
	"net"
	"strconv"

	"still-wanna-dance/internal/desktop"
)

// A restart should reconnect the existing tab, even on a temporary port.
// A fresh launch always starts with the default address or explicit -listen.
func preferredConsoleAddress(address string, restartPort int) string {
	if restartPort > 0 && restartPort <= 65535 {
		return net.JoinHostPort(desktop.WebUIIP, strconv.Itoa(restartPort))
	}
	return address
}

func listenConsole(address string, allowFallback bool) (net.Listener, error) {
	listener, err := net.Listen("tcp4", address)
	if err == nil || !allowFallback {
		return listener, err
	}
	slog.Warn("首选 WebUI 端口不可用", "event_name", "console_preferred_port_unavailable", "address", address, "error", err)
	return net.Listen("tcp4", desktop.WebUIIP+":0")
}
