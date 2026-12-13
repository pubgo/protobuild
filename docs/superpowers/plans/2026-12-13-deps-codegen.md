# gen 支持 deps 产码（include_deps）Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `protobuild gen` 支持为 vendor 内 deps proto 产码：插件级 `include_deps` 开关（默认关闭），vendor 文件作为 files 一等成员参与 `groupByFileFilter` 分组。

**Architecture:** gen handler 在 root 目录循环后追加 deps 阶段：校验（顶层声明 + 必带过滤字段）→ 收集 vendor 树 proto（WKT 硬排除、全局 excludes 生效）→ 合成 Config（仅开启插件）走现有 `BuildCommand`/`groupByFileFilter`/`renderGroup` 执行。文件以 repo-root 相对拼写传入，依赖 protoc `-I` 顺序前缀剥离得到与 buf module 一致的 canonical name。

**Tech Stack:** Go 1.x、protoc、yaml.v3；测试用内置 python/cpp 插件（真实 protoc，缺席跳过）。

**Spec:** `docs/superpowers/specs/2026-12-13-deps-codegen-design.md`

## Global Constraints

- 默认零变化：无任何 `include_deps` 时 gen 的文件宇宙与 protoc 命令串与 v0.5.0 逐字节一致（现有 `protoc_builder_test.go` 全部测试保持通过即是锁定）
- WKT 硬排除：`google/protobuf` 路径前缀（相对 vendor），边界感知（复用 `matchPattern` 语义），配置不可覆盖
- 未开启插件不可见 vendor 文件：合成 `Config.Plugins` 仅含开启插件
- fail-fast 三条：`include_deps` 无 include/exclude → 配置错误；聚合零匹配 → 报错（区分 vendor 空 vs 模式未命中）；嵌套 `protobuf.plugin.yaml` 声明 `include_deps` → 报错不支持
- checksum 不受影响：`Config.Plugins` 已带 `hash:"-"`（util.go structhash 已确认），新字段不入 checksum
- `-I` 次序不可动：`includes → vendor → pwd`（protoc_builder.go `build()` 现状），root 路径命令串零改动
- yaml 标签必须 `include_deps,omitempty`：`saveConfig` 重写 protobuf.yaml 时对既有配置零噪音
- 命名：Go 字段 `IncludeDeps`；报错文案中文，沿仓库风格
- 构建勿加 `-mod vendor`（仓库无 vendor 目录）；CI 门禁 `task all` 本地全绿

## Review Focus

按用户最可能踩坑排序（每条已在对应任务里钉测试）：

1. plain 插件（go/go-grpc/retag）意外给 vendor 文件产 Go 码 → 期望：合成 Config 不含 plain 插件，plain 输出目录无任何 vendor 产物 → Task 6 e2e `outAll` 断言。
2. WKT 被生成 → 期望：vendor 下 `google/protobuf/` 永不进文件宇宙 → Task 6 e2e decoy `timestamp.proto` 缺席断言 + Task 3 单测。
3. `include_deps` 漏写 include/exclude 静默全量产码 → 期望：gen 立即报配置错误 → Task 2 单测。
4. `include_deps` 漏配 omitempty → 期望：`saveConfig` 重写后既有 protobuf.yaml 零 diff → Task 1 round-trip 测试。
5. vendor 未同步（目录空）时静默无产物 → 期望：报错提示先跑 `protobuild vendor` → Task 4 单测。

---

### Task 1: config 字段 `IncludeDeps` + 导出 `MatchPattern`

**Files:**
- Modify: `internal/config/config.go`（Plugin struct，`ExcludeOpts` 字段附近）
- Modify: `internal/config/plugin_filter.go`
- Create: `internal/config/config_test.go`

**Interfaces:**
- Consumes: 无
- Produces: `Plugin.IncludeDeps bool`（yaml `include_deps,omitempty`）；`config.MatchPattern(file, pattern string) bool`（`matchPattern` 的导出包装）

- [ ] **Step 1: 写失败测试** `internal/config/config_test.go`：

```go
func TestLoadIncludeDeps(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "protobuf.yaml")
	os.WriteFile(path, []byte("plugins:\n  - name: es\n    include_deps: true\n    include: [proto-vendor/errorpb]\n"), 0o644)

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
	os.WriteFile(path, []byte("plugins:\n  - name: go\n"), 0o644)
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
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/config/ -v`
Expected: FAIL（`cfg.Plugins[0].IncludeDeps` undefined / `MatchPattern` undefined）

- [ ] **Step 3: 实现**：`config.go` 的 `Plugin` 中 `ExcludeOpts` 之后加 `IncludeDeps bool`（yaml/json 均 `include_deps,omitempty`，注释一行：include_deps 开启后插件可对 vendor 内 deps proto 产码）；`plugin_filter.go` 加导出包装 `func MatchPattern(file, pattern string) bool { return matchPattern(file, pattern) }`。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/config/ -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/config/config.go internal/config/plugin_filter.go internal/config/config_test.go
git commit -m "feat(config): 插件配置新增 include_deps 字段与导出 MatchPattern"
```

### Task 2: 校验 `enabledDepsPlugins` + `nestedDepsPluginsErr`

**Files:**
- Create: `cmd/protobuild/deps_codegen.go`
- Create: `cmd/protobuild/deps_codegen_test.go`

**Interfaces:**
- Consumes: `plugin.HasFileFilter()`（internal/config）、包级常量 `protoPluginCfg`（cmd.go:34）、`parsePluginConfig`（util.go:127）、`pathutil.IsExist/IsNotExist`
- Produces:
  - `enabledDepsPlugins(plugins []*plugin) ([]*plugin, error)` — 返回 `IncludeDeps` 为 true 的插件；任一开启者无过滤字段时报错
  - `nestedDepsPluginsErr(roots []string) error` — 独立遍历 roots，任何 `protobuf.plugin.yaml` 的 plugins 段声明 `include_deps` 即报错（不能复用 pluginMap：`mergePluginConfig` 深拷贝且嵌套 plugins 整体替换，来源信息已丢失）

- [ ] **Step 1: 写失败测试** `deps_codegen_test.go`（package protobuild）：

```go
func TestEnabledDepsPlugins(t *testing.T) {
	plain := &plugin{Name: "go", IncludeDeps: true}                       // 无过滤 → 报错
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
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./cmd/protobuild/ -run 'TestEnabledDepsPlugins|TestNestedDepsPluginsErr' -v`
Expected: FAIL（函数未定义）

- [ ] **Step 3: 实现**：`deps_codegen.go`，两个函数签名如 Interfaces；错误文案分别点明「include_deps 需搭配 include/exclude（相对仓库根，vendor 路径亦可）」和「`<文件路径>: 插件 <name> 的 include_deps 仅支持在顶层 protobuf.yaml 声明」；遍历对不存在 root 跳过（沿 `CollectPluginConfigs` 的 `pathutil.IsNotExist` 先判）。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./cmd/protobuild/ -run 'TestEnabledDepsPlugins|TestNestedDepsPluginsErr' -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add cmd/protobuild/deps_codegen.go cmd/protobuild/deps_codegen_test.go
git commit -m "feat(gen): include_deps 校验——顶层声明、必带过滤字段、嵌套拒绝"
```

### Task 3: vendor 收集 `collectDepsProtoFiles` / `vendorRelPath` / `stripVendorDirs`

**Files:**
- Modify: `cmd/protobuild/deps_codegen.go`
- Modify: `cmd/protobuild/deps_codegen_test.go`

**Interfaces:**
- Consumes: `config.MatchPattern`（Task 1）、包级 `pwd`（cmd.go:35）
- Produces:
  - `collectDepsProtoFiles(vendor string, excludes []string) []string` — vendor 树内 .proto，repo-root 相对、`slices.Sort` 升序；硬排除 `google/protobuf`（pattern = `filepath.Join(vendorRel, "google", "protobuf")`，经 `vendorRelPath` 归一）；逐文件匹配全局 excludes；vendor 不存在 → nil
  - `vendorRelPath(vendor string) string` — vendor 为绝对路径时返回相对 `pwd` 的路径，否则原样（`filepath.Rel` 失败时返回原值）
  - `stripVendorDirs(pluginMap map[string]*Config, vendorRel string)` — 删除键被 `MatchPattern(dir, vendorRel)` 命中的目录（vendor 落在 root 之下时防 plain 插件经 root walk 看到 vendor 文件）

- [ ] **Step 1: 写失败测试**（追加到 `deps_codegen_test.go`；chdir 沿 e2e 先例，`t.Cleanup` 还原）：

```go
func TestCollectDepsProtoFiles(t *testing.T) {
	root := t.TempDir()
	write := func(rel string) { os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755); os.WriteFile(filepath.Join(root, rel), []byte("syntax"), 0o644) }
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
	if got := vendorRelPath("proto-vendor"); got != "proto-vendor" {
		t.Fatalf("relative vendor unchanged, got %q", got)
	}
	abs := filepath.Join(pwd, "proto-vendor")
	if got := vendorRelPath(abs); got != "proto-vendor" {
		t.Fatalf("abs vendor → rel, got %q", got)
	}

	m := map[string]*Config{
		"proto/v1":              {},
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
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./cmd/protobuild/ -run 'TestCollectDepsProtoFiles|TestVendorRelPathAndStrip' -v`
Expected: FAIL（函数未定义）

- [ ] **Step 3: 实现**：`filepath.WalkDir(vendor, …)` 收集 `.proto` 后缀文件（跳目录、walk 错误吞掉返回 nil 沿 `GetProtoFiles` 风格）；repo-root 相对化：vendor 相对 → `filepath.Join(vendor, rel)`，绝对 → `filepath.Join(vendorRelPath(vendor), rel)`；WKT 与 excludes 均用 `config.MatchPattern` 判定后 `continue`；末尾 `slices.Sort`。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./cmd/protobuild/ -run 'TestCollectDepsProtoFiles|TestVendorRelPathAndStrip' -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add cmd/protobuild/deps_codegen.go cmd/protobuild/deps_codegen_test.go
git commit -m "feat(gen): vendor 文件收集——WKT 硬排除、全局 excludes、repo-root 相对路径"
```

### Task 4: 执行 `runDepsGen` + 命令串测试

**Files:**
- Modify: `cmd/protobuild/deps_codegen.go`
- Modify: `cmd/protobuild/deps_codegen_test.go`

**Interfaces:**
- Consumes: `groupByFileFilter`（protoc_builder.go:90）、`ProtocBuilder.BuildCommand`（protoc_builder.go:35）
- Produces: `runDepsGen(builder *ProtocBuilder, base *Config, enabled []*plugin, depFiles []string) error`

- [ ] **Step 1: 写失败测试**（追加）：

```go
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
	c, _ := newTestCommand(t, []*plugin{{Name: "es", Out: "out", SkipBase: true, Opt: pluginOpts{"target=ts"}, IncludeDeps: true, Include: []string{"vendor/err/code.proto"}}},
		[]string{"vendor/err/code.proto"})
	mains, _ := c.build()
	if len(mains) != 1 {
		t.Fatalf("mains=%v", mains)
	}
	assertEq(t, "deps main", mains[0], "protoc -I .proto -I . --es_out=out --es_opt=target=ts 'vendor/err/code.proto'")
}
```

（`newTestCommand`/`assertEq` 复用 `protoc_builder_test.go` 同包 helper；命令串断言验证三点：文件显式加引号、repo-root 拼写原样、`-I` 次序 includes→vendor→pwd 不变。）

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./cmd/protobuild/ -run 'TestRunDepsGenFailFast|TestBuild_DepsFilesExplicitList' -v`
Expected: FAIL

- [ ] **Step 3: 实现** `runDepsGen`：

```go
func runDepsGen(builder *ProtocBuilder, base *Config, enabled []*plugin, depFiles []string) error {
	if len(depFiles) == 0 {
		return fmt.Errorf("include_deps 已开启但 vendor(%s) 下无可产码 proto 文件：请先运行 protobuild vendor；google/protobuf WKT 不参与产码", base.Vendor)
	}
	if len(groupByFileFilter(enabled, depFiles)) == 0 {
		return fmt.Errorf("include_deps 插件的 include/exclude 未命中任何 vendor 文件：vendor 文件按仓库根相对路径匹配（如 %s/<dep>/x.proto），请检查 include 模式", base.Vendor)
	}
	cfg := &Config{BasePlugin: base.BasePlugin, Plugins: enabled}
	return builder.BuildCommand(cfg, base.Vendor, depFiles).Execute()
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./cmd/protobuild/ -run 'TestRunDepsGenFailFast|TestBuild_DepsFilesExplicitList' -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add cmd/protobuild/deps_codegen.go cmd/protobuild/deps_codegen_test.go
git commit -m "feat(gen): runDepsGen 合成调用——聚合零匹配 fail-fast、显式文件列表"
```

### Task 5: gen handler 集成

**Files:**
- Modify: `cmd/protobuild/commands.go:36-46`（`newGenCommand` Handler，root 目录 for 循环之后）

**Interfaces:**
- Consumes: Task 2/3/4 全部函数、包级 `globalCfg`
- Produces: gen 命令完整行为

- [ ] **Step 1: 在 Handler 的 root 循环之后、`return nil` 之前插入**（次序语义：嵌套守卫必须先于 `len(enabled)` 判断——嵌套声明而顶层未开时同样要报错，不可静默）：

```go
// deps 产码阶段（include_deps）：默认关闭，零开启时行为与既有完全一致。
if err := nestedDepsPluginsErr(globalCfg.Root); err != nil {
    return err
}
enabled, err := enabledDepsPlugins(globalCfg.Plugins)
if err != nil {
    return err
}
if len(enabled) == 0 {
    return nil
}
stripVendorDirs(pluginMap, vendorRelPath(globalCfg.Vendor))
depFiles := collectDepsProtoFiles(globalCfg.Vendor, globalCfg.Excludes)
return runDepsGen(builder, globalCfg, enabled, depFiles)
```

（注意 Handler 现有 `for protoPath, cfg := range pluginMap` 循环里变量名 `cfg`；`err` 需用 `=` 还是 `:=` 按上下文编译为准。）

- [ ] **Step 2: 编译 + 全包测试**

Run: `go build ./... && go test ./cmd/protobuild/ -v`
Expected: 编译通过；既有全部测试 PASS（`TestBuild_LegacyGlobUnchanged` 等锁定零变化）

- [ ] **Step 3: 提交**

```bash
git add cmd/protobuild/commands.go
git commit -m "feat(gen): gen 接入 include_deps 产码阶段（root 之后、默认关闭）"
```

### Task 6: 沙盒 e2e（真实 protoc）

**Files:**
- Modify: `cmd/protobuild/gen_e2e_test.go`（追加一个测试函数）

**Interfaces:**
- Consumes: Task 2–5 全部函数；`gen_e2e_test.go` 现有模式（protoc 缺席 skip、chdir + Cleanup、tmp 目录布局）
- Produces: 端到端行为证明

- [ ] **Step 1: 追加 `TestGenE2E_DepsCodegen`**（protoc 缺席则 skip，沿现有测试头两行）：

布局（t.TempDir 作 repo root，chdir 进去）：
- `proto/v1/frame.proto`：`import "err/code.proto";`，message Frame 引用 `err.Code`
- `proto/v1/extra.proto`：独立 message
- `vendor/err/code.proto`：package err，enum Code
- `vendor/google/protobuf/timestamp.proto`：WKT decoy

配置与执行：
```go
cfg := &Config{Plugins: []*plugin{
    {Name: "python", Out: outAll}, // plain：绝不能看到 vendor 文件
    {Name: "cpp", Out: outSel, IncludeDeps: true,
     Include: []string{"proto/v1/frame.proto", "vendor/err/code.proto"}},
}}
builder := NewProtocBuilder(nil, vendorDir, ".")
// root 阶段（沿现有 e2e 形态）
builder.BuildCommand(cfg, "proto/v1", []string{"proto/v1/frame.proto", "proto/v1/extra.proto"}).Execute()
// deps 阶段（沿 Task 5 handler 次序）
enabled, err := enabledDepsPlugins(cfg.Plugins) // err 必须 nil
depFiles := collectDepsProtoFiles(vendorDir, nil)
runDepsGen(builder, cfg, enabled, depFiles) // err 必须 nil
```

断言（baseNames 收集器沿现有测试闭包形态）：
- `outAll`：有 `extra_pb2.py`、`frame_pb2.py`；**无任何 `err/` 产物**（Review Focus #1）
- `outSel`：有 `err/code.pb.h`（**无 `vendor/` 前缀**——canonical 对齐 buf module 的核心证明）与 `proto/v1/frame.pb.h`（root 文件同插件照常生效）；**无 `google/` 产物**（Review Focus #2）；无 `extra` 产物
- `enabledDepsPlugins(cfg.Plugins)` 返回长度 1

- [ ] **Step 2: 跑测试**

Run: `go test ./cmd/protobuild/ -run TestGenE2E_DepsCodegen -v`
Expected: PASS（protoc 已装）；SKIP（未装）

- [ ] **Step 3: 提交**

```bash
git add cmd/protobuild/gen_e2e_test.go
git commit -m "test(gen): include_deps 端到端——plain 不可见、WKT 排除、canonical 对齐"
```

### Task 7: skill 文档同步

**Files:**
- Modify: `skills/protobuild/references/config.md`（per-file include/exclude 小节之后）
- Modify: `skills/protobuild/references/troubleshooting.md`

**Interfaces:**
- Consumes: spec §6 配置示例、§设计 3 fail-fast 语义
- Produces: 对外文档（skill 是唯一真源）

- [ ] **Step 1: config.md** 新增小节 `### include_deps（deps 产码）`：spec §6 的 yaml 示例 + 语义要点（默认关闭；开启插件才可见 vendor 文件；WKT 硬排除；include 匹配 vendor 用仓库根相对路径如 `proto-vendor/<dep>/x.proto`；两条 fail-fast；产物路径经 protoc `-I` 前缀剥离与 buf module 语义一致）+ 版本警示（v0.6.0 起；旧版会静默丢 `include_deps` 只出 root 产物，需钉版本）。

- [ ] **Step 2: troubleshooting.md** 新增条目：「升级前用新配置跑旧版 protobuild → deps 产物缺失/对 errorpb 的 import 编译不过」：症状、原因（旧版非 strict yaml 静默丢字段）、处理（钉 ≥v0.6.0）。

- [ ] **Step 3: 回归守卫 + 全包测试**

Run: `go test ./cmd/protobuild/ -run TestCommandsDocumentedInSkillRefs -v && go test ./...`
Expected: PASS（命令表未动；全仓无回归）

- [ ] **Step 4: 提交**

```bash
git add skills/protobuild/references/config.md skills/protobuild/references/troubleshooting.md
git commit -m "docs(skill): include_deps 语义与旧版静默丢字段排障条目"
```

### Task 8: 全量门禁 + 版本 bump + ws-gateway 验收 + 交付

**Files:**
- Modify: `.version/VERSION`（`v0.5.0` → `v0.6.0`）
- 外部验证：`/Users/barry/git/ws-gateway`（只临时改 `protobuf.yaml`，验证后还原）

**Interfaces:**
- Consumes: 前序全部任务；ws-gateway 现有 buf 产物（git HEAD 中 `sdk/ts/gen/` 三个文件）作 byte-identical 基线
- Produces: 可发布分支 + tag

- [ ] **Step 1: 本仓门禁**

Run: `task all`
Expected: vet(gofumpt) → lint(golangci-lint) → test → build 全绿

- [ ] **Step 2: bump 版本并提交**

`.version/VERSION` 写入 `v0.6.0`（版本号来自 go:embed，非 git tag——AGENTS.md 坑 1）。

```bash
git add .version/VERSION
git commit -m "chore(release): bump version to v0.6.0"
```

- [ ] **Step 3: 构建验收用二进制**

Run: `go build -o /tmp/protobuild-v06 .`
Expected: 成功

- [ ] **Step 4: ws-gateway 实仓验收**（先 `git -C /Users/barry/git/ws-gateway status` 确认干净；不干净则停下询问）：

1. 在 `protobuf.yaml` 的 `plugins:` 追加第二 es 条目（spec §6 原文：`name: es`、`path: sdk/ts/node_modules/.bin/protoc-gen-es`、`out: sdk/ts/gen`、`opt: [target=ts]`、`skip_base: true`、`include_deps: true`、`include: [proto/wsgateway/v1/frame.proto, proto-vendor/errorpb/code.proto, proto-vendor/errorpb/errors.proto]`）
2. `cd /Users/barry/git/ws-gateway && /tmp/protobuild-v06 gen`
3. 逐文件 byte-compare：`cmp sdk/ts/gen/wsgateway/v1/frame_pb.ts <(git show HEAD:sdk/ts/gen/wsgateway/v1/frame_pb.ts)`，同法 `errorpb/code_pb.ts`、`errorpb/errors_pb.ts`；`git status` 应干净
4. **任何差异 → 停止，逐条解释差异并回报用户审查，不得擅自继续**；byte-identical → 还原 `protobuf.yaml`（`git -C /Users/barry/git/ws-gateway checkout -- protobuf.yaml`），`git status` 复查干净

- [ ] **Step 5: 推送 + 打 tag**（工作指令已授权；tag 触发 goreleaser，VERSION 已先 bump——AGENTS.md 坑 1 流程）

```bash
git push -u origin kooksee/deps-codegen
git tag v0.6.0
git push origin v0.6.0
```

- [ ] **Step 6: 交付说明**（回报用户）：配置形态示例 = spec §6；语义决策记录 = spec「方案取舍」+「设计」节（含 builder check 三项裁量：repo-root 拼写实证、聚合零匹配、嵌套拒绝）；附 ws-gateway 验收结果与后续动作指引（维护者删 `sdk/ts/buf.gen.yaml` + gen.sh buf 步骤即归一单链）。
