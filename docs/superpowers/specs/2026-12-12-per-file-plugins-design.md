# 插件配置 per-file include/exclude 设计

日期：2026-12-12 · 状态：已批准（方案 A）

## 意图与动机

`protobuf.plugin.yaml` 与根 `protobuf.yaml` 的 `plugins` 都是目录级生效，无法表达
「只对子树中某一个 proto 文件应用某插件」。真实场景：ws-gateway 需要只把
`proto/wsgateway/v1/options.proto` es 化到 `examples/web/src/gen`（frame/testdata
不属于 examples 消费面），目前被迫在 gen.sh 里并存手工 `buf generate --template`
（examples/web/buf.gen.yaml 头注、features.md §11、P7-T1 台账）。

## 目标 / 非目标 / 反目标

- 目标：插件条目支持 `include` / `exclude`（文件或子树前缀，相对仓库根），单个
  proto 文件可独立声明插件产物；ws-gateway 场景用它可直接生成 options_pb.ts。
- 非目标：不改 buf 边界（buf 只管 lsp/format/breaking）；不改子树
  `protobuf.plugin.yaml` 的 plugins 整体替换合并规则；不引入跨层 include/exclude 合并。
- 反目标：全量生成后删产物（retag/doc 有副作用）；per-file 走 buf generate 委托。

## 约束

- protoc 调用是逐目录批量（`protoPath/*.proto`，`/bin/sh -c` 展开 glob）；protoc 的
  `--x_out` 对单次调用全部文件生效 → per-file 必须拆调用。
- 既有目录级行为零回归：目录内无过滤字段时命令形态必须与今天逐字节一致。
- 合并规则（mergePluginConfig）：include/exclude 挂在每个插件条目上，随「子树
  plugins 整体替换」走，不跨层合并。

## 方案取舍

- **A（采纳）— 按插件文件集签名分组拆调用**：无过滤插件照旧合一组（原 glob 命令）；
  有过滤的条目按适用文件集分组，每组一次 protoc。生成次数最少，老路径零改动。
- B — 每插件一次调用：实现更简，但目录混入一个过滤条目后全部插件逐插件拆，spawn 翻倍。弃。
- C — 全量生成后删产物：retag/doc 副作用删不干净。弃。
- D — 委托 buf generate：违背 buf 边界决策（docs/BUF_LSP.md）。弃。

## 设计（已决定部分）

1. `config.Plugin` 增 `Include []string` / `Exclude []string`（yaml `include`/`exclude`）。
2. 匹配：模式相对仓库根，精确文件或目录前缀，边界感知（`v1` 不误匹配 `v1x`），
   双方 `filepath.Clean`。
3. `ProtocCommand` 重构：分组产出多条 main + retag 命令，`Execute()` 先跑全部 main
   再跑全部 retag；空组（无插件或无文件）跳过。
4. `mergePluginConfig` 逻辑不变，补测试锁定过滤字段随条目整体替换。
5. 单测：匹配边界、分组拆分、合并用例；沙盒临时目录端到端（真实 protoc，不可用时跳过）。
6. ws-gateway 实仓回归：临时改 protobuf.yaml 加 es include 条目跑 gen 验证
   options_pb.ts 一致后还原现场；正式切换由仓库维护者完成。

## 留给实现者的

- 分组键的具体形态（插件签名序列化方式）；分组与 retag 特判（reTagPluginName）
  的协同顺序；测试文件放置（cmd/protobuild 包内）；YAML 兼容性回归（opt 单值
  strOrObject 等既有行为不动）。
