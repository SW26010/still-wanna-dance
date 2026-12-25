//go:build with_mihomo

package console

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"still-wanna-dance/internal/proxyengine/mihomo"
)

// SWD sees one proxy endpoint; Mihomo alone owns the underlying node choice.
type mihomoTransport struct {
	*http.Transport
	core           *mihomo.Runtime
	dashboardToken string
	startupError   string
	once           sync.Once
}

// First consent replaces the inactive transport only after the core starts.
func (c *Console) startMihomoLocked() error {
	if c.client == nil {
		return nil
	}
	proxy, ok := c.client.Transport.(*mihomoTransport)
	if !ok || proxy.core != nil || c.settings.nodeSnapshot == "" {
		return nil
	}
	dial, client, err := c.networkFor(c.settings)
	if err != nil {
		proxy.startupError = "代理启动失败，请检查节点和日志，修复后重启程序"
		return err
	}
	c.upstreamDial, c.client = dial, client
	proxy.Retire()
	return nil
}

func (t *mihomoTransport) Retire() {
	t.once.Do(func() {
		t.Transport.CloseIdleConnections()
		if t.core != nil {
			if err := t.core.Close(); err != nil {
				slog.Warn("Mihomo 运行任务未完全结束", "event_name", "mihomo_runtime_drain_incomplete")
			}
		}
	})
}

func (c *Console) mihomoNetworkFor(s Settings) (upstreamDialFunc, *http.Client, error) {
	t := &mihomoTransport{}
	var err error
	dial := upstreamDialFunc(func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("Mihomo 配置不可用")
	})
	// Native health checks begin immediately, even for a lazy fallback group.
	// Keep the endpoint unavailable until the existing terms gate opens.
	if s.nodeSnapshot != "" && c.terms.valid() {
		t.core, err = mihomo.NewRuntime([]byte(s.nodeSnapshot), mihomo.RuntimeOptions{Home: filepath.Join(c.files().StateDir, "mihomo")})
		if err != nil {
			return nil, nil, errors.New("无法启动 Mihomo，请检查配置或依赖资源")
		}
		t.dashboardToken = rand.Text()
		dial = t.core.DialContext
	}
	t.Transport = &http.Transport{
		DialContext: dial, ResponseHeaderTimeout: 20 * time.Second, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 90 * time.Second,
	}
	return dial, &http.Client{Timeout: 30 * time.Second, Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}
