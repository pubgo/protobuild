# per-file 插件 include/exclude 实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 插件条目支持 `include`/`exclude` 文件过滤（方案 A：按插件文件集分组拆 protoc 调用），使单个 proto 文件可独立声明插件产物。

**Architecture:** `config.Plugin` 增两个过滤字段 + 边界感知路径匹配；`ProtocCommand.build()` 重构为「无过滤走原 glob 单命令（逐字节不变）、有过滤按插件适用文件集分组产多条命令」，`Execute()` 先跑全部 main 再跑全部 retag。

**Tech Stack:** Go 1.x（本仓库无 vendor/ 目录，勿加 `-mod vendor`）；测试用标准库 + 现有 test 约定（`package protobuild` 包内测试）；e2e 用真实 protoc（缺失则跳过）。

**Spec:** `docs/superpowers/specs/2026-12-12-per-file-plugins-design.md`

## Global Constraints

- 既有目录级行为零回归：目录内**无任何**带过滤字段的插件时，命令形态与今天逐字节一致（含空插件列表时仍跑裸 protoc）。
- include/exclude 挂在每个插件条目上，随「子树 `protobuf.plugin.yaml` 的 plugins 整体替换」走，**不跨层合并**；`mergePluginConfig` 逻辑不改。
- YAML 键：插件条目用单数 `include` / `exclude`（顶层 Config 已有 `includes`/`excludes`，勿混淆）。
- 匹配规则：模式相对仓库根，精确文件或目录前缀，边界感知（`proto/v1` 不匹配 `proto/v1x/a.proto`），双方 `filepath.Clean`。
- 命令经 `/bin/sh -c` 执行，文件列表以空格裸拼接（与现有 glob 行为一致，不支持含空格路径——现状亦不支持）。
- 构建/测试命令不加 `-mod vendor`；单测不得硬依赖 protoc（e2e 用 `exec.LookPath("protoc")` 缺失即 `t.Skip`）。
- 提交信息风格仿近期历史：`feat(plugins): …` 中文描述，末尾加 `Co-Authored-By: Claude Code <noreply@anthropic.com>`。

## Review Focus

1. 前缀边界误匹配：include `proto/v1` 命中 `proto/v1x/a.proto`？期望不命中 → Task 1 边界测试。
2. 目录内文件未命中任何插件（无 plain 插件兜底）：该文件不得进任何 protoc 调用，也不得报错 → Task 2 测试 5。
3. include 与 `skip_run` 同条目：该条目从分组中消失，目录退回 legacy glob → Task 2 测试 6。
4. 子树 `protobuf.plugin.yaml` 替换带 include 的根条目：子树不得继承该过滤条目 → Task 2 合并测试。
5. YAML 往返：新字段 `omitempty`，未设置时 saveConfig 重编码不得改变现有文件形态；键名必须是 `include`/`exclude` → Task 1 往返测试。

---

### Task 1: config.Plugin 过滤字段与路径匹配

**Files:**
- Modify: `internal/config/config.go`（Plugin struct，`SkipRun` 字段之后）
- Create: `internal/config/plugin_filter.go`
- Test: `internal/config/plugin_filter_test.go`

**Interfaces:**
- Consumes: 无（纯新增）
- Produces: `Plugin.Include []string`、`Plugin.Exclude []string`（yaml `include`/`exclude`，`omitempty`）；`func (p *Plugin) HasFileFilter() bool`；`func (p *Plugin) MatchFile(file string) bool`（nil 接收者 false；无过滤 true；有 include 须命中其一且不被 exclude 命中；无 include 仅须不被 exclude 命中）

- [ ] **Step 1: 写失败测试** `internal/config/plugin_filter_test.go`（`package config`），用表驱动覆盖：
  - 精确文件命中：`MatchFile("proto/v1/a.proto")` with `Include: ["proto/v1/a.proto"]` → true
  - 子树前缀命中：`Include: ["proto/v1"]` 匹配 `proto/v1/a.proto` → true
  - 边界不命中：`Include: ["proto/v1"]` 匹配 `proto/v1x/a.proto` → false
  - exclude 优先：`Include: ["proto/v1"]` + `Exclude: ["proto/v1/b.proto"]` 时 `proto/v1/b.proto` → false，`proto/v1/a.proto` → true
  - 无过滤 → 任意文件 true；`./proto/v1/a.proto` 与 `proto/v1/a.proto` 视为同一路径（Clean 生效）
  - YAML 往返：`yaml.Marshal` 含 `Include: ["x.proto"]` 的 Plugin 产出键名 `include:`（非 `includes:`）；unset 字段 Marshal 后不含键（omitempty）；marshal→unmarshal 等值

- [ ] **Step 2: 确认失败** — Run: `go test ./internal/config/ -v`；Expected: 编译失败（`MatchFile`/`HasFileFilter`/字段未定义）

- [ ] **Step 3: 实现** — config.go Plugin struct 增两字段；plugin_filter.go 按Interfaces 语义实现，内部 `matchPattern(file, pattern) bool`：双方 `filepath.Clean` 后 `file == pattern || strings.HasPrefix(file, pattern+string(filepath.Separator))`

- [ ] **Step 4: 确认通过** — Run: `go test ./internal/config/ -v`；Expected: PASS

- [ ] **Step 5: Commit** — `git add internal/config/config.go internal/config/plugin_filter.go internal/config/plugin_filter_test.go`；`git commit -m "feat(plugins): 插件条目新增 include/exclude per-file 过滤字段与路径匹配"`（带 Co-Authored-By 行）

---

### Task 2: builder 分组拆调用 + gen 接线 + 合并语义锁定

**Files:**
- Modify: `cmd/protobuild/protoc_builder.go`（`ProtocCommand` 增 `files []string` 字段；重写 `build()`/`Execute()`；新增 `groupByFileFilter`/`renderGroup`；`BuildCommand` 改签名）
- Modify: `cmd/protobuild/commands.go:36-45`（gen 循环传 files）
- Test: `cmd/protobuild/protoc_builder_test.go`（新建，`package protobuild` 包内）

**Interfaces:**
- Consumes: Task 1 的 `HasFileFilter`/`MatchFile`；现有 `buildPluginArgs`（不动）、`reTagPluginName = "retag"`（cmd.go:40）
- Produces: `func (b *ProtocBuilder) BuildCommand(cfg *Config, protoPath string, files []string) *ProtocCommand`；`func (c *ProtocCommand) build() (mains, retags []string)`；`func groupByFileFilter(plugins []*plugin, files []string) []*pluginGroup`（`pluginGroup{plugins []*plugin; files []string}`，组序 = files 首见序）；`func (c *ProtocCommand) Execute() error`（顺序执行 mains 后执行 retags）

- [ ] **Step 1: 写失败测试** `cmd/protobuild/protoc_builder_test.go`。辅助构造（绕开 PATH 依赖：不设 `Path`；`Out` 用 `t.TempDir()` 下相对命名——`buildPluginArgs` 会 mkdir out）：

```go
// 返回 out 路径供断言拼期望串；includes 留空 → 命令前缀固定为 `protoc -I .proto -I .`
func newTestCommand(t *testing.T, plugins []*plugin, files []string) (*ProtocCommand, string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out")
	return &ProtocCommand{cfg: &Config{Plugins: plugins}, protoPath: "proto/v1",
		files: files, vendor: ".proto", pwd: "."}, out
}
```

  测试用例（断言 `build()` 返回的完整命令串，includes 固定为 `lo.Uniq` 后的 `-I .proto -I .`）：
  1. `TestBuild_LegacyGlobUnchanged`：plain `go` 条目 → mains 恰 1 条 = `protoc -I .proto -I . --go_out=<out> proto/v1/*.proto`（glob 保留、retags 空）
  2. `TestBuild_IncludeSplitsInvocation`：`go` + `es{Include: [proto/v1/options.proto]}`，files `[frame.proto, options.proto]` → mains 2 条：`… --go_out=<out> proto/v1/frame.proto`；`… --go_out=<out> --es_out=<out2> proto/v1/options.proto`
  3. `TestBuild_ExcludeFiltersFile`：`go` + `es{Exclude: [proto/v1/testdata.proto]}`，files `[a.proto, testdata.proto]` → mains 2 条：a.proto 组含 `--es_out`，testdata.proto 组不含
  4. `TestBuild_RetagRunsAfterMains`：`go` + `retag` + `es{Include: …}`，files `[frame.proto, options.proto]` → mains 2 条（retag 不在任何 main 里）、retags 1 条 = `… --retag_out=<out> proto/v1/frame.proto`（仅 plain 组）
  5. `TestBuild_UnmatchedFileDropped`：仅 `es{Include: [proto/v1/options.proto]}`，files `[frame.proto, options.proto]` → mains 恰 1 条且只含 `proto/v1/options.proto`
  6. `TestBuild_SkipRunFilteredEntryFallsBackToGlob`：`go` + `es{Include: …, SkipRun: true}` → mains 恰 1 条 glob 形态（skip_run 条目使目录无过滤条目）
  7. `TestMergePluginConfig_FilterEntryReplacedWholesale`：base Plugins=`[go, es{Include}]`，child Plugins=`[gateway]` → merged Plugins 仅 `gateway`（不跨层合并）；child 为 nil → merged 保留 `es{Include}`（过滤字段随条目透传）

- [ ] **Step 2: 确认失败** — Run: `go test ./cmd/protobuild/ -run 'TestBuild_|TestMergePluginConfig' -v`；Expected: 编译失败（`files` 字段/新签名未定义）

- [ ] **Step 3: 实现** protoc_builder.go：
  - `BuildCommand` 加第三参 `files []string` 存入 `ProtocCommand.files`
  - 新增 `pluginGroup` 与 `groupByFileFilter`（组键 = 命中的过滤插件 Name 用 `\x00` join；组插件 = plain 顺接 matched；组序 = files 首见序——调用方保证 files 已排序）
  - `build()` 改签名返回 `([]string, []string)`：`runPlugins` = 过滤掉 `SkipRun` 的条目；若 `runPlugins` 无一带过滤 → `renderGroup(base, runPlugins, filepath.Join(c.protoPath, "*.proto"))` 且 main 无条件入 mains（保留今天空插件仍跑裸 protoc 的行为）；否则遍历 `groupByFileFilter` 各组，`renderGroup(base, g.plugins, strings.Join(g.files, " "))`，空串不追加
  - `renderGroup(base string, plugins []*plugin, protoFiles string) (main, retag string)`：复用现有 `buildPluginArgs`，retag 名归 retagArgs，其余归 pluginArgs；`main = base + pluginArgs + " " + protoFiles`；retagArgs 非空才产 retag
  - `Execute()`：按序跑 mains（日志+`shutil.Shell(...).Run()`，错误 `protoc failed: %w`），再按序跑 retags（日志带 `Bool(reTagPluginName, true)`，错误 `retag failed: %w`）
  - commands.go gen 循环：`HasProtoFiles(protoPath)` 换成 `files := walker.GetProtoFiles(protoPath); if len(files) == 0 { continue }`，`BuildCommand(cfg, protoPath, files)`（门控语义不变：excluded 目录仍生成，与今天 glob 行为一致）

- [ ] **Step 4: 确认通过** — Run: `go test ./cmd/protobuild/ -v`；Expected: 新用例 PASS 且既有测试零失败

- [ ] **Step 5: Commit** — `git add cmd/protobuild/protoc_builder.go cmd/protobuild/commands.go cmd/protobuild/protoc_builder_test.go`；`git commit -m "feat(plugins): 按 include/exclude 分组拆分 protoc 调用，无过滤走原 glob 路径"`

---

### Task 3: 真实 protoc 沙盒端到端

**Files:**
- Test: `cmd/protobuild/gen_e2e_test.go`（新建）

**Interfaces:**
- Consumes: Task 2 的 `BuildCommand(cfg, protoPath, files)` + `Execute()`
- Produces: 无（纯验证）

- [ ] **Step 1: 写 e2e 测试** `TestGenE2E_PerFilePluginSelection`：`exec.LookPath("protoc")` 失败即 `t.Skip("protoc not installed")`（CI test job 未装 protoc）。手工 chdir（兼容旧 Go）：记录 `os.Getwd()` → `os.Chdir(root)` + `t.Cleanup` 还原。布局（`root = t.TempDir()`）：
  - `proto/v1/a.proto`、`proto/v1/b.proto`：最小 proto3（`syntax = "proto3"; package v1; message A { string x = 1; }`）
  - plugins：`{Name: "python", Out: <abs outAll>}` + `{Name: "python", Out: <abs outSel>, Include: []string{"proto/v1/a.proto"}}`（python 是 protoc 内置输出，无需外部插件）
  - files 按字典序 `[proto/v1/a.proto, proto/v1/b.proto]`；`BuildCommand(cfg, "proto/v1", files).Execute()`
  - 断言：`outAll` 含 `a_pb2.py` 与 `b_pb2.py`；`outSel` 含 `a_pb2.py` 且不含 `b_pb2.py`

- [ ] **Step 2: 确认通过** — Run: `go test ./cmd/protobuild/ -run TestGenE2E -v`；Expected: PASS 且**非 SKIP**（本机 protoc 33.4 已装；这是纯验证测试，实现在 Task 2 已就位，不适用红-绿循环）

- [ ] **Step 3: Commit** — `git add cmd/protobuild/gen_e2e_test.go`；`git commit -m "test(plugins): 真实 protoc 沙盒验证 per-file 生成"`

---

### Task 4: 文档同步 + 全量门禁

**Files:**
- Modify: `skills/protobuild/references/config.md`（plugins 段，~L47-61）
- Modify: `docs/EXAMPLES.md`（若有插件配置示例段；没有则跳过并在提交说明里注明）

**Interfaces:**
- Consumes: Task 1/2 落地的字段与行为
- Produces: 对外文档一致

- [ ] **Step 1: 更新 config.md**：常用字段行追加 `include`/`exclude`；补一个 per-file 示例（仿 ws-gateway 场景：`include: [proto/wsgateway/v1/options.proto]`）；补两句行为说明——「include/exclude 按『插件适用文件集』分组拆 protoc 调用；子树 protobuf.plugin.yaml 的 plugins 整体替换继承列表，过滤字段随条目走、不跨层合并」

- [ ] **Step 2: 检查 docs/EXAMPLES.md** 是否有插件示例，有则同样补一小段

- [ ] **Step 3: 全量门禁** — Run: `task all`；Expected: vet/lint/test/build 全绿（守卫测试 `TestCommandsDocumentedInSkillRefs` 不涉新字段，但全套必须跑）

- [ ] **Step 4: Commit** — `git add skills/protobuild/references/config.md docs/EXAMPLES.md`；`git commit -m "docs(plugins): 补充插件 per-file include/exclude 配置说明"`

---

### Task 5: ws-gateway 实仓回归验证（验收 2）

**Files:**
- 临时修改（验证后**必须还原**）：`/Users/barry/git/ws-gateway/protobuf.yaml`
- 产物核对：`examples/web/src/gen/**/options_pb.ts`

**Interfaces:**
- Consumes: Task 4 构建的二进制（`go build -o /tmp/protobuild-pfp .`）
- Produces: 验证结论（不做任何持久改动；正式切换由维护者完成）

- [ ] **Step 1: 前置检查** — `cd /Users/barry/git/ws-gateway && git status --porcelain` 非空则停止并报告；`protoc --version` 须为 `libprotoc 33.4`、`protoc-gen-go --version` 须为 `v1.36.12`、`protoc-gen-go-grpc --version` 须为 `1.6.2`（gen.sh 钉的版本；不符则报告并跳过实跑，沙盒 e2e 已覆盖机制）；`ls proto-vendor` 缺失则先跑 `/tmp/protobuild-pfp vendor`

- [ ] **Step 2: 临时加 es 条目** — 编辑根 `protobuf.yaml` 的 `plugins:` 追加：
  ```yaml
    - name: es
      path: sdk/ts/node_modules/.bin/protoc-gen-es
      out: examples/web/src/gen
      opt: [target=ts]
      skip_base: true
      include: [proto/wsgateway/v1/options.proto]
  ```
  先 `find examples/web/src/gen -name options_pb.ts` 记录现有产物路径与内容（`git diff` 基线）

- [ ] **Step 3: 实跑核对** — `PATH="$PWD/sdk/ts/node_modules/.bin:$PATH" /tmp/protobuild-pfp gen`；核对该路径 `options_pb.ts` 重新生成且 `git diff` 该文件为空或差异可解释（protoc 与 buf 通道产物应一致；若有差异截取给用户判断）；同时确认同目录 `frame`/testdata 未产生任何 TS 新产物；`git status --porcelain` 列出全部变化

- [ ] **Step 4: 还原现场** — `git restore protobuf.yaml` + `git restore` 所有生成产物路径（`examples/gen examples/web/src/gen pkg/gen`），复查 `git status --porcelain` 为空；向用户报告结论与差异

- [ ] **Step 5: 不提交** — 本任务零持久改动；ws-gateway 仓库的正式配置切换由维护者自行完成
