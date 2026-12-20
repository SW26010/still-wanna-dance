//go:build !with_mihomo

package console

import (
	"encoding/json"
	"net/http"
)

// The standard build owns neither the protected document nor its metadata.
// Leave both in the latest on-disk field map, even during startup and repair.
type proxyConfigurationInfo struct{}
type proxyImportDraft struct{}
type proxyNodeStatus struct{}

func loadProxyNodes(map[string]json.RawMessage, *Settings)      {}
func saveProxyNodes(map[string]json.RawMessage, Settings) error { return nil }

func (c *settingsEditor) mergeProxyNodes(s, _ Settings) (Settings, error) {
	if s.nodeImportID != "" {
		return s, invalidSetting(errMihomoUnavailable, "upstreamMode")
	}
	return s, nil
}

func validateProxyNodeSelection(Settings) error                          { return nil }
func (*settingsEditor) proxyImportHandler(string, bool) http.HandlerFunc { return nil }
func (*settingsEditor) proxyNodesStatus() *proxyNodeStatus               { return nil }
func (*Console) proxyNodesStatusLocked() *proxyNodeStatus                { return nil }
func (*Console) handleDashboard(http.ResponseWriter, *http.Request) bool { return false }
func (*Console) startMihomoLocked() error                                { return nil }

func (*Console) mihomoNetworkFor(Settings) (upstreamDialFunc, *http.Client, error) {
	return nil, nil, errMihomoUnavailable
}
