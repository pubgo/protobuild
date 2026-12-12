package protobuild

import (
	"path/filepath"
	"strings"
	"testing"
)

// includes 留空 → 命令前缀固定为 `protoc -I .proto -I .`
func newTestCommand(t *testing.T, plugins []*plugin, files []string) (*ProtocCommand, string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out")
	return &ProtocCommand{
		cfg: &Config{Plugins: plugins}, protoPath: "proto/v1",
		files: files, vendor: ".proto", pwd: ".",
	}, out
}

func assertEq(t *testing.T, name, got, expect string) {
	t.Helper()
	if got != expect {
		t.Fatalf("%s =\n  %s\nexpect\n  %s", name, got, expect)
	}
}

func TestBuild_LegacyGlobUnchanged(t *testing.T) {
	c, out := newTestCommand(t, nil,
		[]string{"proto/v1/a.proto", "proto/v1/b.proto"})
	c.cfg.Plugins = []*plugin{{Name: "go", Out: out}}

	mains, retags := c.build()
	if len(mains) != 1 || len(retags) != 0 {
		t.Fatalf("legacy path: mains=%v retags=%v", mains, retags)
	}
	assertEq(t, "mains[0]", mains[0], "protoc -I .proto -I . --go_out="+out+" proto/v1/*.proto")
}

func TestBuild_IncludeSplitsInvocation(t *testing.T) {
	c, out := newTestCommand(t, nil, []string{"proto/v1/frame.proto", "proto/v1/options.proto"})
	out2 := filepath.Join(t.TempDir(), "out2")
	c.cfg.Plugins = []*plugin{
		{Name: "go", Out: out},
		{Name: "es", Out: out2, Include: []string{"proto/v1/options.proto"}},
	}

	mains, retags := c.build()
	if len(mains) != 2 || len(retags) != 0 {
		t.Fatalf("include split: mains=%v retags=%v", mains, retags)
	}
	assertEq(t, "mains[0]", mains[0], "protoc -I .proto -I . --go_out="+out+" 'proto/v1/frame.proto'")
	assertEq(t, "mains[1]", mains[1], "protoc -I .proto -I . --go_out="+out+" --es_out="+out2+" 'proto/v1/options.proto'")
}

func TestBuild_ExcludeFiltersFile(t *testing.T) {
	c, out := newTestCommand(t, nil, []string{"proto/v1/a.proto", "proto/v1/testdata.proto"})
	out2 := filepath.Join(t.TempDir(), "out2")
	c.cfg.Plugins = []*plugin{
		{Name: "go", Out: out},
		{Name: "es", Out: out2, Exclude: []string{"proto/v1/testdata.proto"}},
	}

	mains, retags := c.build()
	if len(mains) != 2 || len(retags) != 0 {
		t.Fatalf("exclude filter: mains=%v retags=%v", mains, retags)
	}
	assertEq(t, "mains[0]", mains[0], "protoc -I .proto -I . --go_out="+out+" --es_out="+out2+" 'proto/v1/a.proto'")
	assertEq(t, "mains[1]", mains[1], "protoc -I .proto -I . --go_out="+out+" 'proto/v1/testdata.proto'")
}

func TestBuild_RetagRunsAfterMains(t *testing.T) {
	c, out := newTestCommand(t, nil, []string{"proto/v1/frame.proto", "proto/v1/options.proto"})
	out2 := filepath.Join(t.TempDir(), "out2")
	out3 := filepath.Join(t.TempDir(), "out3")
	c.cfg.Plugins = []*plugin{
		{Name: "go", Out: out},
		{Name: reTagPluginName, Out: out3},
		{Name: "es", Out: out2, Include: []string{"proto/v1/options.proto"}},
	}

	mains, retags := c.build()
	// retag 是无过滤插件：进每一组，retag 命令按组拆分（先全部 main 再全部 retag）
	if len(mains) != 2 || len(retags) != 2 {
		t.Fatalf("retag split: mains=%v retags=%v", mains, retags)
	}
	assertEq(t, "mains[0]", mains[0], "protoc -I .proto -I . --go_out="+out+" 'proto/v1/frame.proto'")
	assertEq(t, "mains[1]", mains[1], "protoc -I .proto -I . --go_out="+out+" --es_out="+out2+" 'proto/v1/options.proto'")
	assertEq(t, "retags[0]", retags[0], "protoc -I .proto -I . --retag_out="+out3+" 'proto/v1/frame.proto'")
	assertEq(t, "retags[1]", retags[1], "protoc -I .proto -I . --retag_out="+out3+" 'proto/v1/options.proto'")
	for i, m := range mains {
		if strings.Contains(m, "--"+reTagPluginName+"_out") {
			t.Fatalf("retag leaked into mains[%d]: %s", i, m)
		}
	}
}

func TestBuild_UnmatchedFileDropped(t *testing.T) {
	c, _ := newTestCommand(t, nil, []string{"proto/v1/frame.proto", "proto/v1/options.proto"})
	out2 := filepath.Join(t.TempDir(), "out2")
	c.cfg.Plugins = []*plugin{
		{Name: "es", Out: out2, Include: []string{"proto/v1/options.proto"}},
	}

	mains, retags := c.build()
	if len(mains) != 1 || len(retags) != 0 {
		t.Fatalf("unmatched drop: mains=%v retags=%v", mains, retags)
	}
	assertEq(t, "mains[0]", mains[0], "protoc -I .proto -I . --es_out="+out2+" 'proto/v1/options.proto'")
	if strings.Contains(mains[0], "frame.proto") {
		t.Fatalf("unmatched file must not be generated: %s", mains[0])
	}
}

func TestBuild_SkipRunFilteredEntryFallsBackToGlob(t *testing.T) {
	c, out := newTestCommand(t, nil, []string{"proto/v1/a.proto", "proto/v1/b.proto"})
	c.cfg.Plugins = []*plugin{
		{Name: "go", Out: out},
		{Name: "es", Out: filepath.Join(t.TempDir(), "out2"), Include: []string{"proto/v1/options.proto"}, SkipRun: true},
	}

	mains, retags := c.build()
	if len(mains) != 1 || len(retags) != 0 {
		t.Fatalf("skip_run fallback: mains=%v retags=%v", mains, retags)
	}
	assertEq(t, "mains[0]", mains[0], "protoc -I .proto -I . --go_out="+out+" proto/v1/*.proto")
}

func TestBuild_TwoFilteredEntriesNoAliasing(t *testing.T) {
	// plain 数为 3 时 cap=4：组插件列表若复用 plain 背底数组，第二组会覆写第一组尾部元素
	c, out := newTestCommand(t, nil, []string{"proto/v1/a.proto", "proto/v1/b.proto", "proto/v1/c.proto"})
	out2 := filepath.Join(t.TempDir(), "out2")
	out3 := filepath.Join(t.TempDir(), "out3")
	c.cfg.Plugins = []*plugin{
		{Name: "go", Out: out},
		{Name: "go-grpc", Out: out},
		{Name: "python", Out: out},
		{Name: "es", Out: out2, Include: []string{"proto/v1/a.proto"}},
		{Name: "cpp", Out: out3, Include: []string{"proto/v1/b.proto"}},
	}

	mains, retags := c.build()
	if len(mains) != 3 || len(retags) != 0 {
		t.Fatalf("two filtered entries: mains=%v retags=%v", mains, retags)
	}
	assertEq(t, "mains[0]", mains[0], "protoc -I .proto -I . --go_out="+out+" --go-grpc_out="+out+
		" --python_out="+out+" --es_out="+out2+" 'proto/v1/a.proto'")
	assertEq(t, "mains[1]", mains[1], "protoc -I .proto -I . --go_out="+out+" --go-grpc_out="+out+
		" --python_out="+out+" --cpp_out="+out3+" 'proto/v1/b.proto'")
	assertEq(t, "mains[2]", mains[2], "protoc -I .proto -I . --go_out="+out+" --go-grpc_out="+out+
		" --python_out="+out+" 'proto/v1/c.proto'")
}

func TestBuild_SameNameFilteredEntries(t *testing.T) {
	// 组键必须按条目身份区分：同名两条过滤条目各自只作用于自己的文件集
	c, _ := newTestCommand(t, nil, []string{"proto/v1/a.proto", "proto/v1/b.proto"})
	out1 := filepath.Join(t.TempDir(), "out1")
	out2 := filepath.Join(t.TempDir(), "out2")
	c.cfg.Plugins = []*plugin{
		{Name: "python", Out: out1, Include: []string{"proto/v1/a.proto"}},
		{Name: "python", Out: out2, Include: []string{"proto/v1/b.proto"}},
	}

	mains, retags := c.build()
	if len(mains) != 2 || len(retags) != 0 {
		t.Fatalf("same-name entries: mains=%v retags=%v", mains, retags)
	}
	assertEq(t, "mains[0]", mains[0], "protoc -I .proto -I . --python_out="+out1+" 'proto/v1/a.proto'")
	assertEq(t, "mains[1]", mains[1], "protoc -I .proto -I . --python_out="+out2+" 'proto/v1/b.proto'")
}

func TestBuild_DocAggregatorOwnGroup(t *testing.T) {
	// doc 是聚合型插件（输出覆盖整个文件集）：拆组会让后一组覆盖前一组产物，须独立跑全量文件
	c, out := newTestCommand(t, nil, []string{"proto/v1/a.proto", "proto/v1/b.proto"})
	outDoc := filepath.Join(t.TempDir(), "doc")
	out2 := filepath.Join(t.TempDir(), "out2")
	c.cfg.Plugins = []*plugin{
		{Name: "doc", Out: outDoc},
		{Name: "go", Out: out},
		{Name: "es", Out: out2, Include: []string{"proto/v1/b.proto"}},
	}

	mains, retags := c.build()
	if len(mains) != 3 || len(retags) != 0 {
		t.Fatalf("doc aggregator: mains=%v retags=%v", mains, retags)
	}
	assertEq(t, "mains[0]", mains[0], "protoc -I .proto -I . --doc_out="+filepath.Join(outDoc, "proto/v1")+
		" 'proto/v1/a.proto' 'proto/v1/b.proto'")
	assertEq(t, "mains[1]", mains[1], "protoc -I .proto -I . --go_out="+out+" 'proto/v1/a.proto'")
	assertEq(t, "mains[2]", mains[2], "protoc -I .proto -I . --go_out="+out+" --es_out="+out2+" 'proto/v1/b.proto'")
}

func TestMergePluginConfig_FilterEntryReplacedWholesale(t *testing.T) {
	base := &Config{Plugins: []*plugin{
		{Name: "go"},
		{Name: "es", Include: []string{"a.proto"}},
	}}

	merged := mergePluginConfig(base, &Config{Plugins: []*plugin{{Name: "gateway"}}})
	if len(merged.Plugins) != 1 || merged.Plugins[0].Name != "gateway" {
		t.Fatalf("child plugins must replace wholesale, got %v", merged.Plugins)
	}

	// child 缺席：过滤字段随条目透传，不被剥掉
	merged = mergePluginConfig(base)
	if len(merged.Plugins) != 2 {
		t.Fatalf("base passthrough broken: %v", merged.Plugins)
	}
	if merged.Plugins[1].Name != "es" || len(merged.Plugins[1].Include) != 1 || merged.Plugins[1].Include[0] != "a.proto" {
		t.Fatalf("filter fields must ride the entry through merge, got %v", merged.Plugins[1])
	}
}
