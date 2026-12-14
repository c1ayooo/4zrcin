# 规则库

规则库是实例级的指纹、POC 与字典目录：规则是工具而不是某个项目的发现，所以全实例共用一份，挂在全局控制台「知识 → 规则库」页。实现在 `internal/rules`（库本体）与 `cmd/zrcin/rules.go`（实例面 `/api/rules/*`）。扫描作业与派发简报直接读库目录里的 POC 子目录（`internal/pocs` 挂在 `<库根>/pocs`，`/api/pocs` 列表与 `/api/pocs/import` 导入模板元数据），执行器在共享案例目录的同一挂载路径下取用。

## 目录与种类

库根是 `<数据目录>/rules`，每种规则一个顶层目录，目录名即种类 id。种类注册表只有一份（`internal/rules/kinds.go`），`GET /api/rules/kinds` 原样下发。

| 目录 | 中文名 | 格式 | 身份 |
| --- | --- | --- | --- |
| `fingers/` | 指纹 | YAML 列表，每条有 `name` 与 `rule`；按分类再分一层 | `name` |
| `pocs/` | POC | nuclei 模板，单文档或列表 | `id` |
| `dicts/` | 字典 | 每行一个词 | 文件名 |
| `spray-rules/` | spray 规则 | words 规则 DSL，每行一条 | 文件名 |
| `spray-common/` | spray 关键字 | YAML 映射 | 键名 |
| `extract/` | extract | YAML 列表，每条有 `name` | `name` |
| `port/` | 端口表 | YAML 列表 | 按次使用 |
| `workflows/` | workflow | YAML 列表；同名并列 | 按次使用 |
| `zombie-rules/` | zombie 规则 | words 规则 DSL | 按次使用 |
| `zombie-common/` | zombie 口令 | YAML 映射 | 键名 |
| `proton/` | proton 模板 | YAML 模板；按 `keys`、`spray`、`spray-proton` 三个子目录分路由 | `id` |
| `proton-filters/` | proton 过滤 | YAML | 无身份，不参与覆盖 |

「按次使用」的四种不进库：它们经工具自己的参数逐次指定（例如 `gogo --port-config <文件>`、`gogo -w <workflow 文件>`、`zombie --pwdrule/--userrule <文件>`），所有写路径都拒绝入库，控制台的选择器里也禁选。

## 来源

- **本实例**：操作员经控制台写入的文件，按种类布局存放（如 `fingers/<分类>/<文件名>.yaml`）；也可上传单个文件或 zip / tar.gz 压缩包、按数据目录内路径导入。
- **远端规则源**：从 `c1ayooo/templates` 的 `master` 分支按提交整体同步（见下）。

执行器生成的条目放 `<种类>/gen/` 下（`POST /api/rules/promote` 可把一条 gen/ 条目转正进操作员布局；本构建的节点不再提供写入 gen/ 的 `rules` 命令，gen/ 目录由历史实例或手工放置产生）。`.provenance.json` 记录转正来源，删除墓碑记在库外的 `<数据目录>/rules-tombstones.json`。

## 控制台接口

全部挂在实例面 `/api/rules`，只有操作员能调；harness 会话读写都是 404。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/rules` | 合并列表；`kind`、`source`、`q`、`offset`、`limit`（上限 500）过滤分页，`matched` 是过滤后的总数 |
| GET | `/api/rules/kinds` | 种类注册表 |
| GET | `/api/rules/content` | 读正文；带 `path` 读本实例文件，带 `name` 读内置规则正文 |
| POST / PUT | `/api/rules/file` | 写本实例文件。POST 不带 `path` 时按内容与种类推导落点，PUT 必须带 `path`；都带 `expectRevision` 做乐观并发 |
| DELETE | `/api/rules/file` | 删本实例文件，须带当前 `revision`；连同来源 sidecar 一起删并记墓碑 |
| POST | `/api/rules/upload` | 上传单个文件或 zip / tar.gz 压缩包；逐文件给出已导入、跳过、冲突、失败，冲突需显式 `overwrite` |
| POST | `/api/rules/import` | 按路径导入数据目录内的文件或目录 |
| POST | `/api/rules/promote` | 把一条 `<种类>/gen/` 下的条目转正进操作员布局；目标已有不同内容的文件时 409 |
| GET | `/api/rules/status` | 读 `<库根>/.node/state.json`（节点侧规则状态上报的遗留读取口）；没有文件时如实回 `reported: false` |

错误语义：修订号冲突 409，文件不存在或内置正文不可读 404，超过大小限制 413，其余参数问题 400，规则库未配置 503。

## 远程规则源

新增 POC 或指纹直接改 `templates` 的 `master`，不需要开分支；放哪、文件格式与校验要求见该仓 README 的「给 4zrcin 新增 POC、指纹或知识」。

规则库可以从一个 Git 仓库按分支同步。设置存在实例 `settings.json` 的 `rule_source` 节：仓库（默认 `c1ayooo/templates`）、分支（默认 `master`，控制台不再让选分支）、访问令牌（只写不回显）、同步代理、自动检查间隔（小时，默认 6，上限 168，0 表示不自动检查）。

一趟同步：取分支最新提交，与上次相同即无变化；否则下载压缩包，只映射 `fingers/<分类>/*.yaml` 与 `neutron/**/*.yml`（落到 `pocs/<id>.yaml`），逐文件用库自己的校验器解析，第一个不合格文件让整批失败；通过后与上次清单比对归属，批量写入，再保存清单。

归属规则保护操作员的工作：

- 操作员手写的文件不会被覆盖或删除。
- 同步下来的文件被操作员改过，就释放为手写文件并跳过。
- 目标身份已经存在于别处的本实例文件时跳过并注明。
- 换仓库后，旧仓库同步来的文件保留为普通本实例文件。

状态清单在 `<数据目录>/rules-source/state.json`（放在库外，不会当规则加载）；每趟同步追加一条审计到 `<数据目录>/operator-actions.jsonl`。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET / PUT | `/api/rules/source` | 读取 / 保存设置 |
| POST | `/api/rules/source/sync`、`/api/rules/source/check` | 立即同步；两个路径进同一趟，同时只跑一趟 |
| POST | `/api/rules/source/cancel` | 取消正在跑的一趟，不替它重试 |
| POST | `/api/rules/source/rollback` | 回退到上一次成功的提交；回退本身可以再回退 |

受理后 202 并带实时状态；已有同步在跑、或没有可回退的提交时 409。规则落盘但清单没写成时报失败，下一趟把这些文件当作无主文件跳过。

## 扫描节点怎么用规则库

规则有两条路到引擎，都出自 `templates` 的 `master`：

- **内置**：引擎仓的 `tools/templates` 子模块钉着这个分支，构建时生成内置资源并编进 `cyber-scan`，是二进制出厂时的快照。
- **规则库**：控制面启动本地节点时把库目录交给它（宿主环境里的 `CYBER_RULES_DIR`，值是 `<数据目录>/rules`）。节点启动时在内置与 cyberhub 之后读 `fingers/` 与 `pocs/`，同名规则以规则库为准，所以规则源同步到哪个提交，节点就用哪个。

节点只在启动时读规则库，引擎没有文件监听：同步落盘后正在跑的节点仍用它启动时的那一份，下次启动节点才换上。解析不了的文件单独跳过，并在节点启动日志的 `rule-library` 行下面逐个报出来，不影响节点启动。没交代目录的节点只加载内置资源。

要让一次同步生效，在没有执行会话在跑的时候重启实例：重启本地节点会结束它上面的执行会话，那些运行会被标成失败。

## 控制台页面

`web/src/views/Rules.tsx`（全局「知识」页的「规则库」tab）。工具栏按种类、来源与关键词过滤，列表每页 100 条，行上带覆盖内置与已转正徽章，行尾可展开详情。右栏依次是新增 / 编辑表单、详情抽屉（删除、转正、编辑、另存为本实例规则）、上传面板与按路径导入面板。页面轮询 `/api/rules/status`，节点的 `updated_at` 变了才重读列表；本构建的节点不写这份状态文件，页面上节点相关徽标如实显示「未上报」。

## 上限与边界

- 单个规则文件 16 MiB，压缩包 64 MiB，解压后总量 256 MiB、20000 个条目；超限与截断的压缩包一并拒绝。
- 扩展名按种类白名单（`.yaml`、`.yml`、`.txt`、`.rule`），列表、读正文、导入与上传走同一判定。
- 路径必须是库内相对路径、以十二个种类目录之一开头、符合该种类布局与扩展名；压缩包条目拒绝绝对路径、反斜杠与点文件。
- 库里所有原子写入的修改时间都前推一秒；`.node/` 控制台只读；按次使用的种类读与删仍接受（清理旧文件），写拒绝。
- 规则库不属于任何项目：项目导出只打包案例目录与账本，不含规则库。执行者的本轮指派不带规则清单，规则经共享案例目录的库路径到达节点。
