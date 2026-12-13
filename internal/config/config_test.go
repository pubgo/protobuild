package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadIncludeDeps(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "protobuf.yaml")
	if err := os.WriteFile(path, []byte("plugins:\n  - name: es\n    include_deps: true\n    include: [proto-vendor/errorpb]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Plugins) != 1 || !cfg.Plugins[0].IncludeDeps {
		t.Fatalf("IncludeDeps not parsed: %+v", cfg.Plugins)
	}
}

func TestSaveOmitsFalseIncludeDeps(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "protobuf.yaml")
	if err := os.WriteFile(path, []byte("plugins:\n  - name: go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.yaml")
	if err := Save(out, cfg); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(out)
	if strings.Contains(string(data), "include_deps") {
		t.Fatalf("false IncludeDeps must be omitted, got:\n%s", data)
	}
}

func TestMatchPatternExported(t *testing.T) {
	if !MatchPattern("proto-vendor/errorpb/code.proto", "proto-vendor/errorpb") {
		t.Fatal("prefix match failed")
	}
	if MatchPattern("proto-vendor/errorpbx/x.proto", "proto-vendor/errorpb") {
		t.Fatal("boundary violated")
	}
}
