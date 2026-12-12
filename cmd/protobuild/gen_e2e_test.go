package protobuild

import (
	"os"
	"os/exec"
	"path/filepath"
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
