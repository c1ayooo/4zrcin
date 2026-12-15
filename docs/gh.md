# GitHub 情报

GitHub 情报是**实例级**监控：它在项目之外巡检公开代码、仓库、提交、议题和用户，把命中保存成**线索**。线索不是事实，不进项目账本、不生成证据、不参与指挥官决策；操作员在全局页 `/g/?view=github` 看过并接受之后，才由人决定是否把其中的内容带进某个项目。实现分两层：`4zops/github` 提供检索、规则、令牌池、隔离与审计门；本仓的 `internal/ghmonitor` 负责实例级巡检、线索账与编排，`cmd/zrcin/github_api.go` 挂 `/api/github/*`，通知走 `docs/notify.md` 的 `github_finding` 事件。

## 数据目录

| 路径 | 内容 | 权限 |
| --- | --- | --- |
| `<data>/github-monitor.json` | 总开关、周期、代理、查询列表 | 0600 |
| `<data>/github/tokens.json` | `{"tokens":[{"label":"ci-1","value":"ghp_…"}]}`，凭据明文 | 0600 |
| `<data>/github/rules.json` | 可编辑的检测规则表：`{"version":1,"builtin_hash":"…","rules":[{"id","name","category","severity","pattern","entropy","enabled"}]}` | 0600 |
| `<data>/github/state.json` | `github.State`：每查询的基线、最后巡检、错误与已见键 | 0600 |
| `<data>/github/findings.jsonl` | 追加式线索账：finding / status / audit 三类行 | 0600 |
| `<data>/github/quarantine/<sha>/` | `quarantine.Store` 按内容 SHA-256 存第三方文件 | 0700 |
| `<data>/github/audit/<sha>.json` | 审计结论缓存；`audit.Runner` 的报告目录也在 `audit/` 下 | 缓存 0600，目录 0700 |

所有写入都走临时文件 + rename；损坏的 `state.json` 保留在磁盘上，服务报告错误并暂停自动巡检，不会静默清空。令牌文件是凭据文件，备份、导出数据目录时按凭据对待。

## 配置与查询

`github-monitor.json` 默认 `enabled=false`、`interval_minutes=60`、`queries=[]`。周期必须是 5..1440 分钟；最多 20 条查询；每条查询的 `name` 非空，`syntax` 不能超过 256 字节且不能有换行或 NUL，`kind` 是 `code`、`repositories`、`commits`、`issues`、`users` 之一，`limit` 在 1..100 之间。保存立即生效，下一次 tick 就按新配置跑，不需要重启；`proxy` 留在文件里给需要代理出网的部署，控制台不编辑它。

`syntax` 原样交给 GitHub Search API，是 GitHub 原生查询语法（例如 `org:acme "api_key"`、`repo:owner/name ghp_`），本系统不另造查询语言。GitHub code search 只索引默认分支、小于 384 KB 的文件，且每个文件最多返回前 5 处命中；code search 单次结果总量上限 1000。每趟只取一页，页大小由查询的 `limit` 决定，因此更多结果要靠收窄语法而不是翻页。

代码命中的正文来自搜索返回的 `text_matches` 片段（请求带 `text-match` 媒体类型）。按路径命中的语法（例如 `filename:.env`）没有片段，巡检会按仓库/路径取回文件再按行匹配，每趟最多读 50 个；读失败或超出预算的命中按「没有文本」跳过，不会让一个文件拖垮整趟。取回内容只用于规则匹配与线索片段，交给模型或写进报告仍须过审计门。

自动巡检每 30 秒检查一次是否到期，单飞：同一实例同一时刻只有一趟。`RunNow` 立即发起一趟，已在跑时返回 false；`Cancel` 取消当前趟。总开关只挡自动巡检，手动「立即巡检」仍可跑。

## 基线、去重与线索账

每查询第一次巡检是基线：把当时命中的去重键记入 `State.Queries[id].Seen`，不产生推送。之后只把没见过的新键写成 `status=new` 的线索。「重置基线」把指定查询（留空=全部）的 `Baseline` 置回 false 并清空 `LastError`，下一趟重建基线、不推送；**不会删除已见键**，所以旧的命中不会被重新报出来。

去重键来自 `4zops/github`：

- code：仓库 ID + 路径 + SHA + 规则 ID；
- commits：仓库 ID + SHA + 规则 ID；
- repositories：仓库 ID（没有则用仓库名）；
- issues / users：结果 URL（没有则用仓库 + 标题）。
- 基线时 code / commits 为每个命中的规则各记一键，其它类型每结果记一键。单查询的已见集合上限 10 万，按最后确认时间淘汰最旧的。

`findings.jsonl` 追加三类行：`finding` 是完整快照，`status` 与 `audit` 是按线索 ID 的补丁。读取时按 ID 折叠：重复出现的 finding 保留最早的 `FirstSeen`，状态与审计取最新补丁，按 `FirstSeen` 倒序返回；过滤维度是 `category`、`state`、`query`、`q`，默认 100 条、上限 500 条。`total` 是过滤后的总数，不含分页截断。文件超过 5 万行时压缩重写，只保留最近 2 万条折叠后的记录以及压缩期间新追加的行。

类别是闭集：`credential`（凭据）、`asset`（用户/资产）、`keyword`（其它关键词）。规则按行匹配，携带规则名、级别、原值、行文本与行号。命中原值在列表 DTO 与通知细节里按契约保留，列表页不渲染它，复制或解析连接候选时才会读取。

## 检测规则

内置规则是 `4zops/github/rules.json`，摘自 gitleaks（MIT）并改写，覆盖云厂商密钥、LLM/推理平台密钥、代码托管与 CI 令牌、支付与消息凭据、授权头、私钥、JWT、带口令的连接串等。实例第一次启动时把这套规则整份复制到 `<data>/github/rules.json`，`builtin_hash` 记录种子来自哪一版内置集；之后巡检只读这份副本。因此每条规则都能在控制台看到并编辑：改正则、改名称/类别/级别/熵阈值、逐条启停、新增自定义规则或删除规则，保存立即作用于下一趟巡检。规则 ID 是标识，编辑时不可改；新建时必须以小写字母或数字开头、最长 64，且不能与已有 ID 重复。

保存前会校验：正则必须能被 Go RE2 编译、不能超过 4096 字节、不能含 NUL，熵阈值在 0..8，类别与级别是闭集内的值。`POST /api/github/rules/test` 用草稿正则跑一段操作员给的文本并返回命中（含行号与命中片段），不落盘、不编译进巡检。关闭全部规则不会报错，但巡检将不再产出任何线索。

二进制的内置规则集升级后，副本的 `builtin_hash` 与当前内置集不一致，控制台提示「同步内置新增」；同步只补缺失的 ID，保留操作员改过的条目与顺序（新增的排在末尾）。「恢复内置」用内置集整份覆盖副本，新增、修改与停用都会丢弃，控制台先确认再调用。副本损坏时服务照常启动，但规则接口与巡检都报错并暂停该趟，不会静默改用内置集。

## 令牌池

令牌从 `tokens.json` 重读：每趟巡检开始时重读一次，手动审计也用当前文件。空文件没有可用令牌，巡检记错并停止该趟；HTTP 401 把令牌标为失效，403/429 按 `Retry-After` 冷却，池在所有令牌都不可用时拒绝请求。接口只返回 `label`、`masked`（`github.MaskToken`：前 4 位 + `…` + 后 4 位，短值整体掩码）、`state`（`active`、`cooling`、`invalid`）和 `last_used`；原值不进响应或日志。保存是 `add` / `remove` 增量：先删后加，因此同一标签可以换值；重复标签、空标签/令牌、带换行的标签都返回 400。

## 审计门

审计只回答一个问题：第三方代码/文档是否包含针对操作员的反制特征。提示词固定写在 `audit` 包中，报告正文不能改写它。流程是：按线索的仓库/路径/ref 取回文件 → 按内容 SHA-256 存进隔离区 → 调审计程序 → 把结论写回线索。审计程序是 `cyber-audit`，参数只有两样：固定路径的审计文档（`<data>/host/config/audit.yaml`，含模型连接、窗口与输出上限）和实例的 harness 数据目录。会话里的工具在 scan 启动时读一次这组参数，之后每次审计读到的都是当前模型，因为保存设置和账号链切换都会重写这份文档。服务端上限 180 秒。

结论三级：`safe`、`suspicious`、`dangerous`。进程失败、超时、没有报告或报告不可读一律 `dangerous`（fail closed），不以「没有发现」冒充安全。结论缓存在 `<data>/github/audit/<sha>.json`，有效期 7 天；只有带真实报告目录的结论会缓存。控制台的审计接口同步返回 `level`、`summary`、`report`。

## 通知

每条 `status=new` 且所属查询勾选了 `notify` 的线索推送一条 `github_finding`（实例级事件，`project_id` 为空）；基线趟没有新线索，不推送。未勾选的线索仍然入库，只是不推送。通知引擎未初始化时只跳过推送，不影响线索落库。

`notify.Snapshot`：标题是 `repo · path`，摘要是 `规则名 · 第 N 行`，`ref_id` 是线索 ID，`severity` 是线索级别。`Details` 键固定且按此顺序：`category`、`rule`、`severity`、`repo`、`path`、`commit`（线索 SHA）、`url`、`snippet`（`Context` 截断 500 字节）、`secret`（原值）、`audit`（初始为空）。通道通过 `details` 勾选要带哪些字段，见 `docs/notify.md`。

## 接口

全部挂在控制台鉴权之后，错误一律中文说明；未知查询/线索回 404，令牌原值不进响应。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/github/meta` | 开关/周期/运行状态、统计、类别与状态枚举、查询列表、令牌掩码列表 |
| PUT | `/api/github/settings` | `{enabled, interval_minutes}` |
| GET / POST | `/api/github/queries` | 查询列表 / 新建（201） |
| PUT / DELETE | `/api/github/queries/{id}` | 更新 / 删除查询 |
| POST | `/api/github/run` | 立即巡检（202；已在跑 409） |
| POST | `/api/github/run/cancel` | 取消当前巡检（202） |
| GET | `/api/github/findings` | `category`、`state`、`query`、`q`、`limit` 过滤；返回 `{findings,total}` |
| POST | `/api/github/findings/{id}` | `{status:"new"\|"accepted"\|"false_positive"}` |
| POST | `/api/github/findings/{id}/audit` | 同步审计，返回 `{level,summary,report}` |
| GET | `/api/github/findings/{id}/connection-candidates` | 从命中片段解析连接候选，返回 `{candidates}`；不写台账，no-store |
| POST | `/api/github/baseline/reset` | `{query_id?}`；留空=全部 |
| GET / PUT | `/api/github/tokens` | 掩码列表 / `{add:[{label,token}],remove:[label]}` |
| GET / POST | `/api/github/rules` | 规则列表（含 `builtin`、`builtin_changed`）/ 新建规则（201） |
| PUT / DELETE | `/api/github/rules/{id}` | 更新 / 删除规则；更新省略 `enabled` 时保持原开关 |
| PUT | `/api/github/rules/{id}/enabled` | `{enabled:bool}` 单条启停 |
| POST | `/api/github/rules/test` | `{pattern,entropy,text}`，返回 `{hits}`；只试跑不保存 |
| POST | `/api/github/rules/restore` | 用内置规则整份覆盖 |
| POST | `/api/github/rules/sync` | 补入缺失的内置规则，返回 `{added}` |

查询与 meta 的查询项形状是 `{id,name,syntax,kind,limit,notify,baseline,last_run,last_error,hits}`；其中 `hits` 是已见键数量，不是线索数。线索项形状是 `{id,query_id,kind,category,rule_id,rule_name,severity,repo,path,ref,sha,url,secret,context,line,first_seen,last_seen,status,audit_level,audit_summary,audit_report}`。

连接候选项是 `{finding_id,rule_id,repo,path,line,kind,host,port,username,auth,database,fingerprint,allow_write,tls,credential}`；`credential` 只在操作员确认表单里短暂停留，候选接口本身 no-store、不写任何台账。控制台的「登记为连接」先解析候选，操作员选项目并确认后调用所选项目的操作员面 `POST /p/<项目>/api/ops/connections`；线索不会自动落地为连接，也不绕过项目台账的封存与审计。

规则项形状是 `{id,name,category,severity,pattern,entropy,enabled,builtin}`；`builtin` 只表示这个 ID 属于内置集，内置规则与自定义规则的编辑权限相同。

## 已知限制

- 审计门只管走 `github_file` 工具和控制台审计按钮的取回路径。执行者在 shell 里用 `curl` 自取仓库内容，审计门拦不住；这不是范围红线，需要靠操作员配置和事后核对。
- 审计是一次模型判断，不是沙箱。它只决定正文是否交给模型/操作员，不清理远端仓库，也不保证漏报为零。
- `tokens.json` 是凭据文件：明文落盘、备份与导出都要按凭据对待。身份证实只在文件里，接口绝不再回原值。
- GitHub code search 的索引与结果上限（默认分支、<384 KB、每文件前 5 处、总量 1000）来自 GitHub 自身；本系统无法绕过。
- 审计缓存按内容 SHA 复用 7 天；同一内容换仓库路径仍命中同一份结论，因为审计问题是关于内容而非来源。
