# gen 支持 deps 产码（include_deps）设计

日期：2026-12-13 · 状态：已批准（方案 A）

## 意图与动机

ws-gateway 的 TS 生成链是双工具链：`protobuild gen` 的文件宇宙只来自 root 目录
（`commands.go` `NewProtoWalker(globalCfg.Root)`），deps（vendor 内 proto）只进
`-I` 从不作为 protoc 输入——插件不能为 deps 产码。因此 frame.proto（root）由
protobuild 生成，而它 import 的 errorpb（funk/v2 vendor 进 proto-vendor/）只能
由链内 `buf generate --template sdk/ts/buf.gen.yaml` 补，否则 frame_pb.ts 对
code_pb/errors_pb 的 import 编译不过。目标：gen 支持为 vendor 内 deps 产码，
默认关闭、按需开启，消费方可删 buf 步骤归一 protobuild 单链。

## 目标 / 非目标 / 反目标

- 目标：插件条目支持 `include_deps` 开关；开启后 vendor 树 proto 文件作为
  files 一等成员参与 `groupByFileFilter` 分组拆 protoc 调用；ws-gateway 用
  单条 es 条目（out=sdk/ts/gen）同时覆盖 frame.proto + errorpb vendor 路径。
- 非目标：不改 verify/checksum/lint/breaking 的 root 语义（checksum 对
  plugins 段本就 `hash:"-"`，新字段不入 checksum）；不改 vendor/manifest/
  buf.yaml 同步逻辑；不改 root 文件的既有生成路径。
- 反目标：全局默认开启（WKT 会被所有项目生成）；plain 插件隐式看到 deps 文件
  （消费方会给 deps 产 Go 码，与上游 module 类型重复定义）；生成后删产物。

## 约束（硬约束 → 设计回应）

1. 默认行为零变化：无任何 `include_deps` 时文件宇宙、命令串与 v0.5.0 逐字节
   一致（vendor 收集代码路径整体跳过）。
2. 未开启插件不可见 deps：合成调用只携带开启插件；plain 插件（无过滤）不在
   合成 Config 里，天然不可见。
3. WKT 永不产码：`google/protobuf/` 路径前缀硬排除（ws-gateway 实测 WKT 确实
   被 vendor 进 `proto-vendor/google/protobuf/`），配置不可覆盖。
4. 分组语义兼容：vendor 文件与 root 文件走同一 `groupByFileFilter`；多开启
   插件命中同一文件时合入同一次 protoc 调用（与 root 语义一致）。
5. 向后兼容：既有配置零改动行为不变；改动限定 gen handler + config 类型。
6. 旧版失败模式：yaml 非 strict 解码，旧版必然静默丢 `include_deps` → frame
   产、errorpb 不产（静默残缺）。无法从新版本侧修复旧二进制，缓解 = 版本钉定
   说明（沿 v0.5.0 gen.sh 头注先例）+ gen drift check 兜底 + troubleshooting
   条目；新版自身 fail-fast 见设计 3。

## 方案取舍

- **A（采纳）— 插件级 `include_deps: true` + include/exclude 模式覆盖 vendor
  路径**：include/exclude 本就 repo-root 相对，`proto-vendor/...` 直接命中，
  零新增匹配语义；单条目自足（out + 文件范围一处说清）。默认关闭即零变化。
- B — deps 条目级 `generate: true` 门闸：dep 粒度防宽 include 模式圈进无关
  vendor 文件。但产码是消费方关注点，放进 dep 定义语义别扭；file 级 include
  场景下完全冗余；双字段耦合徒增心智。弃。
- C — 纯隐式（无新字段，include 命中 vendor 路径即自动开启）：加一个 vendor
  路径 include 就悄悄改变 gen 行为——正是要防的隐式开关，也无法区分「本意」
  与「路径写错」。弃。

## 设计（已决定部分）

1. `config.Plugin` 增 `IncludeDeps bool`（yaml `include_deps`，omitempty）。
2. gen handler 流程（root 目录循环之后追加，保持 root 先、deps 后的次序）：
   - 任一插件 `IncludeDeps` 才收集：遍历 vendor 树（`globalCfg.Vendor`，默认
     `.proto` 同样适用）取 .proto，路径以仓库根为基准（如
     `proto-vendor/errorpb/code.proto`）；硬排除 `google/protobuf` 前缀
     （边界感知，同 `matchPattern`）；全局/根 excludes 一并生效（与 root
     walk 一致）。
   - 构造合成 `Config`：继承 base/includes 等，`Plugins` = 仅开启者 →
     现有 `BuildCommand` + `groupByFileFilter` + `renderGroup` 出合成调用
     （开启插件必有过滤字段，见 3，恒走显式文件列表路径）。
   - includes 与 root 调用一致（root includes + vendor + pwd）：frame.proto
     对 `google/protobuf/struct.proto` 的 import 仍靠 `-I proto-vendor` 解析。
   - **文件拼写与产物路径对齐（builder check 关键项，e2e 阶段实证修正）**：
     vendor 文件在 protoc 命令串中以 **vendor 相对拼写**传入（剥 vendor 目录
     前缀，如 `err/code.proto`；include/exclude 匹配仍用 repo-root 相对）。
     机制：protoc 对相对参数按 `-I` 子路径做字符串前缀匹配——**绝对 `-I` 永远
     匹配不上相对参数**，canonical 全靠 `-I .` 映射兜底（= 参数原样）。因此
     vendor 相对拼写是相对/绝对 vendor 下的唯一普适形式（实证：绝对
     `-I /tmp/pbq1/proto-vendor` + 参数 `err/code.proto` → canonical
     `err/code.proto`；repo-root 拼写仅当 vendor 为相对路径时经 vendor 的
     `-I` 前缀剥离碰巧正确）。canonical = vendor 相对路径 = buf module root
     语义，产物落 `<out>/errorpb/code_pb.ts`，frame_pb.ts 的
     `../../errorpb/errors_pb` import 恰好对齐。root 文件路径（legacy glob +
     repo-root 显式列表）零改动。
3. fail-fast 校验（gen 时执行，宁可报错不可静默）：
   - `include_deps: true` 但插件无 include/exclude → 配置错误（防 plain +
     include_deps 给全量 deps 产码的灾难；「全量 deps」应显式写
     `include: [<vendor>]`）。
   - 有 `include_deps` 但开启插件对 vendor **聚合**零匹配才报错（按插件逐个
     校验会误伤「一个插件只管 root 文件、另一个管 vendor」的合法组合），
     文案区分两种提示：vendor 目录不存在/为空/全为 WKT（提示先跑
     `protobuild vendor`）vs 模式未命中。此时 protoc 必然也会因 import
     缺失而失败，但明确报错优于含糊报错。
   - 嵌套 `protobuf.plugin.yaml` 中声明 `include_deps` → 报错不支持：vendor
     文件宇宙是仓库全局，目录级插件配置（对 plugins 整体替换）与之语义
     不符，静默忽略又违背本节取向；顶层 protobuf.yaml 是唯一声明处。
4. 防泄漏护栏：vendor 目录若落在某 root 之下（非默认布局），开启 include_deps
   时 root walk 跳过 vendor 子树（vendor 文件只从合成路径出）；关闭时行为
   与今天完全一致（含该边界的现状）。root 文件宇宙与 vendor 宇宙不重叠。
5. 多开启插件语义：全部进入同一合成 Config，`groupByFileFilter` 按「命中
   插件集签名」分组——两个开启插件命中同一 vendor 文件则同一次调用；同名
   过滤条目按条目身份各归各组（既有语义复用）。retag 作为开启插件时沿用
   现有「main 全跑完再跑 retag」次序。
6. ws-gateway 验收形态（消费方视角）：

   ```yaml
   - name: es
     path: sdk/ts/node_modules/.bin/protoc-gen-es
     out: sdk/ts/gen
     opt: [target=ts]
     skip_base: true
     include_deps: true
     include:
       - proto/wsgateway/v1/frame.proto
       - proto-vendor/errorpb/code.proto
       - proto-vendor/errorpb/errors.proto
   ```

   注意 errorpb 有三个 proto（code/errors/options），buf 现状只生成
   code+errors——include 照抄即可，不生成 options 与 buf 产物对齐。
7. 验收：ws-gateway 实仓（`/Users/barry/git/ws-gateway`，buf.gen.yaml /
   buf.yaml modules / proto-vendor 布局 / protoc-gen-es v2.17.0 均已核实）
   临时加条目跑 gen，`sdk/ts/gen` 三个产物（frame_pb.ts / code_pb.ts /
   errors_pb.ts）与 buf generate 产物 byte-identical（或差异逐条可解释并经
   审查），验证后还原现场；正式切换（删 sdk/ts/buf.gen.yaml + gen.sh buf
   步骤）由仓库维护者完成。byte-identical 的先例支撑：v0.5.0 options.proto
   即 protobuild ↔ buf 双工具产物逐字节一致（同一 protoc-gen-es、同一
   canonical name 下 buf 编译器与 protoc 产出无差异）。
8. 文档同步：`skills/protobuild/references/config.md` per-file 段增
   include_deps 语义（含 WKT 硬排除、fail-fast 两条、旧版钉版本警示）；
   `troubleshooting.md` 补「旧版静默丢 include_deps → 产物残缺」条目。
   命令表未变，commands.md 不涉及。
9. 测试：单测（校验两条、WKT 排除边界、合成分组、默认关闭零变化——现有
   protoc_builder 测试继续锁定 legacy 串）；沙盒 e2e（真实 protoc，缺席
   跳过，沿 gen_e2e_test.go 模式：vendor 文件只被开启插件生成、plain 插件
   不受影响、WKT 跳过）；ws-gateway 实仓回归（同 7）。
10. 版本：`.version/VERSION` minor bump（新功能），发版沿既有流程。

## 留给实现者的

- vendor 树遍历的具体实现（与 root 的去重护栏细节、WKT 前缀匹配复用方式）；
  合成调用的 `protoPath` 形参取值（分组路径不使用，取 vendor 目录即可）；
  报错文案；测试文件放置（cmd/protobuild 包内）；e2e 用的 mock 插件选型
  （沿 python/cpp 先例或更轻方案）。
