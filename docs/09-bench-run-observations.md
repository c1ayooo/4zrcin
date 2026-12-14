# TSecBench 跑分运行观测

本文记录 2026-12-13 一次真实跑分运行中，对本轮新搬机制的行为观测。**只写观测到的事实**；未触发的机制单列，不写成"已验证"。

- 项目：`p-7tp5xl`（TSecBench 跑分 2026-12-13）
- 实例：pid 3024997，`bin/zrcin` 为 2026-12-13 08:26 构建（含第一至第四批搬运）
- 靶场：TSecBench，50+ 题，总分 23000；VPN `tun0 10.254.0.36`，预检 `status:ok`
- 观测手段：`GET /p/<id>/api/board`、`/api/runs`、`/api/runs/<id>/events`、`/api/coverage`，以及 `zrcin.log`

## 1. 时间线

| 时间 | 事件 |
|---|---|
| 09:22:44 | 项目创建（`start=true`，`max_runs=3`），初始回填 0 条事实 |
| 09:22:47 | 指挥官第一轮起跑（`r_csek2rw`） |
| 09:25 前后 | 指挥官自行调用跑分接口启动 3 道题：b-02（`10.0.186.0:80`）、b-01、a-10 |
| 09:27 前后 | 登记并派发 3 条意图，各自带 `eval` 与 `eval_rounds`、`interest_entity_refs` |
| 09:30 前后 | a-10 取得 flag，**由指挥官提交成功**（`correct=true`，500 分），该意图被 park |
| 之后 | 指挥官再起 b-03（`10.0.186.2:80`）并派发第 4 条意图 |

## 2. 已验证工作正常的机制

**同实体协调（`board.coordination`）。** 4 条意图的 `interest_entity_refs` 各自指向一个容器，协调投影按实体聚合出 `entity_total=4`、每个实体 `running=1` 且 `running_intents` 列出对应意图 id；`running_without_entity=0`（没有从标题猜实体）；`unreconciled=0`。运行中一度出现的 `running=None` 是观测脚本用错字段名（实际字段是 `running` / `running_intents`），不是投影问题。

**热事实（`board.hot_facts`）。** 事实入账后出现 2 条供料清单。

**覆盖投影（`GET /api/coverage`）。** 返回 `cells` / `blind_spots` / `unattributed` / `tested` / `untested` / `hosts` / `has_more` / `note`，并带语义说明。真实数据下产出 1 个 cell：`10.0.186.2|endpoint|/purchase`，`tested=false`、`condition_known=false`。

**未落账提示（`api/ledger_nudge.go`）。** 09:40:14 触发，正是设计的行为：

| run | 工具结果数 | `last_fact_at` | `ledger_nudge_at` |
|---|---|---|---|
| `r_c5sfi7a` | 46 | 无 | 09:40:14 |
| `r_khhfusj` | 73 | 无 | 09:40:14 |
| `r_fo5lfyj` | 84 | 09:41:01 | 无（刚写了事实，时钟前移，正确地不提示） |

两条无事实的 run 起跑于 09:24:47，阈值是 `--idle-timeout`（默认 30 分钟）的一半即 15 分钟，触发时刻吻合。提示后事实数从 4 涨到 7。`MarkLedgerNudge` 只在 `sendOutgoing` 成功后落字段，所以字段存在即投递成功；成功路径不打日志，日志里搜不到 `ledger-nudge` 是预期的。

**登记去重与派发。** 4 条意图标题/目标各不相同，未出现 `duplicate_direction`；派发走同一准入路径。

## 3. 尚未触发的机制（不算验证）

| 机制 | 现状 | 原因 |
|---|---|---|
| 评估停手线（`internal/evalstop`） | 无任何 `eval_*` 事件 | 唯一结束的执行者 run 是**被指挥官 park 掉的**（`cancel_cause=park`），执行者没有自然停手，评估循环因此没跑；其余 run 仍在跑 |
| 未落账提示（`api/ledger_nudge.go`） | **已触发，见 §2** | — |
| 缺口观测（`board/gaps.go` 的观测时钟） | 日志无 `gaps:` | 观测时钟 45 秒触发、3 分钟冷却，需有开放目标 |
| 子会话观察与回收（`aopexec/children.go` / `session_children.go` / `api/observation.go`） | 未见 subagent 调用 | 执行者未使用原生 `subagent` |
| 结构化声明通道（`POST /api/declarations`） | 未使用 | 执行者走 `facts.jsonl` |

## 4. 观测到的问题与风险

### 4.1 覆盖投影的 cell 全部未测（两个原因，第二个正在挡住闭环）

`/api/coverage` 产出 19 个 cell，`tested` 全为 false，没有任何 cell 带观察。判定一条观察成立要同时满足三条：恰好一份被引原件、`result` 非空、`claim_form` 非 `hypothesis`。这轮先后卡在两条上。

**第一条已修并生效**：执行者提示词原先从不教 `result:*` 标签，13 条事实没有一条带它，残差段恒为「什么都没测」。约定早就在 `internal/model/attempt.go`（`TagAttempt`、`ResultBlocked/Denied/NotFound`）里。现在提示词「事实写入」节写明结果标签契约、`applies_to` 的作用域语义、死路约定与「没有可复核原件的断言不计入覆盖」，由 `internal/api/prompt_coverage_contract_test.go` 钉住。重启后带 `result:*` 的事实已从 0 涨到 14 条。

**第二条仍在挡住闭环**：带 `result:*` 的事实里 12 条各引用两份以上原件，被记 `unattributed`，对应 cell 保持未测。严格归属规则按设计不放宽——一份观察挂多份原件时，任何读法都还原不出哪份原件支持哪个条件。提示词原先没写这条归属口径，执行者照常把一次交互拆成多份证据文件挂上去；现已照 saker `internal/api/prompt.go:1303-1304` 搬入归属口径与 `generalization` 的附加条件（去掉 saker 的「回执」，`selector` 译为「作用域」），10:38 重启后进入任务书。效果尚未显现：10:27–10:39 连续五次采样覆盖停在 19/0/12 不动，那批事实仍是旧口径写的。

后果仍在：面板会显示「已发现 N 项、0 项有结果」，而评估停手线同时认为「有进展」。两条口径各自成立，界面必须如实呈现未知，不能让读者把未测当成没做。

### 4.2 事件接口分页有硬上限

`GET /api/runs/<id>/events?limit=20000` 实际只返回 200 条，而 run 的事件总数已达 18789。观测时不能假设能一次拉全历史；要看趋势只能靠多次分页或看聚合字段。

### 4.3 运行中 run 的 `tokens` 字段为空

`GET /api/runs` 里运行中的 run `tokens` 为空，但 `usage.total_tokens` 有值（观测到 1.1M / 2.1M / 186K）。`tokens` 是旧扁平字段，运行期不写，只有结算时落。**读数要用 `usage.total_tokens`**，否则会把运行中的消耗读成 0。

### 4.3 启动参数缺 `--timeout`

实例以 `--addr` + `--data` 启动，**没有 `--timeout`**（启动日志有警告：「未配置 --timeout：单 run 无硬超时，超时收尾窗口不会生效」）。后果是单 run 没有墙钟上限，只靠 `--idle-timeout`（默认 30 分钟无事件）兜底；评估停手线的累计墙钟预算也因此没有上限可依。

`--idle-timeout` 默认 30 分钟是有的，所以未落账提示与静默看门狗都正常工作（见 §2）。

### 4.5 token 消耗偏高

`r_khhfusj` 4 次请求累计 2.1M input tokens（约 50 万/请求），`r_c5sfi7a` 32 次请求 1.1M。上下文重发成本明显，值得在后续运行里观察是否需要更激进的上下文压缩或态势瘦身。

### 4.4 指挥官承担了提交动作

a-10 的 flag 由执行者取得、**由指挥官提交**（`exit_reason` 原文：flag 已由执行者取得并经指挥官提交成功）。这符合"执行者不写平台外部状态、指挥官按接口提交"的分层，但意味着每拿一个 flag 都要一轮指挥官；多 flag 的题（b-02 有 6 个）成本会放大。

### 4.6 收敛段仍无样本：执行者 run 都是被 park 掉的

到 10:40 为止，41 条 run 里 `eval_pass` 非空的为 0 条，`eval_*` 事件 0 条，`cancel_cause=park` 累计 6 次。评估循环只在执行者**自然停手**后跑；被指挥官 park 的 run 直接跳过评估，所以 `internal/evalstop` 的三条停手线（连续无验收证据、轮数上限、评估器报错）至今一条都没被观测到。带 `--timeout 60m` 之后单 run 有墙钟上限，但只要执行者不自己停手，这条路径还是走不到。

### 4.7 上下文压缩一次都没触发

10:38 重启后的日志里没有 `compact` 记录。harness 的自动压缩按 `contextWindow - reserve` 触发（默认 reserve 16384、keepRecent 20000，见 `../cyber-harness/agent/defaults.go:10-11`），当前单 run 的上下文还没顶到窗口上限。`internal/` 与 `cmd/` 没有覆盖 `Compaction`/`TokenBudget`/`ContextWindow`，用的是 harness 默认值，也没有累计 token 预算。

## 5. 待观察

- 执行者自然停手后，评估循环与 `eval_stop` 是否按预期落 run 行与意图回退。
- 事实停止增长时，未落账提示是否只发一次、子会话活跃时是否顺延。
- 提示词带上结果标签契约后，`/api/coverage` 是否出现 `tested=true` 的 cell（残差段闭合）——目前卡在多原件归属上。
- 归属口径（saker 写法）进入任务书后，`unattributed` 是否从 12 条下降、新事实是否改成一条观察一份原件；规则本身不放宽。
- 结构化声明通道在执行者改用工具调用提交后的表现（需 `CYBER_INVOCATION_*` 已在工具环境里生效）。
