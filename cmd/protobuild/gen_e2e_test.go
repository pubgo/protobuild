package protobuild

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestGenE2E_PerFilePluginSelection 用真实 protoc 在沙盒里验证 per-file 选择：
// python 输出全部文件，cpp 只输出 a.proto。CI test job 未装 protoc 时跳过。
func TestGenE2E_PerFilePluginSelection(t *testing.T) {
	if _, err := exec.LookPath("protoc"); err != nil {
		t.Skip("protoc not installed")
	}

	root := t.TempDir()
	outAll := filepath.Join(t.TempDir(), "all")
	outSel := filepath.Join(t.TempDir(), "sel")
	vendor := filepath.Join(t.TempDir(), "vendor")
	if err := os.MkdirAll(vendor, 0o755); err != nil {
		t.Fatal(err)
	}

	writeProto := func(rel, msg string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("syntax = \"proto3\";\n\npackage v1;\n\nmessage "+msg+" {\n  string x = 1;\n}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeProto(filepath.Join("proto", "v1", "a.proto"), "A")
	writeProto(filepath.Join("proto", "v1", "b.proto"), "B")

	origWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWd) })

	cfg := &Config{
		Plugins: []*plugin{
			{Name: "python", Out: outAll},
			{Name: "cpp", Out: outSel, Include: []string{"proto/v1/a.proto"}},
		},
	}
	files := []string{"proto/v1/a.proto", "proto/v1/b.proto"}

	builder := NewProtocBuilder(nil, vendor, ".")
	if err := builder.BuildCommand(cfg, "proto/v1", files).Execute(); err != nil {
		t.Fatalf("gen failed: %v", err)
	}

	// protoc 输出保留 import 路径：<out>/proto/v1/a_pb2.py，须递归收集
	baseNames := func(dir string) map[string]bool {
		t.Helper()
		names := map[string]bool{}
		_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				names[d.Name()] = true
			}
			return nil
		})
		return names
	}

	all := baseNames(outAll)
	if !all["a_pb2.py"] || !all["b_pb2.py"] {
		t.Fatalf("outAll missing expected python outputs: %v", all)
	}

	sel := baseNames(outSel)
	if !sel["a.pb.cc"] {
		t.Fatalf("outSel missing a.pb.cc: %v", sel)
	}
	for name := range sel {
		if name == "b.pb.cc" || name == "b.pb.h" || name == "b_pb2.py" {
			t.Fatalf("b.proto must not be generated in sel output: %v", sel)
		}
	}
}

// TestGenE2E_DepsCodegen 用真实 protoc 验证 include_deps 产码：plain 插件
// 看不到 vendor 文件，WKT 硬排除，vendor 产物 canonical 路径无 vendor/ 前缀
// （与 buf module root 语义对齐）。CI test job 未装 protoc 时跳过。
func TestGenE2E_DepsCodegen(t *testing.T) {
	if _, err := exec.LookPath("protoc"); err != nil {
		t.Skip("protoc not installed")
	}

	root := t.TempDir()
	outAll := filepath.Join(t.TempDir(), "all")
	outSel := filepath.Join(t.TempDir(), "sel")
	vendorDir := filepath.Join(root, "vendor")

	writeFile := func(rel, content string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("proto/v1/frame.proto", "syntax = \"proto3\";\n\npackage v1;\n\nimport \"err/code.proto\";\n\nmessage Frame {\n  err.Code code = 1;\n}\n")
	writeFile("proto/v1/extra.proto", "syntax = \"proto3\";\n\npackage v1;\n\nmessage Extra {\n  string x = 1;\n}\n")
	writeFile("vendor/err/code.proto", "syntax = \"proto3\";\n\npackage err;\n\nenum Code {\n  CODE_OK = 0;\n}\n")
	writeFile("vendor/google/protobuf/timestamp.proto", "syntax = \"proto3\";\n\npackage google.protobuf;\n\nmessage Timestamp {}\n")

	origWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWd) })

	cfg := &Config{Plugins: []*plugin{
		{Name: "python", Out: outAll}, // plain：绝不能看到 vendor 文件
		{
			Name: "cpp", Out: outSel, IncludeDeps: true,
			Include: []string{"proto/v1/frame.proto", "vendor/err/code.proto"},
		},
	}}

	enabled, err := enabledDepsPlugins(cfg.Plugins)
	if err != nil || len(enabled) != 1 {
		t.Fatalf("enabled=%v err=%v", enabled, err)
	}

	builder := NewProtocBuilder(nil, vendorDir, ".")

	// root 阶段（沿 handler 次序：root 先）
	rootCmd := builder.BuildCommand(cfg, "proto/v1", []string{"proto/v1/frame.proto", "proto/v1/extra.proto"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("root gen failed: %v", err)
	}

	// deps 阶段（沿 handler 次序：deps 后）
	depFiles := collectDepsProtoFiles(vendorDir, nil)
	if len(depFiles) != 1 || depFiles[0] != "vendor/err/code.proto" {
		t.Fatalf("depFiles=%v (WKT must be excluded)", depFiles)
	}
	if err := runDepsGen(builder, cfg, enabled, depFiles); err != nil {
		t.Fatalf("deps gen failed: %v", err)
	}

	relPaths := func(dir string) map[string]bool {
		t.Helper()
		paths := map[string]bool{}
		_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, relErr := filepath.Rel(dir, path)
			if relErr != nil {
				t.Fatal(relErr)
			}
			paths[rel] = true
			return nil
		})
		return paths
	}

	all := relPaths(outAll)
	if !all[filepath.Join("proto", "v1", "extra_pb2.py")] || !all[filepath.Join("proto", "v1", "frame_pb2.py")] {
		t.Fatalf("outAll missing python outputs: %v", all)
	}
	for p := range all {
		if strings.HasPrefix(p, "vendor/") || strings.HasPrefix(p, "err/") {
			t.Fatalf("plain plugin saw vendor files: %v", p)
		}
	}

	sel := relPaths(outSel)
	if !sel[filepath.Join("err", "code.pb.h")] || !sel[filepath.Join("err", "code.pb.cc")] {
		t.Fatalf("outSel missing vendor outputs at canonical err/ path (must have no vendor/ prefix): %v", sel)
	}
	if !sel[filepath.Join("proto", "v1", "frame.pb.h")] {
		t.Fatalf("outSel missing root frame output: %v", sel)
	}
	for p := range sel {
		if strings.HasPrefix(p, "vendor/") || strings.HasPrefix(p, "google/") || strings.Contains(p, "extra") {
			t.Fatalf("outSel must not contain WKT/excluded/plain-only outputs: %v", p)
		}
	}
}
