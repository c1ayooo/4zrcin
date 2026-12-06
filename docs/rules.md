# 规则库

规则库是实例级的指纹、POC 与字典目录：规则是工具而不是某个项目的发现，所以全实例共用一份，挂在全局控制台「规则库」页（`/g/?view=rules`）。实现在 `internal/rules`（库本体）与 `cmd/zrcin/rules.go`（实例面 `/api/rules/*`）；节点一侧的热重载与 `rules` 命令在 harness。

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
| `zombie-common/` | zombie 口令 | YAML 映射 | 按次使用 |
| `proton/` | proton 模板 | YAML 模板；按 `keys`、`spray`、`spray-proton` 三个子目录分路由 | `id` |
| `proton-filters/` | proton 过滤 | YAML | 无身份，不参与覆盖 |

「按次使用」的四种不进库：它们经工具自己的参数逐次指定（例如 `gogo --port-config <文件>`、`gogo -w <workflow 文件>`、`zombie --pwdrule/--userrule <文件>`），所有写路径都拒绝入库，控制台的选择器里也禁选。

## 三层来源

- **内置**：节点启动时把引擎自带的内置规则清单写进 `<库根>/.node/`（指纹与 POC 带正文，其余种类只有名字与条数）。内置规则不在库里，控制台只读。
- **本实例**：操作员经控制台写入的文件，按种类布局存放（如 `fingers/<分类>/<文件名>.yaml`）。
- **执行者生成**：执行者在回合里经节点的 `rules` 命令写入，只落在 `<种类>/gen/` 下，不碰 `gen/` 之外的操作员规则。

同一文件夹里可以有多条规则（指纹列表逐条、映射逐键）。**同种类同身份的本实例规则覆盖内置规则**，被覆盖的内置行不再出现在列表里，覆盖它的行带 `covers_builtin` 标记。

`.node/` 是节点的回写区，控制台只读不写。`.provenance.json` 记录转正来源，删除墓碑记在库外的 `<数据目录>/rules-tombstones.json`。

## 是否生效以节点报告为准

本机节点通过环境变量 `CYBER_RULES_DIR` 拿到库目录并监视它（`internal/host/host.go`）。控制台列表只把节点上报的状态贴到对应行上，自己不推断一条规则是否在跑。

- 节点把每次应用结果写进 `<库根>/.node/state.json`：每个文件是已应用、失败还是等节点空闲，以及原因；**引擎接受了一条规则才算已应用**。
- `GET /api/rules/status` 原样读这份文件，并附逐节点的同步记录。没有记录的节点报 `unreported`，不报成功。
- 引擎接受后还要交接给内部自持副本的消费者（gogo 指纹与 POC、zombie 规则）；交接失败的规则记为「交接待完成」，节点空闲时自动重试。

## 热重载

规则保存后不需要重启节点：

- 节点每秒按「大小 + 修改时间」比对一次目录。控制面写文件时把修改时间前推一秒，同尺寸的覆写不会漏检；写入走临时文件 + rename，节点读不到半截文件。
- **变更只在没有扫描在飞时应用**。`gogo`、`neutron`、`scan`、`spray`、`zombie`、`proton` 的工具调用与同名伪命令都计入在飞；有扫描在跑时变更记为待应用，在下一次扫描调用开始前先应用再开跑。
- 节点重启后从磁盘现状起步。

## 控制台接口

全部挂在实例面 `/api/rules`，只有操作员能调；harness 会话读写都是 404。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/rules` | 合并列表；`kind`、`source`、`q`、`offset`、`limit`（上限 500）过滤分页，`matched` 是过滤后的总数 |
| GET | `/api/rules/kinds` | 种类注册表 |
| GET | `/api/rules/content` | 读正文；带 `path` 读本实例文件，带 `name` 读内置规则（只有指纹与 POC 有内置正文） |
| POST / PUT | `/api/rules/file` | 写本实例文件。POST 不带 `path` 时按内容与种类推导落点，PUT 必须带 `path`；都带 `expectRevision` 做乐观并发 |
| DELETE | `/api/rules/file` | 删本实例文件，须带当前 `revision`；连同来源 sidecar 一起删并记墓碑 |
| POST | `/api/rules/upload` | 上传单个文件或 zip / tar.gz 压缩包；逐文件给出已导入、跳过、冲突、失败，冲突需显式 `overwrite` |
| POST | `/api/rules/import` | 按路径导入数据目录内的文件或目录 |
| POST | `/api/rules/promote` | 把一条执行者生成的规则转正进操作员布局；目标已有不同内容的文件时 409 |
| GET | `/api/rules/status` | 节点状态原文与逐节点同步记录 |

错误语义：修订号冲突 409，文件不存在或内置正文不可读 404，超过大小限制 413，其余参数问题 400，规则库未配置 503。

## 执行者的 `rules` 命令

执行者不调控制台的规则接口，在回合里用节点提供的 `rules` 命令（harness `exts/4zrulescmd`）：

```
rules kinds
rules put <kind> <name> [--file <path>]
rules get <kind> <name> [--builtin]
rules rm <kind> <name>
rules preview <kind> [--file <path>]
rules status
```

- `kinds` 是节点实际应用的种类清单，是权威列表。
- `put` 只写 `<kind>/gen/<name><ext>`（proton 按 `proton/<路由>/gen/`），内容来自文件或标准输入，单个文件上限 16 MiB，名字只允许 `[A-Za-z0-9._-]`。写入即应用，并当场返回节点的判定：已应用、待应用（有扫描在飞）、交接待完成或失败及原因。
- 写入时按会话身份在旁边落一份来源 `<path>.json`（项目、意图、run、节点、时间）。
- `get` 本实例优先、内置兜底；`rm` 只能删 `gen/` 下的文件，并报告是否因此恢复了同名内置规则；`preview` 目前只接 `dicts`，按内容识别掩码、规则文件或词表后只给出展开条数而不落盘，上限一百万；`status` 打印各状态的计数、交接情况与逐文件状态。

## 远程规则源

规则库可以从一个 Git 仓库按分支同步。设置存在实例 `settings.json` 的 `rule_source` 节：仓库（默认 `c1ayooo/templates`）、分支（默认 `4z/rules`）、访问令牌（只写不回显）、同步代理、自动检查间隔（小时，默认 6，上限 168，0 表示不自动检查）。

一趟同步：取分支最新提交，与上次相同即无变化；否则下载压缩包，只映射 `fingers/<分类>/*.yaml` 与 `neutron/**/*.yml`（落到 `pocs/<id>.yaml`），逐文件用库自己的校验器解析，第一个不合格文件让整批失败；通过后与上次清单比对归属，批量写入，再保存清单。

归属规则保护操作员的工作：

- 操作员手写的文件不会被覆盖或删除。
- 同步下来的文件被操作员改过，就释放为手写文件并跳过。
- 目标身份已经存在于别处的本实例文件时跳过并注明。
- 换仓库后，旧仓库同步来的文件保留为普通本实例文件。

状态清单在 `<数据目录>/rules-source/state.json`（放在库外，节点不会把它当规则加载）；每趟同步追加一条审计到 `<数据目录>/operator-actions.jsonl`。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET / PUT | `/api/rules/source` | 读取 / 保存设置 |
| POST | `/api/rules/source/sync`、`/api/rules/source/check` | 立即同步；两个路径进同一趟，同时只跑一趟 |
| POST | `/api/rules/source/cancel` | 取消正在跑的一趟，不替它重试 |
| POST | `/api/rules/source/rollback` | 回退到上一次成功的提交；回退本身可以再回退 |

受理后 202 并带实时状态；已有同步在跑、或没有可回退的提交时 409。规则落盘但清单没写成时报失败，下一趟把这些文件当作无主文件跳过。

## 控制台页面

`web/src/views/Rules.tsx`。页头两条状态灯（节点上报状态、节点同步汇总），工具栏按种类、来源（全部 / 内置 / 本实例 / 执行者生成）与关键词过滤，列表每页 100 条。每行带节点的生效状态徽章（已生效、等节点空闲、失败、节点未上报）、覆盖内置与已转正徽章，行尾可展开逐节点的同步状态。

页面每 3 秒轮询一次 `/api/rules/status`，节点的 `updated_at` 变了才重读列表。右栏依次是新增 / 编辑表单、详情抽屉（删除、转正、编辑、另存为本实例规则）、上传面板、按路径导入面板与规则源面板。

## 上限与边界

- 单个规则文件 16 MiB，压缩包 64 MiB，解压后总量 256 MiB、20000 个条目；超限与截断的压缩包一并拒绝。
- 扩展名按种类白名单（`.yaml`、`.yml`、`.txt`、`.rule`），列表、读正文、导入与上传走同一判定。
- 路径必须是库内相对路径、以十二个种类目录之一开头、符合该种类布局与扩展名；压缩包条目拒绝绝对路径、反斜杠与点文件。
- 库里所有原子写入的修改时间都前推一秒；`.node/` 控制台只读；按次使用的种类读与删仍接受（清理旧文件），写拒绝。
- 规则库不属于任何项目：项目导出只打包案例目录与账本，不含规则库。执行者的本轮指派不带规则清单，实例规则经节点的默认规则集到达。

## 已知限制

- 规则只到达本机节点：控制面到远端节点的镜像推送没有组装，`/api/rules/status` 里注册节点的同步记录因此恒为 `unreported`。
- 内置规则只有指纹与 POC 能读正文，其余种类只有名字与条数。
- 按次使用的四种（端口表、workflow、zombie 规则、zombie 口令）不能入库。
