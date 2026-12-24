package main

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"still-wanna-dance/internal/desktop"
	"strings"
	"syscall"
	"time"
)

// A private pipe carries short single-line events, never browser output.
type panelLog struct{ pending string }

func (p *panelLog) Write(b []byte) (int, error) {
	p.pending += string(b)
	for {
		line, rest, ok := strings.Cut(p.pending, "\n")
		if !ok {
			if len(p.pending) > 4096 {
				p.pending = ""
			}
			break
		}
		p.pending = rest
		f := strings.Fields(line)
		if len(f) < 3 || !strings.HasPrefix(f[1], "steamvr_") {
			continue
		}
		args := []any{"event_name", f[1]}
		for _, field := range f[3:] {
			if k, v, ok := strings.Cut(field, "="); ok {
				args = append(args, k, v)
			}
		}
		switch f[0] {
		case "info":
			slog.Info(f[2], args...)
		case "warn":
			slog.Warn(f[2], args...)
		}
	}
	return len(b), nil
}

func startPanel(ctx context.Context, path, url string) (<-chan error, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	cmd := exec.CommandContext(ctx, path, url)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdout = &panelLog{}
	input, err := cmd.StdinPipe()
	if err != nil {
		done <- err
		return done, cancel
	}
	cmd.Cancel = func() error { return input.Close() }
	cmd.WaitDelay = 4 * time.Second
	go func() { defer input.Close(); done <- cmd.Run() }()
	return done, cancel
}

func runDashboard(ctx context.Context, exe, url string) {
	path := filepath.Join(filepath.Dir(exe), "runtime", "steamvr", "SWD-VR.exe")
	if _, err := os.Stat(path); err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("无法访问 SteamVR 面板程序", "event_name", "steamvr_missing", "error", err)
		}
		return
	}
	slog.Info("正在等待 SteamVR", "event_name", "steamvr_waiting")
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var pid uint32
	var done <-chan error
	var cancel context.CancelFunc
	var started, retry time.Time
	delay := 2 * time.Second
	failed := false
	stop := func() {
		if done != nil {
			cancel()
			<-done
			done = nil
		}
	}
	defer func() { stop(); slog.Info("已停止 SteamVR 监测", "event_name", "steamvr_stopped") }()
	for {
		current, err := desktop.SteamVRCompositor()
		if err != nil {
			if !failed {
				slog.Warn("无法检测 SteamVR", "event_name", "steamvr_detect_failed", "error", err)
			}
			failed = true
		} else {
			failed = false
			if current != pid {
				stop()
				if pid != 0 {
					slog.Info("SteamVR 已断开，等待重新连接", "event_name", "steamvr_disconnected", "compositor_pid", pid)
				}
				pid = current
				delay = 2 * time.Second
				retry = time.Time{}
			}
			if pid != 0 && done == nil && !time.Now().Before(retry) && ctx.Err() == nil {
				slog.Info("正在连接 SteamVR", "event_name", "steamvr_connecting", "compositor_pid", pid)

				started = time.Now()
				done, cancel = startPanel(ctx, path, url)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case err := <-done:
			cancel()
			done = nil
			if ctx.Err() != nil {
				return
			}
			if time.Since(started) > time.Minute {
				delay = 2 * time.Second
			}
			retry = time.Now().Add(delay)
			if err != nil {
				slog.Warn("SteamVR 面板异常退出，将在运行时可用时重试", "event_name", "steamvr_retry", "delay_s", int(delay.Seconds()), "error", err)
			} else {
				slog.Info("SteamVR 面板已退出", "event_name", "steamvr_exited")
			}
			delay = min(delay*2, 30*time.Second)
		}
	}
}
