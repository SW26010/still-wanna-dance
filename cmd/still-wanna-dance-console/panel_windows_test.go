package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/desktop/vrtoast"
)

func TestCanaryPanelEvents(t *testing.T) {
	orig := slog.Default()
	defer slog.SetDefault(orig)
	var out bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	var p panelLog
	data := []byte("info steamvr_registered 菜单入口已注册\nwarn steamvr_failed 首帧失败 stage=submit hresult=0x80004005\n")
	for _, c := range data[:30] {
		p.Write([]byte{c})
	}
	p.Write(data[30:])
	p.Write([]byte("unrelated browser output\ninfo steamvr_summary 统计 frames=36 clicks=2 wheels=1\n"))
	got := out.String()
	if strings.Count(got, "\n") != 3 || !strings.Contains(got, "菜单入口已注册") || !strings.Contains(got, "level=WARN") || !strings.Contains(got, "stage=submit hresult=0x80004005") || !strings.Contains(got, "frames=36 clicks=2 wheels=1") {
		t.Fatal(got)
	}
}

func TestPanelNotificationProtocol(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sender vrtoast.Sender
		var input bytes.Buffer
		p := panelLog{input: &input, notifications: &sender}
		p.Write([]byte("info steamvr_registered 旧版面板\n"))
		if err := sender.Show("test", ""); !errors.Is(err, vrtoast.ErrUnavailable) {
			t.Fatal(err)
		}
		p.Write([]byte("info steamvr_registered 已注册 notifications=1\n"))
		done := make(chan error, 1)
		go func() { done <- sender.Show("标题", "正文") }()
		synctest.Wait()
		if input.Len() != 256 || strings.TrimRight(input.String(), "\x00") != "标题\n正文" {
			t.Fatalf("frame=%q", input.Bytes())
		}
		p.Write([]byte("info steamvr_loaded 已加载 code=0\nwarn steamvr_notification 投递失败 code=10"))
		p.Write([]byte("4\n"))
		if err := <-done; err == nil || !strings.Contains(err.Error(), "104") {
			t.Fatalf("unexpected result: %v", err)
		}
	})
}

func TestNativeSteamVRNotification(t *testing.T) {
	path := os.Getenv("SWD_VR_TOAST_PANEL")
	if path == "" {
		t.Skip("requires a running SteamVR session and the test panel executable")
	}
	mirror := os.Getenv("SWD_VR_TEST_MIRROR")
	logDir := os.Getenv("VR_LOG_PATH")
	if mirror != "" {
		// The outer runner can still identify our child if this test times out.
		if err := os.WriteFile(filepath.Join(logDir, "panel-parent.pid"), []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var sender vrtoast.Sender
	done, cancel := startPanel(t.Context(), path, "http://127.0.0.1", &sender)
	defer func() {
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("panel exit: %v", err)
		}
		if err := sender.Show("test", ""); !errors.Is(err, vrtoast.ErrUnavailable) {
			t.Errorf("after exit: %v", err)
		}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := sender.Show("通知测试", "这是一条中文测试消息")
		if !errors.Is(err, vrtoast.ErrUnavailable) || time.Now().After(deadline) {
			if err != nil {
				t.Fatal(err)
			}
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Keep the overlay alive while SteamVR presents the transient notification.
	if mirror != "" {
		time.Sleep(time.Second)
		path := filepath.Join(logDir, "notification.png")
		cmd := exec.CommandContext(t.Context(), mirror, path)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("capture right eye: %v: %s", err, output)
		}
		t.Logf("Right-eye capture: %s", path)
	} else {
		time.Sleep(6 * time.Second)
	}
}
