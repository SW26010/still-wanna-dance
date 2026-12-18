// Package apppaths defines the portable application's file ownership boundaries.
// Resolving paths never creates directories. Writers create only their parents.
package apppaths

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

const ConfigVersion = 8

type Paths struct {
	Config, Root, Lock, StateDir, Terms, ChannelKey, VideoImport, LogDir, DiagnosticsDir, DefaultDatabase, DefaultVideo string
}

func DefaultConfig(executable string) string {
	return filepath.Join(filepath.Dir(executable), "config.json")
}

// ForConfig takes an absolute configuration filename. config.json owns its
// directory; any other filename owns a sibling <full-filename>.d directory.
// Relative user paths are always based on the configuration's parent directory.
func ForConfig(config string) Paths {
	base := filepath.Base(config)
	root := filepath.Dir(config)
	canonical := base == "config.json" || (runtime.GOOS == "windows" && strings.EqualFold(base, "config.json"))
	prefix := ""
	if !canonical {
		root = config + ".d"
		prefix = base + ".d"
	}
	state := filepath.Join(root, "data", "state")
	return Paths{Config: config, Root: root, Lock: filepath.Join(root, "config.lock"),
		StateDir: state, Terms: filepath.Join(state, "terms.json"), ChannelKey: filepath.Join(state, "channel.key"), VideoImport: filepath.Join(state, "video-import.sqlite"),
		LogDir: filepath.Join(root, "logs"), DiagnosticsDir: filepath.Join(root, "diagnostics"),
		DefaultDatabase: filepath.Join(prefix, "data", "database", "storage.sqlite"), DefaultVideo: filepath.Join(prefix, "videos")}
}

func (p Paths) State(name string) string { return filepath.Join(p.StateDir, name+".json") }

// Reserve canonical companions so a second configuration cannot overwrite them.
func ValidateConfigPath(config string) error {
	if strings.HasSuffix(strings.ToLower(filepath.Base(config)), ".swd-tmp") {
		return fmt.Errorf("配置文件名不能使用原子写入保留后缀 .swd-tmp")
	}
	for _, name := range []string{"terms.json", "channel.key", "config.lock", "data", "state", "logs", "diagnostics", "storage", "videos", "work", "licenses"} {
		if strings.EqualFold(filepath.Base(config), name) {
			return fmt.Errorf("配置文件名 %s 为应用数据保留名称，请使用 config.json 或其他独立名称", name)
		}
	}
	return nil
}
