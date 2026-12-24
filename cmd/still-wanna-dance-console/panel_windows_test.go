package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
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
