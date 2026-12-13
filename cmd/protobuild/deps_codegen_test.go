package protobuild

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnabledDepsPlugins(t *testing.T) {
	plain := &plugin{Name: "go", IncludeDeps: true}                        // 无过滤 → 报错
	ok := &plugin{Name: "es", IncludeDeps: true, Include: []string{"p/x"}} // 合法
	if _, err := enabledDepsPlugins([]*plugin{plain}); err == nil {
		t.Fatal("plain include_deps must fail")
	}
	got, err := enabledDepsPlugins([]*plugin{{Name: "go"}, ok})
	if err != nil || len(got) != 1 || got[0] != ok {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, _ := enabledDepsPlugins([]*plugin{{Name: "go"}}); len(got) != 0 {
		t.Fatal("no include_deps → empty")
	}
}

func TestNestedDepsPluginsErr(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "proto", "v1")
	os.MkdirAll(sub, 0o755)
	os.WriteFile(filepath.Join(sub, protoPluginCfg),
		[]byte("plugins:\n  - name: es\n    include_deps: true\n"), 0o644)
	if err := nestedDepsPluginsErr([]string{filepath.Join(dir, "proto")}); err == nil {
		t.Fatal("nested include_deps must fail")
	}
	os.WriteFile(filepath.Join(sub, protoPluginCfg), []byte("plugins:\n  - name: es\n"), 0o644)
	if err := nestedDepsPluginsErr([]string{filepath.Join(dir, "proto")}); err != nil {
		t.Fatalf("nested without include_deps must pass: %v", err)
	}
	if err := nestedDepsPluginsErr([]string{filepath.Join(dir, "missing")}); err != nil {
		t.Fatalf("missing root must be skipped: %v", err)
	}
}
