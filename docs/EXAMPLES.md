# 配置示例文档

## 文档定位

本文件提供可直接复用的配置模板与场景示例。

- 上游文档：[`MULTI_SOURCE_DEPS.md`](./MULTI_SOURCE_DEPS.md)
- 下游文档：[`AUDIT_REVIEW.md`](./AUDIT_REVIEW.md)
- 总览入口：[`INDEX.md`](./INDEX.md)

## 示例选择流程图

```mermaid
flowchart TD
  A[确定项目目标] --> B{是否只需单语言}
  B -->|是| C[标准 Go 示例]
  B -->|否| D[多语言示例]
  A --> E{是否使用私有依赖}
  E -->|是| F[企业内网示例]
  E -->|否| G[公共依赖示例]
  A --> H{是否需要网关文档}
  H -->|是| I[gRPC 网关示例]
  H -->|否| J[基础示例]
```

## 示例执行状态图

```mermaid
stateDiagram-v2
  [*] --> 已配置
  已配置 --> 已同步依赖: vendor
  已同步依赖 --> 已生成: gen
  已生成 --> 已检查: lint
  已检查 --> 已格式化: format
  已格式化 --> [*]
```

## 示例一：最小配置

```yaml
vendor: .proto
root:
  - proto
plugins:
  - name: go
    out: gen
```

## 示例二：标准 Go 项目

```yaml
vendor: .proto
root:
  - proto
includes:
  - proto
  - .proto
deps:
  - name: google/protobuf
    source: gomod
    url: github.com/protocolbuffers/protobuf
    path: src/google/protobuf
plugins:
  - name: go
    out: gen
    opt:
      - paths=source_relative
  - name: go-grpc
    out: gen
    opt:
      - paths=source_relative
installers:
  - google.golang.org/protobuf/cmd/protoc-gen-go@latest
  - google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
```

## 示例三：gRPC 网关项目

```yaml
vendor: .proto
root:
  - proto
includes:
  - proto
  - .proto
deps:
  - name: google/protobuf
    source: gomod
    url: github.com/protocolbuffers/protobuf
    path: src/google/protobuf
  - name: google/api
    source: gomod
    url: github.com/googleapis/googleapis
    path: google/api
plugins:
  - name: go
    out: gen/go
    opt: paths=source_relative
  - name: go-grpc
    out: gen/go
    opt: paths=source_relative
  - name: grpc-gateway
    out: gen/go
    opt:
      - paths=source_relative
      - generate_unbound_methods=true
  - name: openapiv2
    out: docs/swagger
installers:
  - google.golang.org/protobuf/cmd/protoc-gen-go@latest
  - google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
  - github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-grpc-gateway@latest
  - github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-openapiv2@latest
```

## 示例四：企业私有依赖

```yaml
vendor: .proto
root:
  - api
includes:
  - api
  - .proto
deps:
  - name: google/protobuf
    source: gomod
    url: github.com/protocolbuffers/protobuf
    path: src/google/protobuf
  - name: internal/common
    source: git
    url: git@gitlab.company.com:platform/proto-common.git
    version: v2.0.0
    path: common
  - name: internal/models
    source: s3
    url: s3://company-artifacts/protos/models-v1.2.0.tar.gz
plugins:
  - name: go
    out: pkg/pb
    opt: paths=source_relative
  - name: go-grpc
    out: pkg/pb
    opt: paths=source_relative
```

## 示例五：多语言输出

```yaml
vendor: .proto
root:
  - proto
includes:
  - proto
  - .proto
deps:
  - name: google/protobuf
    source: gomod
    url: github.com/protocolbuffers/protobuf
    path: src/google/protobuf
plugins:
  - name: go
    out: gen/go
    opt: paths=source_relative
  - name: go-grpc
    out: gen/go
    opt: paths=source_relative
  - name: python
    out: gen/python
  - name: grpc_python
    out: gen/python
```

## 示例六：单文件独立插件产物（per-file include/exclude）

某个 proto 文件需要独立产物（如自定义 option 文件单独生成 TS 给前端），目录级配置无法表达——把同子树的其它文件也卷进来。插件条目支持 `include`/`exclude`（相对仓库根，精确文件或目录前缀）：

```yaml
root:
  - proto
plugins:
  - name: go            # 无过滤：照常作用于目录内全部文件
  - name: go-grpc
  - name: es
    out: web/src/gen
    opt: [target=ts]
    include:
      - proto/wsgateway/v1/options.proto   # 只有这个文件被 es 化
```

- `include`/`exclude` 按「插件适用文件集」分组拆 protoc 调用；同目录其余插件走原批量路径，未命中任何插件的文件不进任何调用。
- 过滤字段挂在插件条目上；子目录 `protobuf.plugin.yaml` 的 `plugins` 整体替换继承列表，过滤条目不跨层合并。

同名插件可以声明多条过滤条目（如同一语言按子集输出到不同目录），分组按条目身份区分，互不吞并：

```yaml
plugins:
  - name: python
    out: gen/python-all      # 全部文件
  - name: python
    out: gen/python-a        # 只有 a.proto
    include: [proto/v1/a.proto]
```

`doc` 是聚合型插件（输出覆盖整个文件集）：在带过滤条目的目录里它会独立跑一次全量文件，不参与拆组——文档始终覆盖目录内全部文件，与无过滤时一致。

## 检查器配置示例

```yaml
linter:
  rules:
    enabled_rules:
      - core::0131::http-method
      - core::0131::http-body
    disabled_rules:
      - all
  format_type: yaml
  ignore_comment_disables_flag: false
```

## 常见命令组合

```bash
protobuild vendor
protobuild gen
protobuild lint
protobuild format --exit-code
```

## 关联阅读

- 架构设计：[`DESIGN.md`](./DESIGN.md)
- 依赖机制：[`MULTI_SOURCE_DEPS.md`](./MULTI_SOURCE_DEPS.md)
- 版本评估：[`AUDIT_REVIEW.md`](./AUDIT_REVIEW.md)
