# 世界知识

世界知识是实例级的离线参考库：内置条目由 `templates` 仓库的 `master` 分支在构建期拉取后随 `zrcin` 二进制发布，GitHub 知识源把远端条目同步进运行实例，操作员与模型发布的条目留在本实例。三层按 id 合并，优先级从低到高是 **内置（builtin） < 远端（remote） < 本实例（entries）**。每次派发把合并后的快照复制进案例目录的 `.zrcin/kb`，执行者读副本；指挥官经项目面 `GET /api/kb` 检索。项目导出与删除不包含这个库。

## 目录与来源

| 层 | 位置 | 写入者 | 说明 |
| --- | --- | --- | --- |
| 内置 | `internal/kb/assets/entries`（构建暂存，编译进二进制，启动物化到 `<数据目录>/kb/builtin`） | 构建期 `make kb-fetch` 从 `templates@master` 拉取 | JSON 不入库，随二进制发布 |
| 远端 | `<数据目录>/kb/remote` | 知识源同步 | 由同步清单记录归属，按提交整体更新 |
| 本实例 | `<数据目录>/kb/entries` | 操作员发布、模型候选转正、删除 | 实例状态，不进入仓库或二进制 |

同 id 时上层覆盖下层：远端条目覆盖同名内置条目，并在接口里带 `covers_builtin`；本实例发布覆盖远端与内置。本实例的删除墓碑同样按 id 生效，优先于远端与内置。同步从不写 `kb/entries`，所以实例发布、删除和远端更新不会互相覆盖文件。

## 本实例的管理接口

实例面的 `/api/kb/…` 是操作员的界面（harness 会话看不到这些路径），由 `cmd/zrcin/kb.go` 分发：

| 方法 | 路径 | 作用 |
| --- | --- | --- |
| GET | `/api/kb`、`/api/kb?id=<条目>` | 合并后的整库或单个条目，每条带来源与是否覆盖内置条目 |
| GET | `/api/kb/candidates` | 候选列表 |
| POST | `/api/kb/candidates` | 新建一条候选（来源记操作员） |
| PUT | `/api/kb/candidates/{id}` | 保存候选；候选里的版本不对时 409 |
| DELETE | `/api/kb/candidates/{id}` | 请求体 `{"version": n}`；删除候选 |
| POST | `/api/kb/candidates/{id}/publish` | 请求体 `{"version": n}`；把候选发布为本实例条目 |
| DELETE | `/api/kb/entries/{id}` | 请求体 `{"revision": "…"}`；删除本实例条目并留下墓碑 |
| POST | `/api/kb/reload` | 从磁盘重新加载，返回重载后的条目 |

模型不直接发布：它在参与者面提名候选（`POST /agent/<项目>/api/kb/candidates`），发布由操作员在控制台完成。

## 运行期同步

设置存在实例 `settings.json` 的 `kb_source` 节：仓库（默认 `c1ayooo/templates`）、分支或标签（默认 `master`，控制台不再让选分支）、访问令牌（只写不回显）、同步代理、自动检查间隔（分钟，默认 10，上限 1440，0 表示不自动检查；旧版本存的 `interval_hours` 读取时按小时×60 换算，保存时改写成 `interval_minutes`）。保存后下一趟使用新设置，不需要重启。

一趟同步：

1. 取分支最新提交。仓库未变且上次已同步同一提交时记为「无变化」，不再下载压缩包。
2. 下载该提交的压缩包，只映射 `entries/<id>.json` 与仓库根目录的 `<id>.json`；`README.md`、隐藏文件、嵌套目录与其它文件忽略。
3. 每个映射文件用知识库自己的 `ParseEntry` 校验，再规范化 JSON；第一个不合格文件让整批失败，远端层保持上一版完整内容。
4. 与上次清单比对归属，先算出整批写入与删除，再通过知识库的批量写入一次落地；随后替换内存快照，后续查询与派发立即读到新条目。
5. 保存清单并追加一条 `kb_source_sync` 审计到 `<数据目录>/operator-actions.jsonl`。

归属规则保护实例里的手工工作：

- 同步自己写下的文件可以在下一次同步中更新或删除。
- 操作员改过某个已同步文件后，这个文件释放给操作员：本次跳过、不覆盖，之后也不再由同步接管。
- 目标位置已有手写文件时跳过并报告路径与原因。
- 换仓库后，旧仓库同步来的文件保留为普通远端层文件，不按新仓库的缺失列表删除。

清单在 `<数据目录>/kb-source/state.json`，记录当前提交、上一次成功提交（回退目标）、上次看到的远端最新提交、已拥有文件及其内容哈希、上次检查时间与最后一趟结果。清单损坏时同步拒绝执行并报告原因，不会把已拥有的文件当手写文件重写。

自动检查按间隔轮询；没有 webhook。手动动作与自动检查进同一趟，同时只跑一趟。某一趟失败（不是被取消）后按 1、2、5、10、15 分钟退避重试，连续失败次数记在状态清单的 `consecutive_failures` 里，成功清零。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET / PUT | `/api/kb/source` | 读取 / 保存设置；响应只报告是否存有令牌 |
| POST | `/api/kb/source/sync`、`/api/kb/source/check` | 立即同步；两个路径进同一趟 |
| POST | `/api/kb/source/cancel` | 取消正在跑的一趟，不替它重试 |
| POST | `/api/kb/source/rollback` | 回退到上一次成功的提交；回退本身可以再回退 |

受理后 202 并带实时状态；已有同步在跑、或没有可回退的提交时 409。知识落盘但清单没写成时报失败；下一趟把这些文件当作无主文件跳过，不覆盖。

## 构建期全量拉取

条目数据不存放在本仓。构建期拉取把 `templates` 仓库 `master` 分支的完整条目集写入 `internal/kb/assets/entries`，下一次 `go build` 把它打进二进制的内置层；这个目录的 `*.json` 被 `.gitignore` 忽略，只是构建暂存。默认只预览，不写文件：

```bash
make kb-fetch
make kb-fetch KB_COMMIT=1
make kb-fetch KB_COMMIT=1 KB_REPO=owner/repo KB_REF=main
```

等价的直接调用：

```bash
go run ./cmd/zrcin-kb-fetch -repo c1ayooo/templates -ref master
go run ./cmd/zrcin-kb-fetch -repo c1ayooo/templates -ref master -commit
```

`-token` 用于私有仓，`-proxy` 指定同步出口，`-out` 改变写入目录，`-commit` 才执行写入。写入会按本次远端条目集删除目录里已不存在的 `.json`，保留 `README.md` 等非 JSON 文件；文件内容未变时不重写。仓库没有任何可映射条目时整次失败。

手工维护在 `templates@master` 完成：直接编辑或新增 `entries/<id>.json`，不需要开分支，推送后按需执行 `make kb-fetch KB_COMMIT=1` 再构建。放哪、文件格式与校验要求见该仓 README 的「给 4zrcin 新增 POC、指纹或知识」。不要在本仓的暂存目录长期编辑，那些 JSON 不进入版本库。本实例发布的候选仍写 `<data>/kb/entries`，与远端和内置层互不覆盖。

## 控制台页面

全局「知识」页的「世界知识」tab，实现在 `web/src/views/Knowledge.tsx`。列表按层显示内置、远端、本实例徽章，可按来源过滤，远端条目详情标明同步来源。右栏详情下方的「远端知识源」折叠区是 `web/src/components/KBSourcePanel.tsx`：编辑仓库、分支、令牌、代理与间隔，显示当前提交、上次检查、上一趟的新增/更新/删除/跳过与失败原因，并提供立即同步、取消与回退。令牌输入框始终为空，只显示是否已存。

## 上限与边界

- 一个知识包最多 20000 个条目，解压后合计 256 MiB；超过、截断或路径含 `..`、反斜杠、绝对路径的包整批拒绝。
- 只接受扁平 `<id>.json`；目录嵌套、隐藏路径与非 JSON 文件不属于知识源。
- 同一个知识包内多个文件映射到同一条目且内容不同时整批失败。
- 同步按提交整体更新，不做逐条增量合并；部分失败不会留下半批。
- 内置层只在构建时更新，数据源是 `templates@master`；运行期热更新只写远端层。已有案例目录里的 `.zrcin/kb` 副本不会回写，下一轮派发才取新快照。
