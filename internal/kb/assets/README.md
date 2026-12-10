# 事实知识卡

本目录收录事实特征：适用版本、默认端点、端口、指纹、协议行为和限制，不收攻击步骤或工具教程。执行流程由模型及 Skill 负责，角色边界见 [核心架构](../../../docs/01-architecture.md)。

知识条目的维护源是 `c1ayooo/templates` 仓库的 `4z/kb` 分支，路径为 `entries/<id>.json`；本仓的 [entries](entries/README.md) 只是 `make kb-fetch` 的构建暂存，JSON 不入库。

## 维护方式

- 公共条目在 `templates@4z/kb` 的 `entries/` 维护，文件名与 `id` 一致，使用 JSON；各卡的 `source` 字段记录具体来源。
- 构建期运行 `make kb-fetch` 预览，`make kb-fetch KB_COMMIT=1` 写入本目录，再 `go build` 由 `go:embed` 带入二进制。没有反向导入脚本。
- 字段、格式与收录判据见 [条目说明](entries/README.md)。命令仅用于验证事实，不构成固定测试流程。
- 实例现场条目放入 `<data>/kb/entries/`，在操作员重启后加载，不进版本库，也不会被打包进二进制。
- 修改后运行 `go test ./internal/kb` 或 `go test ./cmd/zrcin-kb-fetch`，保留来源与适用条件，不提交客户材料或私有笔记路径。
