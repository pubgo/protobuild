package protobuild

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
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

func TestCollectDepsProtoFiles(t *testing.T) {
	root := t.TempDir()
	write := func(rel string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755)
		os.WriteFile(filepath.Join(root, rel), []byte("syntax"), 0o644)
	}
	write("vendor/err/code.proto")
	write("vendor/err/errors.proto")
	write("vendor/google/protobuf/timestamp.proto") // WKT decoy
	write("vendor/skip/x.proto")

	orig, _ := os.Getwd()
	os.Chdir(root)
	t.Cleanup(func() { os.Chdir(orig) })

	got := collectDepsProtoFiles("vendor", []string{"vendor/skip"})
	want := []string{"vendor/err/code.proto", "vendor/err/errors.proto"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := collectDepsProtoFiles("vendor-missing", nil); got != nil {
		t.Fatalf("missing vendor → nil, got %v", got)
	}
}

func TestVendorRelPathAndStrip(t *testing.T) {
	// 锚点必须是调用时 cwd（protoc 子进程继承它），而非 init 期包变量 pwd：
	// e2e chdir 到沙盒后，绝对 vendor 需相对沙盒根。
	tmp := t.TempDir()
	// vendor 必须真实存在：vendorRelPath 对绝对路径做 EvalSymlinks（macOS
	// /var/folders 是符号链接），不存在的路径无法解析。
	os.MkdirAll(filepath.Join(tmp, "proto-vendor"), 0o755)
	orig, _ := os.Getwd()
	os.Chdir(tmp)
	t.Cleanup(func() { os.Chdir(orig) })

	if got := vendorRelPath("proto-vendor"); got != "proto-vendor" {
		t.Fatalf("relative vendor unchanged, got %q", got)
	}
	abs := filepath.Join(tmp, "proto-vendor")
	if got := vendorRelPath(abs); got != "proto-vendor" {
		t.Fatalf("abs vendor → rel to cwd, got %q", got)
	}

	m := map[string]*Config{
		"proto/v1": {},
		filepath.Join("proto", "proto-vendor", "err"): {},
	}
	stripVendorDirs(m, "proto/proto-vendor")
	if _, ok := m[filepath.Join("proto", "proto-vendor", "err")]; ok {
		t.Fatal("vendor subtree must be stripped")
	}
	if _, ok := m["proto/v1"]; !ok {
		t.Fatal("root dir must stay")
	}
}

func TestRunDepsGenFailFast(t *testing.T) {
	b := NewProtocBuilder(nil, "vendor", ".")
	enabled := []*plugin{{Name: "es", IncludeDeps: true, Include: []string{"vendor/err"}}}

	if err := runDepsGen(b, &Config{}, enabled, nil); err == nil || !strings.Contains(err.Error(), "vendor") {
		t.Fatalf("empty depFiles must fail with vendor hint, got %v", err)
	}
	err := runDepsGen(b, &Config{}, enabled, []string{"vendor/other/x.proto"})
	if err == nil || !strings.Contains(err.Error(), "include") {
		t.Fatalf("zero aggregate match must fail with include hint, got %v", err)
	}
}

func TestBuild_DepsFilesExplicitList(t *testing.T) {
	// 匹配用 repo-root 相对（include 命中 vendor 文件），命令串用 vendor 相对
	// 拼写（剥 vendor 前缀）——protoc 对相对参数做 -I 子路径匹配，绝对 -I
	// 永远匹配不上，只有 vendor 相对拼写能在相对/绝对 vendor 下都得到正确
	// canonical（实验证据见 specs/2026-12-13-deps-codegen-design.md）。
	b := NewProtocBuilder(nil, "vendor", ".")
	c := b.BuildDepsCommand(&Config{Plugins: []*plugin{{Name: "es", Out: "out", SkipBase: true, Opt: pluginOpts{"target=ts"}, IncludeDeps: true, Include: []string{"vendor/err/code.proto"}}}},
		[]string{"vendor/err/code.proto"})
	mains, _ := c.build()
	if len(mains) != 1 {
		t.Fatalf("mains=%v", mains)
	}
	assertEq(t, "deps main", mains[0], "protoc -I vendor -I . --es_out=out --es_opt=target=ts 'err/code.proto'")
}

// TestPrepareDepsStage 锁定 spec 设计 4 的防泄漏护栏时序：vendor 子树目录
// 必须在 root 循环「之前」从 pluginMap 剥除，否则 plain 插件会在 root 阶段
// 生成 vendor 文件（死调用形态的 stripVendorDirs 曾漏过这一点）。
func TestPrepareDepsStage(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "proto")
	os.MkdirAll(sub, 0o755)

	pluginMap := map[string]*Config{
		filepath.Join("proto", "v1"):                  {},
		filepath.Join("proto", "proto-vendor", "err"): {},
	}
	cfg := &Config{
		Root:    []string{sub},
		Vendor:  "proto/proto-vendor",
		Plugins: []*plugin{{Name: "es", IncludeDeps: true, Include: []string{"proto/proto-vendor/err/code.proto"}}},
	}

	enabled, err := prepareDepsStage(pluginMap, cfg)
	if err != nil || len(enabled) != 1 {
		t.Fatalf("enabled=%v err=%v", enabled, err)
	}
	if _, ok := pluginMap[filepath.Join("proto", "proto-vendor", "err")]; ok {
		t.Fatal("vendor subtree must be stripped BEFORE the root loop")
	}
	if _, ok := pluginMap[filepath.Join("proto", "v1")]; !ok {
		t.Fatal("root dir must stay")
	}

	// 零开启：map 零改动（默认路径零变化）
	m2 := map[string]*Config{filepath.Join("proto", "proto-vendor"): {}}
	cfg2 := &Config{Root: []string{sub}, Vendor: "proto/proto-vendor", Plugins: []*plugin{{Name: "go"}}}
	if enabled, _ := prepareDepsStage(m2, cfg2); len(enabled) != 0 {
		t.Fatal("no include_deps → no enabled")
	}
	if _, ok := m2[filepath.Join("proto", "proto-vendor")]; !ok {
		t.Fatal("default path must not touch pluginMap")
	}

	// 顶层未开但嵌套声明 include_deps：仍要报错（不可静默）
	os.MkdirAll(filepath.Join(sub, "v1"), 0o755)
	os.WriteFile(filepath.Join(sub, "v1", protoPluginCfg),
		[]byte("plugins:\n  - name: es\n    include_deps: true\n"), 0o644)
	if _, err := prepareDepsStage(pluginMap, cfg); err == nil {
		t.Fatal("nested include_deps must fail even when top-level enabled")
	}
}
