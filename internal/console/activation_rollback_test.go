package console

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"still-wanna-dance/internal/applog"
)

func TestAccelerationRollbackRetainsHelperForRetry(t *testing.T) {
	for _, initial := range []string{hostsBaseline, hostsBaseline + "\r\n127.0.0.1 nya.xin.moe " + marker + "\r\n"} {
		c := testConsole(t)
		h, launches := fixtureHostsController(t, initial)
		c.editor.hosts = h
		change := func(action string) error {
			if err := c.changeHostsLocked(action); err != nil {
				return err
			}
			if action == "enable" {
				return errors.New("fixture failure after hosts update")
			}
			if c.httpServer == nil {
				t.Fatal("gateway stopped before rollback")
			}
			return nil
		}
		for range 2 {
			if err := c.enableAcceleration(h.status, change); err == nil {
				t.Fatal("failed hosts update reported success")
			}
			if readHostsFixture(t, h.path) != initial || c.httpServer != nil || c.activation.Phase != "failed" || *launches != 1 {
				t.Fatal("failed activation did not restore its original state or reuse the helper")
			}
		}
		if err := c.enableAcceleration(h.status, c.changeHostsLocked); err != nil || !h.status().Ready || c.httpServer == nil || *launches != 1 {
			t.Fatal("retry failed to reuse authorized helper", err)
		}
	}
}

func TestAccelerationFailurePreservesExistingGatewayAndConnection(t *testing.T) {
	for _, running := range []bool{false, true} {
		for _, ready := range []bool{false, true} {
			c := testConsole(t)
			initial := hostsBaseline
			if ready {
				initial, _ = transformHosts(initial, "enable")
			}
			h, _ := fixtureHostsController(t, initial)
			c.editor.hosts = h
			if running {
				if err := c.start(); err != nil {
					t.Fatal(err)
				}
			}
			server := c.httpServer
			checks := 0
			inspect := func() HostsStatus {
				checks++
				if checks == 2 {
					return HostsStatus{Message: "fixture failed verification"}
				}
				return h.status()
			}
			if err := c.enableAcceleration(inspect, c.changeHostsLocked); err == nil || c.httpServer != server || readHostsFixture(t, h.path) != initial {
				t.Fatal("failure changed preexisting state", running, ready, err)
			}
			if !strings.Contains(c.activation.ConnectionError, "fixture failed verification") || c.cdnError != "" {
				t.Fatal("verification failure was attributed to the service", c.activation, c.cdnError)
			}
		}
	}
}

func TestAccelerationReportsRollbackFailureAndKeepsConcurrentHostsEdit(t *testing.T) {
	c := testConsole(t)
	h, launches := fixtureHostsController(t, hostsBaseline)
	c.editor.hosts = h
	var edited string
	change := func(action string) error {
		if err := c.changeHostsLocked(action); err != nil {
			return err
		}
		if action == "enable" {
			edited = readHostsFixture(t, h.path) + "127.0.0.1 api.udon.dance # user\r\n"
			if err := os.WriteFile(h.path, []byte(edited), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}
	err := c.enableAcceleration(h.status, change)
	if err == nil || !strings.Contains(err.Error(), "未能撤销") || !strings.Contains(c.activation.Error, "未能撤销") || c.activation.Phase != "failed" || c.httpServer != nil || readHostsFixture(t, h.path) != edited || *launches != 1 {
		t.Fatal("rollback failure hidden or concurrent hosts edit overwritten", err, c.activation)
	}
	if c.activation.ConnectionError != c.activation.Error || !strings.Contains(c.activation.ConnectionError, "hosts 接入检查未通过") || c.cdnError != "" {
		t.Fatal("verification and rollback failures belong to the connection", c.activation, c.cdnError)
	}
	var logs bytes.Buffer
	applog.New(&logs, applog.Info).Error("操作失败", hostsLogFields(err))
	if !strings.Contains(logs.String(), "hosts_enable.stage=verify") || !strings.Contains(logs.String(), "hosts_rollback.stage=concurrent_change") || strings.Contains(logs.String(), "error_code") {
		t.Fatal(logs.String())
	}
}
