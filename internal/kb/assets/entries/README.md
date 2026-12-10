# 内置世界知识暂存

这个目录是 `make kb-fetch` 的构建暂存，不是知识条目的维护源。条目唯一维护源是
`c1ayooo/templates` 仓库的 `4z/kb` 分支：

```
templates@4z/kb
└── entries/<id>.json
```

本目录的 `*.json` 已被 `.gitignore` 忽略，不提交。构建期先拉取，再编译：

```bash
make kb-fetch
make kb-fetch KB_COMMIT=1
go build ./cmd/zrcin
```

第一条只预览；第二条写入本目录并删除远端已不存在的 JSON，随后 `go build` 才会把条目
编进二进制的内置层。运行期热更新不写这里，走控制台的 `/api/kb/source`，写入实例数据目录
的 `<data>/kb/remote`。

本说明文件保留空目录，不作为知识条目加载或复制给模型；它让 `go:embed assets/entries`
在未拉取条目时仍能编译。完整说明见 `docs/kb.md`。
