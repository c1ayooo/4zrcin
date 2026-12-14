# vendored IOA v1 应用协议

本目录的 `message.go` 是 cyber-harness 应用协议定义的副本：
`core/collaboration/message.go`（`kksty/cyber-harness`，分支 `saker/fixes`，
复制时 HEAD `1836a0c1`）。4zrcin 不引 harness 的 Go 模块依赖，而该文件只依赖
标准库（`bytes` / `encoding/json` / `fmt`），所以按 vendoring 方式复制。

复制时只做两处改动：package 名 `collaboration` → `protocol`，文件头补来源说明
（含复制时的 harness commit）。其余字节与上游原文一致；协议规则只在 harness
源里改，4zrcin 侧不保留第二套校验。

## 映射

| vendored（4zrcin） | 源（cyber-harness） | 复制时的改写 |
| --- | --- | --- |
| `internal/ioa/protocol/message.go` | `core/collaboration/message.go` | package `collaboration` → `protocol`；文件头来源说明 |

映射与同步规则只有一份实现：`internal/buildinfo/vendoredsource.go` 的
`VendoredSources`。新增 vendored 源文件时改那里，gate 检查与
`-sync-vendored-sources` 会一起生效。

## 使用方

`internal/ioa/v1.go` 是薄适配层：保留 4zrcin 既有导出名（`Event`、
`EventMessage` 等常量、`Address`、`Agent`、`Envelope`、`ProtocolVersion`、
`IsProtocolField`、`ParseEnvelope`），全部指向本包。不要在适配层或调用方另写
校验；观察者对非法 v1 记录的处置（保留为 rejected record、推进游标）由
`internal/ioa/observer.go` 负责，与本协议定义无关。

## 检查与同步

gate 的 vendored 代码漂移检查步骤（AOP 生成代码 + IOA 协议源）与下面两个模式
共用同一实现：

```text
go run ./cmd/zrcin-gate -check-vendored-sources          # 只比较，不写盘
go run ./cmd/zrcin-gate -sync-vendored-sources           # 从 harness 源复制，然后比较
go run ./cmd/zrcin-gate -sync-vendored-sources -dry-run  # 只列出将写入的差异，不写盘
```

比较不是逐字节 diff：先去掉注释与空行，把 package 行按名字无关比较，把
`internal/aop` 的 import 折回 harness 路径，把 CRLF 归一为 LF，再算规范化
SHA-256。文件头来源说明与其中记录的 harness commit 不参与比较，所以重新同步
不会把「头注释变了」误报成漂移。harness 源缺失时检查记录 skip 并继续（不失败）。

harness 源解析顺序与 gate 相同：`-harness-dir`、`HARNESS_DIR`、
`.build/harness-src`、同父目录的 `cyber-harness`。

## 升级流程

1. 更新 harness checkout（本项目分叉 `c1ayooo/cyber-harness`）并确认 `go build ./...` 通过。
2. 运行 `go run ./cmd/zrcin-gate -sync-vendored-sources` 复制源文件；文件头会
   记录本次 harness commit。
3. 查看 `git diff internal/ioa/protocol`：应只有协议升级带来的代码变化；同时按
   `internal/ioa/v1_conformance_test.go` 的接受/拒绝表更新 4zrcin 测试。
4. 跑 `go test ./internal/ioa -count=1` 与完整 gate；漂移检查应为 ok。
5. 提交 vendored 文件与因此产生的适配/测试改动（不提交构建清单）。

升级步骤的权威说明在仓库根的 [贡献指南](../../../CONTRIBUTING.md)。
