package console

import (
	"fmt"
	"log/slog"
	"still-wanna-dance/internal/desktop"
)

// This controls automatic browser opening for a new console process. Explicit
// tray/open and second-instance activation remain available independently.
// Missing or invalid consent must expose the existing confirmation flow.
func (c *Console) OpenWebUIOnLaunch() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.terms.valid() || c.settings.AutoOpenWebUI
}

// DesktopState and DesktopCommand use the home page's readiness and activation flow.
func (c *Console) DesktopState() desktop.State {
	// Status reads must remain independent of lifecycleMu while UAC is pending.
	hosts := c.editor.hosts.status()
	c.mu.Lock()
	hosts = hosts.forGateway(c.videoListener)
	s := desktop.State{CDN: c.httpServer != nil, Batch: c.batch.Running, TermsAccepted: c.terms.valid(), Theme: c.settings.Theme}
	restore := c.settings.RestoreHostsOnStopOrExit
	switch c.activation.Phase {
	case "checking", "hosts", "starting", "stopping":
		s.Activating = true
	}
	c.mu.Unlock()
	s.Ready = s.CDN && hosts.Ready
	s.NeedsExitPreparation = restore && hosts.Managed && !hosts.ExitRestorePrepared
	return s
}

func (c *Console) DesktopCommand(id int) (err error) {
	defer func() {
		c.reportFault("action:activation", err)
		if err != nil {
			slog.Error("托盘操作失败", "event_name", "tray_action_failed", "command", id, "error", err, hostsLogFields(err))
		} else {
			slog.Info("托盘操作已完成", "event_name", "tray_action_completed", "command", id)
		}
	}()
	switch id {
	case desktop.StartAcceleration:
		return c.enableAcceleration(c.editor.hosts.status, c.changeHostsLocked)
	case desktop.StopAcceleration:
		return c.disableAcceleration()
	default:
		return fmt.Errorf("unknown desktop command: %d", id)
	}
}
