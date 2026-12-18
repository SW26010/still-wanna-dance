package apppaths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLayoutIsLazyAndSeparatesSiblingConfigurations(t *testing.T) {
	root := t.TempDir()
	p := ForConfig(DefaultConfig(filepath.Join(root, "SWD.exe")))
	if p.Config != filepath.Join(root, "config.json") || p.Root != root || p.DefaultDatabase != filepath.Join("data", "database", "storage.sqlite") || p.DefaultVideo != "videos" || p.LogDir != filepath.Join(root, "logs") || p.DiagnosticsDir != filepath.Join(root, "diagnostics") {
		t.Fatal(p)
	}
	for _, name := range []string{"a.json", "b.json", "a.yaml"} {
		q := ForConfig(filepath.Join(p.Root, name))
		if q.Root != filepath.Join(p.Root, name+".d") || q.DefaultDatabase != filepath.Join(name+".d", "data", "database", "storage.sqlite") || q.DefaultVideo != filepath.Join(name+".d", "videos") {
			t.Fatal(q)
		}
		if q.Terms == p.Terms || q.VideoImport == p.VideoImport || q.LogDir == p.LogDir || q.DiagnosticsDir != filepath.Join(q.Root, "diagnostics") || q.Lock == p.Lock || q.State("batch-last-success") == p.State("batch-last-success") {
			t.Fatal("shared companions", q)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal("path resolution created files", entries, err)
	}
}

func TestReservedCompanionsCannotBeConfigurations(t *testing.T) {
	for _, name := range []string{"terms.json", "CHANNEL.KEY", "config.lock", "data", "storage", "logs", "diagnostics", "state", "videos", "work", "licenses"} {
		if err := ValidateConfigPath(filepath.Join(t.TempDir(), name)); err == nil {
			t.Fatal(name)
		}
	}
}
