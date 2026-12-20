package console

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"still-wanna-dance/internal/applog"
	"still-wanna-dance/internal/blocksched"
	"still-wanna-dance/internal/buildinfo"
	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/upstreamnet"
)

var errMihomoUnavailable = errors.New("当前配置使用内置 Mihomo。请使用内置 Mihomo 版，或在「设置 → 网络」选择直连或外部 SOCKS5。")

type Settings struct {
	themeFallback                bool // Keep the original file value until the theme is explicitly saved.
	nodeSnapshot                 string
	nodeInfo                     proxyConfigurationInfo
	nodeSecret                   string
	nodeSecretError              string
	nodeImportID                 string // transient request only; cleared before publish
	proxySecret                  string
	proxySecretError             string
	RequestRetentionDays         int          `json:"requestRetentionDays"`
	RequestRetentionMode         string       `json:"requestRetentionMode"`
	AutoAccelerate               bool         `json:"autoAccelerate"`
	AutoOpenWebUI                bool         `json:"autoOpenWebUI"`
	ExitWithVRChat               bool         `json:"exitWithVRChat"`
	Theme                        string       `json:"theme"`
	LogLevel                     string       `json:"logLevel"`
	LogBudgetBytes               int64        `json:"logBudgetBytes"`
	RestoreHostsOnStopOrExit     bool         `json:"restoreHostsOnStopOrExit"`
	PrepareAheadSeconds          int          `json:"prepareAheadSeconds"`
	DownloadConcurrencySoftLimit int          `json:"downloadConcurrencySoftLimit"`
	DownloadGrowIntervalMS       int          `json:"downloadGrowIntervalMS"`
	LocalProtectionGraceSeconds  int          `json:"localProtectionGraceSeconds"`
	UpstreamMode                 string       `json:"upstreamMode"`
	DirectPresetIPs              presetIPList `json:"directPresetIPs,omitempty"`
	ProxyBackend                 string       `json:"proxyBackend"`
	SOCKS5Address                string       `json:"socks5Address"`
	SOCKS5Username               string       `json:"socks5Username"`
	SOCKS5Password               string       `json:"socks5Password,omitempty"`
	VideoBudgetBytes             int64        `json:"videoBudgetBytes"`
	VideoStorageMode             string       `json:"videoStorageMode"`
	RetainFavorites              bool         `json:"retainFavorites"`
	DatabasePath                 string       `json:"databasePath"`
	VideoDir                     string       `json:"videoDir"`
	BlockCacheDir                string       `json:"blockCacheDir"` // empty uses the executable's work directory
	VRChatLogDir                 string       `json:"vrchatLogDir"`  // empty follows the current user's default
}

// Compact JSON keeps settings snapshots immutable and comparable by value.
// The original entries remain editable, including an invalid file in recovery.
type presetIPList string

func (p *presetIPList) UnmarshalJSON(data []byte) error {
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return err
	}
	switch value := compact.String(); value {
	case "null": // A partial settings request preserves the saved value.
	case "[]":
		*p = ""
	default:
		*p = presetIPList(value)
	}
	return nil
}

func (p presetIPList) MarshalJSON() ([]byte, error) {
	if p == "" {
		return []byte("[]"), nil
	}
	return []byte(p), nil
}

func (p presetIPList) addresses() ([]string, error) {
	if p == "" {
		return nil, nil
	}
	var values []string
	if err := json.Unmarshal([]byte(p), &values); err != nil {
		return nil, fmt.Errorf("directPresetIPs 必须为 IP 字符串数组：%w", err)
	}
	return upstreamnet.NormalizePresetIPs(values)
}

// Decode files over these defaults so null/missing scalars retain their defaults,
// while explicit false and valid zero values survive.
func defaultSettings() Settings {
	return Settings{
		RequestRetentionMode: "unlimited",
		LogBudgetBytes:       applog.DefaultTotalBytes,
		AutoAccelerate:       false, AutoOpenWebUI: true, RestoreHostsOnStopOrExit: true,
		VideoStorageMode: "none", VideoBudgetBytes: 0, RetainFavorites: true,
		DownloadConcurrencySoftLimit: cacheproxy.VideoRequestSoftLimit, DownloadGrowIntervalMS: int(cacheproxy.DefaultDownloadGrowInterval / time.Millisecond),
		LocalProtectionGraceSeconds: int(cacheproxy.DefaultLocalProtectionGrace / time.Second),
	}
}

// Keep the saved preference when video retention is disabled.
func (s Settings) retainFavoritesEnabled() bool {
	return s.VideoStorageMode != "none" && s.RetainFavorites
}

// Settings requests update only submitted fields. Decode over the latest saved
// settings under the lifecycle lock; omitted/null scalars retain their values,
// while explicit false, zero and empty strings still reach normal validation.
type settingsRequest struct {
	Settings
	Theme              *string                  `json:"theme"`
	LogBudget          *int64                   `json:"logBudgetBytes"`
	ProxyImportID      string                   `json:"proxyImportID"`
	ConfirmVideoPolicy *videoPolicyConfirmation `json:"confirmVideoPolicy"`
	Password           *string                  `json:"socks5Password"`
}

func decodeSettingsRequest(data []byte, saved Settings) (settingsRequest, error) {
	input := settingsRequest{Settings: saved}
	if err := json.Unmarshal(data, &input); err != nil {
		return input, err
	}
	if input.Password != nil {
		input.Settings.SOCKS5Password = *input.Password
	}
	if input.Theme != nil {
		input.Settings.Theme = *input.Theme
		input.Settings.themeFallback = false
	}
	if input.LogBudget != nil {
		input.Settings.LogBudgetBytes = *input.LogBudget
	}
	input.Settings.nodeImportID = input.ProxyImportID
	return input, nil
}

// Relative paths belong to the configuration, independent of the launch directory.
func resolveConfigSettings(s Settings, configPath string, checkLogBudget bool) (Settings, error) {
	return normalizeSettings(resolveConfigPaths(s, configPath), checkLogBudget)
}

func resolveConfigPaths(s Settings, configPath string) Settings {
	for _, p := range []*string{&s.DatabasePath, &s.VideoDir, &s.BlockCacheDir, &s.VRChatLogDir} {
		*p = strings.TrimSpace(*p)
		if *p != "" && !filepath.IsAbs(*p) {
			*p = filepath.Join(filepath.Dir(configPath), *p)
		}
	}
	return s
}

// Keep directories inside the portable folder movable; external stores stay absolute.
func storedSettings(s Settings, configPath string) Settings {
	base := filepath.Dir(configPath)
	for _, p := range []*string{&s.DatabasePath, &s.VideoDir, &s.BlockCacheDir, &s.VRChatLogDir} {
		if pathContains(base, *p) {
			if rel, err := filepath.Rel(base, *p); err == nil {
				*p = rel
			}
		}
	}
	return s
}

// Resolve documented default-valued scalars independently of validation, so an
// unrelated invalid field cannot expose valid default syntax as an invalid form.
func settingsWithDefaults(s Settings) Settings {
	if s.LogLevel == "" {
		s.LogLevel = applog.Info.String()
	}
	if s.Theme == "" {
		s.Theme = "system"
	}
	if s.UpstreamMode == "" {
		s.UpstreamMode = "direct"
	}
	if s.ProxyBackend == "" {
		s.ProxyBackend = "external-socks5"
	}
	if s.PrepareAheadSeconds == 0 {
		s.PrepareAheadSeconds = int(blocksched.DefaultPrepareAhead / time.Second)
	}
	return s
}

func normalizeSettings(s Settings, checkLogBudget bool) (Settings, error) {
	s = settingsWithDefaults(s)
	level, err := applog.ParseLevel(s.LogLevel)
	if err != nil {
		return s, invalidSetting(err, "logLevel")
	}
	s.LogLevel = level.String()
	if checkLogBudget {
		if err := validateLogBudget(s.LogBudgetBytes); err != nil {
			return s, invalidSetting(err, "logBudgetBytes")
		}
	}
	if err := validateTheme(s.Theme); err != nil {
		return s, invalidSetting(err, "theme")
	}
	if s.UpstreamMode != "direct" && s.UpstreamMode != "proxy" {
		return s, invalidSetting(errors.New("上游连接必须是 direct 或 proxy"), "upstreamMode")
	}
	if s.UpstreamMode == "direct" {
		if _, err := s.DirectPresetIPs.addresses(); err != nil {
			return s, invalidSetting(err, "directPresetIPs")
		}
	}
	if s.ProxyBackend != "external-socks5" && s.ProxyBackend != "mihomo" {
		return s, invalidSetting(errors.New("代理后端必须是 external-socks5 或 mihomo"), "proxyBackend")
	}
	// Keep a dormant preference (direct + mihomo) usable in either build.
	// Recovery decodes the same file without enabling this upstream.
	if !buildinfo.WithMihomo && s.effectiveUpstream() == "mihomo" {
		return s, invalidSetting(errMihomoUnavailable, "upstreamMode")
	}
	s.SOCKS5Address = strings.TrimSpace(s.SOCKS5Address)
	if s.UpstreamMode != "direct" && s.ProxyBackend == "external-socks5" {
		if err := upstreamnet.ValidateSOCKS5Address(s.SOCKS5Address); err != nil {
			return s, invalidSetting(err, "socks5Address")
		}
		if err := upstreamnet.ValidateSOCKS5Credentials(s.SOCKS5Username, s.SOCKS5Password); err != nil && s.proxySecretError == "" {
			return s, invalidSetting(err, "socks5Username", "socks5Password")
		}
	}
	if s.PrepareAheadSeconds < int(blocksched.MinPrepareAhead/time.Second) || s.PrepareAheadSeconds > int(blocksched.MaxPrepareAhead/time.Second) {
		return s, invalidSetting(errors.New("提前准备时间 M 必须为 100～16000 秒"), "prepareAheadSeconds")
	}
	if s.DownloadConcurrencySoftLimit < 1 || s.DownloadConcurrencySoftLimit > cacheproxy.MaxDownloadConcurrencySoftLimit {
		return s, invalidSetting(errors.New("下载并发上限（软）必须为 1～64"), "downloadConcurrencySoftLimit")
	}
	if s.DownloadGrowIntervalMS < 0 || s.DownloadGrowIntervalMS > int(cacheproxy.MaxDownloadGrowInterval/time.Millisecond) {
		return s, invalidSetting(errors.New("并发增长间隔必须为 0～2000 毫秒"), "downloadGrowIntervalMS")
	}
	if s.LocalProtectionGraceSeconds < 0 || s.LocalProtectionGraceSeconds > int(cacheproxy.MaxLocalProtectionGrace/time.Second) {
		return s, invalidSetting(errors.New("本地延续保护时长必须为 0～10000 秒"), "localProtectionGraceSeconds")
	}
	if s.RequestRetentionDays < 0 || s.RequestRetentionDays > 36500 {
		return s, invalidSetting(errors.New("请求明细保留天数必须为 0～36500"), "requestRetentionDays")
	}
	if s.RequestRetentionMode != "none" && s.RequestRetentionMode != "limited" && s.RequestRetentionMode != "unlimited" {
		return s, invalidSetting(errors.New("请求明细保留选项必须为 none、limited 或 unlimited"), "requestRetentionMode")
	}
	if s.RequestRetentionMode == "limited" && s.RequestRetentionDays == 0 {
		return s, invalidSetting(errors.New("选择「保留指定天数」时，请求明细保留天数必须大于 0"), "requestRetentionDays")
	}
	if s.VideoBudgetBytes < 0 {
		return s, invalidSetting(errors.New("视频存储预算不能为负数"), "videoBudgetBytes")
	}
	if s.VideoStorageMode != "none" && s.VideoStorageMode != "limited" && s.VideoStorageMode != "unlimited" {
		return s, invalidSetting(errors.New("视频保留选项必须为 none、limited 或 unlimited"), "videoStorageMode")
	}
	if s.VideoStorageMode == "limited" && s.VideoBudgetBytes == 0 {
		return s, invalidSetting(errors.New("选择「限制为」时，视频存储预算必须大于 0"), "videoBudgetBytes")
	}
	for _, path := range []*string{&s.DatabasePath, &s.VideoDir, &s.BlockCacheDir, &s.VRChatLogDir} {
		*path = strings.TrimSpace(*path)
		if *path != "" {
			var err error
			*path, err = filepath.Abs(*path)
			if err != nil {
				return s, err
			}
		}
	}
	return s, nil
}

func validateTheme(theme string) error {
	if theme != "system" && theme != "light" && theme != "dark" {
		return errors.New("主题必须为 system、light 或 dark")
	}
	return nil
}

func settingsWithThemeFallback(s Settings) Settings {
	if validateTheme(s.Theme) != nil {
		s.Theme = "system"
		s.themeFallback = true
	}
	return s
}

func validateLogBudget(budget int64) error {
	if budget < applog.MaxBytes {
		return errors.New("程序日志大小上限至少为 1 MiB")
	}
	return nil
}

func pathContains(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
