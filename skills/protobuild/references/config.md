# protobuf.yaml / protobuf.plugin.yaml 操作要点

面向智能体的最小可用配置知识；完整人类向示例与讲解见仓库 `docs/EXAMPLES.md`、`docs/MULTI_SOURCE_DEPS.md`。

## protobuf.yaml 顶层字段

| 字段 | 含义 | 要点 |
|------|------|------|
| `root` | proto 源目录列表 | 相对项目根；`gen`/`format` 缺省作用范围 |
| `includes` / `excludes` | 编译期 import 搜索路径 / 排除 | `includes` 常与 `root` 相同，再叠加 vendor |
| `vendor` | 依赖存放目录 | 默认 `.proto`；vendor 产物目录，**禁止手改** |
| `deps` | 依赖列表 | 见下方多源类型 |
| `plugins` | protoc 插件配置 | 见下方插件字段 |
| `base` | 生成代码公共参数 | `out`（输出根）、`paths`（如 `source_relative`）、`module`（Go module 前缀） |
| `installers` | 自动安装的插件名 | `protobuild install` 读取 |
| `linter` | lint 规则配置 | `rules.enabled_rules` / `rules.disabled_rules`（AIP 规则名，如 `core::0131::http-method`；`disabled_rules: [all]` 表示只跑显式启用项）、`format_type` |
| `checksum` | 配置指纹（vendor 记录用） | 由 `vendor` 维护，**不要手填** |

## deps 依赖源（六种）

`source` 取值 `git` / `gomod` / `http` / `s3` / `gcs` / `local`；缺省自动探测，无法识别时按 `gomod` 处理。

```yaml
deps:
  - name: retag                          # git 源：取最新 semver tag
    url: github.com/pubgo/protoc-gen-retag
    path: proto/retag                    # 源仓库内的子目录
    version: v0.0.5                      # 固定版本；缺省跟随最新
  - name: common-proto
    source: gomod                        # go module：go list -m -versions
    url: example.com/org/common-proto
  - name: models
    source: s3                           # http/s3/gcs 同理：url 带 scheme，如 s3://bucket/path.tar.gz
    url: s3://company-artifacts/protos/models-v1.2.0.tar.gz
  - name: google/protobuf
    source: local                        # local：url 为本地路径
    url: /usr/local/include/google/protobuf
```

要点：

- WKT（`google/protobuf/*.proto`）通常**无需作为依赖**——protoc、buf、lint 引擎均内置解析；上例仅在需要把 WKT 固定为工作区文件时使用。

- `protobuild update` 只能自动发现 `git`/`gomod` 的新版本；`http/s3/gcs/local` 会被跳过（升级需手改 `version`/`url`）。
- 依赖同步落地到 `vendor` 目录并记录于 manifest；`.proto/` 内容异常用 `vendor -f` 重建。

## plugins 插件配置

```yaml
plugins:
  - name: go                       # 需 PATH 中存在 protoc-gen-go（doctor 检查 / install 安装）
    out: pkg/api                   # 该插件输出目录（覆盖 base.out）
    opt:
      - paths=source_relative      # 传给插件的参数
```

常用字段：`out`、`opt`/`opts`/`exclude_opts`（参数）、`include`/`exclude`（per-file 过滤，见下）、`shell`/`docker`/`remote`（以 shell 脚本、docker 或远程方式调用插件）、`skip_base`/`skip_run`。

### per-file include / exclude

插件条目可声明 `include` / `exclude`（相对仓库根，精确文件路径或目录前缀），让单个 proto 文件独立声明插件产物：

```yaml
plugins:
  - name: go            # 无过滤条目：照常作用于目录内全部文件
  - name: es
    out: web/src/gen
    opt: [target=ts]
    include: [proto/wsgateway/v1/options.proto]   # 只有这个文件被 es 化
```

- 匹配是边界感知的目录前缀：`proto/v1` 命中 `proto/v1/**`，不误匹配 `proto/v1x/**`；`exclude` 优先于 `include`。
- protoc 一次调用对所有输入文件生效，所以带过滤条目的目录会按「插件适用文件集」分组拆成多次 protoc 调用；无过滤目录保持原单条批量命令不变。未命中任何插件的文件不进任何调用。
- 同名过滤条目按条目身份分组（同名不同 `include` 的多条目各归各组，互不吞并）；`doc` 是聚合型插件（输出覆盖整个文件集），在过滤目录里独立跑全量文件，不参与拆组。
- 过滤字段挂在条目上、随条目走；子树 `protobuf.plugin.yaml` 的 `plugins` 整体替换继承列表，**不跨层合并**。

### include_deps：deps 产码（v0.6.0 起）

默认 gen 只为 root 目录文件产码，deps（vendor 内 proto）只进 `-I`。插件条目声明 `include_deps: true` 后，该插件可对 vendor 内 deps proto 产码：

```yaml
plugins:
  - name: es
    path: sdk/ts/node_modules/.bin/protoc-gen-es
    out: sdk/ts/gen
    opt: [target=ts]
    skip_base: true
    include_deps: true
    include:                       # root 文件与 vendor 路径同条目圈定
      - proto/wsgateway/v1/frame.proto
      - proto-vendor/errorpb/code.proto
      - proto-vendor/errorpb/errors.proto
```

- **默认关闭**：无任何 `include_deps` 时 gen 行为与之前逐字节一致；未开启的插件绝看不到 vendor 文件（plain 插件不会给 deps 产码，避免与上游 module 类型重复定义）。
- WKT 硬排除：`google/protobuf/` 下的 vendor 文件永不产码，配置不可覆盖。
- include/exclude 匹配 vendor 文件用**仓库根相对路径**（`proto-vendor/<dep>/x.proto`）；只让开启插件进入 vendor 文件的分组。
- fail-fast：`include_deps` 不搭配 `include`/`exclude` → 配置错误；开启但 vendor 零匹配 → 报错（提示先跑 `protobuild vendor` 或检查 include）；子树 `protobuf.plugin.yaml` 声明 `include_deps` → 不支持（仅顶层 `protobuf.yaml`）。
- 产物路径与 buf module 语义一致：deps 文件以 vendor 相对拼写传给 protoc（`errorpb/code_pb.ts` 落 `<out>/errorpb/`），与 buf 由 module root 推导的 canonical 路径相同，可平滑替换 `buf generate`。
- 版本警示：旧版 protobuild（非 strict yaml）会**静默丢弃 `include_deps`**，只出 root 产物——使用该字段的流水线须钉 ≥v0.6.0。

## protobuf.plugin.yaml：目录级覆盖

在**子目录**放置 `protobuf.plugin.yaml`，其中 `plugins` 配置仅覆盖作用于该子树下的 proto，不影响根配置。适合"某目录用 gateway、其余只用 go"这类差异化生成。

## 与 buf.yaml 的关系

buf（LSP / format / breaking 引擎）只认 `buf.yaml`，其 import 相对 module root 解析。改 `protobuf.yaml` 的 `root`/`vendor` 后，`vendor` / `init` 会自动同步生成 buf.yaml；需要手动重生成时跑 `protobuild buf`，手写的 buf.yaml 默认不覆盖，接管需 `protobuild buf -f`。
