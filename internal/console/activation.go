package console

import (
	"errors"
	"fmt"
	"time"
)

// Activation is a process-local observation window, shared by all console tabs.
// It is deliberately independent of persisted traffic and download statistics.
type Activation struct {
	Phase                    string    `json:"phase"`
	Started                  time.Time `json:"started"`
	ReadyAt                  time.Time `json:"readyAt"`
	FirstRequest             time.Time `json:"firstRequest"`
	Error                    string    `json:"error"`
	ConnectionError          string    `json:"connectionError,omitempty"`
	restorePermissionMissing bool      // identifies the current connection error without parsing its message
	confirmed                bool      // first successful video write, independent of FirstRequest
	requestCheckAt           time.Time // shared by all rooms in this activation
	requestWarningSent       bool
}

func (c *Console) activationPhase(phase string) {
	c.mu.Lock()
	c.activation.Phase = phase
	c.mu.Unlock()
}

// Tests substitute hosts operations while exercising the real service lifecycle.
func (c *Console) enableAcceleration(inspect func() HostsStatus, change func(string) error) (err error) {
	if !c.activationMu.TryLock() {
		return rejectRequest(errors.New("正在处理加速，请等待当前操作完成"))
	}
	defer c.activationMu.Unlock()
	// Keep tray, settings and individual hosts operations from interleaving.
	c.lifecycleMu.Lock()
	defer c.lifecycleMu.Unlock()
	if !c.termsAccepted() {
		return rejectRequest(errors.New("请先阅读并同意使用条款"))
	}
	c.mu.Lock()
	wasRunning := c.httpServer != nil
	settings := c.settings
	c.activationGeneration++
	c.activation = Activation{Phase: "checking", Started: time.Now()}
	c.mu.Unlock()
	var connectionErr error
	defer func() {
		if err != nil {
			c.mu.Lock()
			c.activation.Phase, c.activation.Error = "failed", err.Error()
			if connectionErr != nil {
				c.activation.ConnectionError = connectionErr.Error()
			}
			c.mu.Unlock()
		}
	}()
	if err = c.prepareWorkLocked(settings); err != nil {
		c.mu.Lock()
		c.cdnError = err.Error()
		c.mu.Unlock()
		return err
	}
	hosts := inspect().forGateway(c.videoListener)
	if hosts.readErr != nil || hosts.Conflict {
		connectionErr = hostsError("enable", "inspect", fmt.Errorf("接入检查失败：%w", hosts.problem()))
		return connectionErr
	}
	// Hold both real listeners before pointing any new traffic at the gateway.
	// A failed bind must not dispatch even a rollback to the hosts helper.
	c.activationPhase("starting")
	if err = c.startLocked(hosts); err != nil {
		return err
	}
	wasReady := hosts.Ready
	defer func() {
		if err == nil {
			return
		}
		if !wasReady {
			if rollbackErr := change("rollback"); rollbackErr != nil {
				rollbackErr = fmt.Errorf("未能撤销本次游戏接入：%w", rollbackErr)
				connectionErr = errors.Join(connectionErr, rollbackErr)
				err = errors.Join(err, rollbackErr)
			}
		}
		if !wasRunning {
			c.stopLocked()
		}
	}()
	c.activationPhase("hosts")
	// Never replace a lost legacy mapping with a new address under a live listener.
	if !wasReady {
		if err = change("enable"); err != nil {
			connectionErr = fmt.Errorf("游戏接入失败：%w", err)
			return connectionErr
		}
	}
	if hosts = inspect().forGateway(c.videoListener); !hosts.Ready {
		connectionErr = hostsError("enable", "verify", fmt.Errorf("hosts 接入检查未通过：%w", hosts.problem()))
		return connectionErr
	}
	c.startGatewayQueueLocked()
	c.mu.Lock()
	if c.httpServer == nil || c.videoListener == nil || c.https == nil {
		err = errors.New("视频网关尚未就绪")
		if c.cdnError == "" {
			c.cdnError = err.Error()
		}
		c.mu.Unlock()
		return err
	}
	c.activation.Phase, c.activation.ReadyAt = "waiting", time.Now()
	c.startGameResolutionLocked()
	c.mu.Unlock()
	return nil
}

// Stop only the gateway and its queue. The shared engine and authorized hosts
// helper live until application exit, so resuming can reuse both.
func (c *Console) disableAcceleration() error {
	_, err := c.stopAcceleration(false)
	return err
}

// Explicit restoration prepares permission before changing the running state.
// Ordinary stop and exit still never launch an elevated helper.
func (c *Console) stopAcceleration(restoreDirect bool) (bool, error) {
	if !c.activationMu.TryLock() {
		return false, rejectRequest(errors.New("正在处理加速，请等待当前操作完成"))
	}
	defer c.activationMu.Unlock()
	c.lifecycleMu.Lock()
	defer c.lifecycleMu.Unlock()
	c.mu.Lock()
	if c.closing {
		c.mu.Unlock()
		return false, rejectRequest(errors.New("程序正在退出"))
	}
	restore := c.settings.RestoreHostsOnStopOrExit
	c.mu.Unlock()
	managed := false
	if restoreDirect {
		if err := c.editor.hosts.prepareRestoreWithNotice(false); err != nil {
			return false, err
		}
		managed = c.editor.hosts.status().Managed
		restore = true
	}
	c.mu.Lock()
	c.activation.Phase, c.activation.Error = "stopping", ""
	c.stopGameResolutionLocked()
	c.activation.ConnectionError = ""
	c.activation.restorePermissionMissing = false
	c.mu.Unlock()
	var err error
	if restore {
		if hostsErr := c.editor.hosts.change("disable", restore); hostsErr != nil {
			err = fmt.Errorf("加速已停止，但未能恢复游戏直连：%w", hostsErr)
		}
	}
	c.stopLocked()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cdnError = ""
	c.activation.Phase = "stopped"
	if err != nil {
		c.activation.Error = err.Error()
		c.activation.ConnectionError = err.Error()
		c.activation.restorePermissionMissing = errors.Is(err, errHostsRestorePermission)
	}
	return managed, err
}

// SetAccelerationNotifier installs the desktop notification trigger before serving.
// Pass nil to disable notifications. The callback runs under c.mu and must
// only schedule delivery, never wait for it.
func (c *Console) SetAccelerationNotifier(notify func(title, body string)) {
	c.notifyAcceleration = notify
	c.queue.observePlayback = nil
	if notify != nil {
		c.queue.observePlayback = c.observePlayback
	}
}

// The existing log poll drives the grace period, including polls with no new
// lines. Only a new activation resets the check, even if the player changes rooms.
func (c *Console) observePlayback(now time.Time, catalogLoad bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := &c.activation
	if c.closing || c.httpServer == nil || a.Phase != "waiting" || now.Before(a.ReadyAt) ||
		!a.FirstRequest.IsZero() || a.requestWarningSent {
		return
	}
	if a.requestCheckAt.IsZero() {
		if catalogLoad {
			a.requestCheckAt = now.Add(15 * time.Second)
		}
		return
	}
	if !now.Before(a.requestCheckAt) {
		a.requestWarningSent = true
		c.notifyAcceleration("游戏可能未使用 SWD 加速", "已检测到播放事件，但未收到游戏请求。\n请检查游戏加速器或代理程序。")
	}
}

func (c *Console) confirmAcceleration(arrived time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// Only a request that started after this round became ready can confirm it.
	if c.closing || c.httpServer == nil || c.activation.Phase != "waiting" ||
		c.activation.confirmed || !arrived.After(c.activation.ReadyAt) {
		return
	}
	c.activation.confirmed = true
	c.notifyAcceleration("加速已生效", "正在为游戏提供视频。")
}

func (c *Console) beginVideoRequest(arrived time.Time) func() bool {
	c.mu.Lock()
	generation := c.activationGeneration
	eligible := c.httpServer != nil && c.activation.Phase == "waiting" && !arrived.Before(c.activation.ReadyAt)
	c.mu.Unlock()
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		if !eligible || generation != c.activationGeneration || c.httpServer == nil || c.activation.Phase != "waiting" {
			return false
		}
		first := c.activation.FirstRequest.IsZero()
		if first || arrived.Before(c.activation.FirstRequest) {
			c.activation.FirstRequest = arrived
		}
		return first
	}
}

// Caller owns lifecycleMu. All explicit connection operations share this
// preflight and helper, regardless of the configured exit policy.
func (c *Console) changeHostsLocked(action string) error {
	c.mu.Lock()
	closing, restore := c.closing, c.settings.RestoreHostsOnStopOrExit
	c.mu.Unlock()
	if closing {
		return rejectRequest(errors.New("程序正在退出"))
	}
	return c.editor.hosts.change(action, restore)
}

// Prepare restoration without enabling acceleration or changing hosts.
func (c *Console) prepareHostsRestore() error {
	c.lifecycleMu.Lock()
	defer c.lifecycleMu.Unlock()
	c.mu.Lock()
	closing, restore := c.closing, c.settings.RestoreHostsOnStopOrExit
	c.mu.Unlock()
	if closing {
		return rejectRequest(errors.New("程序正在退出"))
	}
	if !restore {
		return nil
	}
	if err := c.editor.hosts.prepareRestore(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.editor.hosts.prepared.Load() && c.activation.restorePermissionMissing {
		c.activation.ConnectionError = ""
		c.activation.restorePermissionMissing = false
	}
	return nil
}
