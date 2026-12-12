# 单节点蜂群：多 run 并行（A 方案）

本文只写当前实现：单节点、SQLite 不变、不使用 harness 子会话（B 方案），让多个独立意图 run 围着一份账本自己找活。跨节点、PostgreSQL、IOA 广播都不在范围内。

## 1. 范围

- **单位**：一个意图 run 是一个 worker，run 之间不共享会话，只共享账本。
- **规模**：并发由项目 `max_runs` 与实例 `max_workers` 决定（建议起步 6 / 12）。
- **不引入**：新的调度器、新的存储、新的实体、harness 改动、子会话。
- **判断归模型**：热度和唤醒只是读模型里的排序与提示，不设阈值闸门，也不改意图状态。

## 2. 与 Pentest-Swarm-AI 的对应

| Pentest-Swarm | 本实现 |
| --- | --- |
| 共享黑板（pgvector findings） | 账本：`Fact`/`Evidence`/`Intent`，SQLite 不变 |
| 信息素权重 | `FrontierItem.Heat`，读时派生 |
| 半衰期衰减 | `0.5^(age/halfLife)`，按事实类型取表 |
| trigger predicate | `FrontierItem.WokenBy`：意图声明的实体/来源命中新事实 |
| 涌现 | 高热未消费事实 → 指挥官提示词 → 新意图 → run → 新事实 |
| 去中心化调度 | 执行者 `POST /api/intents/next` 原子领活，CAS 认领 |
| 指挥官广播 | 指挥官提示词里的 `frontier` 与 `hot_facts`，不逐条指派 |
| VERIFIED | 可验证证据参与热度乘数 |
| 3–5 个 node | `max_runs` 个 run |
| 规划者 | 独立 planner 角色：一次模型调用，只读账本产出意图（§4.4） |

不照搬：固定专家角色、pgvector/Redis、自动轮询派发。

## 3. 读模型

### 3.1 事实吸引力

`internal/board/heat.go` 对一条事实算一个 0–1 之间的吸引力：

```
t = ObservedAt，空则 CreatedAt
decay = 0.5 ^ (age / halfLife)
attraction = decay × (1 + 0.5×可验证证据数 + 0.25×未验证证据数)
```

- `halfLife` 按 `ClaimForm` 优先、再按 `Kind`：假设类 30 分钟、泛化类 24 小时、观察类按类型 6–24 小时。
- 已撤回的事实不算；假设类再乘 0.3，避免猜测占住队列；没有 `ClaimForm` 的旧推断行（`declared_confidence=inferred`）乘 0.6，避免它只靠更新就压过观察。
- 可验证指 `store.EvidenceVerifiable`（摘要合法），与证据页的判定同源。

### 3.2 意图热度

对每条 pending 意图：

```
score = 挂载事实均值
      + 0.5 × 参考事实均值
      + 0.4 × min(3, WokenBy 条数)
      − 1.0 × 缺失或撤回的挂载事实数
      − 0.5 × premise_changed
      − 0.6 × min(2, 共享前提的其它 open 意图数)
      − 最近一次失败且未产出事实的惩罚（2 小时半衰，最多 0.8）
```

结果保留两位小数，并写进 `Heat.Why`（例如 `挂载 2 条事实，均值 0.71`、`被 2 条新事实唤醒`、`与 2 条意图共享前提`）。`Why` 是给模型和操作员看的解释，不参与计算。

`FrontierItem` 新增：

```go
Heat          *Heat   `json:"heat,omitempty"`
WokenBy       []string `json:"woken_by,omitempty"`
SharedPremise []string `json:"shared_premise,omitempty"`
```

`Build` 先收集**全部** pending 意图，算完热度后按 `Score` 降序排序，再截断到 `limit`。原实现边遍历边截断，会让早期高价值意图沉底。

### 3.3 唤醒与共享前提

- `WokenBy`：意图创建之后出现、且满足任一条件的事实（最多 3 条，按吸引力降序）：
  - 命中 `interest_entity_refs`；
  - 与挂载/参考事实共享 `entity_ref`。
  已经挂载或引用的事实不算唤醒。
- `SharedPremise`：与其它未停止 pending 意图共享 `from_fact_ids` 的意图 id（最多 3 条）。
- 两者都是判断输入：不阻塞派发，只在热度里体现，并在提示词/控制台可见。

### 3.4 热事实

`View` 新增 `HotFacts []FactHeat`（最多 10 条）：

```go
type FactHeat struct {
    ID         string   `json:"id"`
    Kind       string   `json:"kind"`
    Title      string   `json:"title"`
    Score      float64  `json:"score"`
    Consumers  int      `json:"consumers"`
    Unconsumed bool     `json:"unconsumed"`
}
```

- `Consumers`：有多少 pending/running/waiting 意图挂载、引用或按实体兴趣命中它。
- 只列未撤回、非 note、非假设的事实；`Unconsumed` 是供料信号，不是要求。
- 执行者读不到 `hot_facts`（`ForSession` 清空），指挥官提示词里保留并裁剪标题。

### 3.5 不落库

热度、唤醒、热事实都在 `BuildFromDB` 读时计算：

- 不新增表、不改 SQLite 格式、不需要迁移；
- 不进 `Digest`/`ContentHash`，时间流逝不会反复唤醒指挥官；
- 重启后按当前账本重算，不产生需要清理的历史。

## 4. 派发

### 4.1 领活接口

参与者面新增：

```
POST /agent/<project>/api/intents/next
{"skills":["web"], "node":"", "exclude":["in_x"]}
```

- 候选：pending、无停止字段、`board.IndependentFor` 为真；按热度降序。
- 过滤：`skills` 取交集；`node` 精确匹配（空不过滤）；`exclude` 跳过。
- 认领：逐个调用现有 `StartRun`（CAS）。被别的 worker 抢先的候选跳过，继续下一条。
- 回执：
  - `202 {"run_id","intent_id","heat","dispatched_by"}`；
  - `409 {"code":"no_work"}`：没有可领的候选；
  - `409 {"code":"capacity","scope","limit"}`：并发已满；
  - `401`：没有本轮协作身份。
- run 行 `dispatched_by` 记参与者身份，与显式派发同一来源字段。

不新增锁、不新增状态、不做轮询调度器：空槽不会自己起活，领活是执行者的一次显式调用。

### 4.2 执行者收尾

执行者完成当前意图后，若还有空闲槽：

```
循环 POST /api/intents/next（exclude 本意图）
  202 → 已领到，本轮结束（新 run 会自己继续）
  409 no_work → 没有可领的，结束
  409 capacity → 槽位已满，结束
```

每个新 run 收尾再照做，形成自增殖；广度由 `max_runs` 和待派发意图数量共同决定。

### 4.3 重复意图

登记时若已存在未停止的 pending 意图满足：

- 归一化标题相同（小写、折叠空白），且
- `from_fact_ids` 集合相同，且
- `interest_entity_refs` 集合相同，

返回 `409 {"code":"duplicate_direction","existing":"in_x"}`。兴趣实体是意图的一部分：同一标题、同样挂载事实但指向不同实体，是两个不同的首触，不是重复。不静默合并：改写/并入由指挥官或操作员决定。

### 4.4 规划者

执行者没空登记、指挥官又不常醒时，一个长 run 会占着 3 个槽里的 1 个把其余空到收尾。规划者是补这一段的独立角色（`internal/planner`），它不执行、不碰目标、不写事实：

- **场景无关**：规划者本身不区分 CTF、渗透还是审计——项目三份文档与账本事实决定它产出什么。CTF 项目里拆出的是「拿下某题 flag」，渗透项目里拆出的就是「验证某接口未授权并取证」；角色里没有解题或打法的硬编码。
- **输入**：项目三份文档（`CommanderDocs`）、开放目标、非 done 意图、账本事实（默认 40 条）、并发上限/在跑/空槽。
- **输出**：一个 JSON 对象，`proposals` 每条含标题、说明、可选验收 `eval` 与 `from_fact_ids`。
- **判定**：模型自己决定拆几条；上限是空槽数，没有固定配额。账本无法兑现的提案整条丢弃并记原因：缺标题/说明、引用不存在或已撤回的事实、与在办或在排队意图标题重复、超出空槽。
- **落地**：登记为 pending 意图（`created_by=planner`）；`dispatch=true` 时按同一准入与上限逐个 `StartRun`，run 行 `dispatched_by=planner`。登记本身仍不是派发决定。`dispatch=true` 但没有空槽或项目已暂停时直接拒绝（409），不登记：留在待派发的提案会挡住后续每一轮自动规划。
- **触发**：`pump()` 结算后，以及项目生命周期内每 45 秒一次的 `PlannerTick`。条件：有开放目标、有空槽、没有待派发方向（不插队）、距上次规划超过 3 分钟、单飞。
- **没有事实时**：只能规划“侦察并把现场落成事实”这一类意图，不编造事实 id。
- **接口**：`POST /api/planner/plan`，body 可选 `{"dispatch":true}`；响应带 `intents`/`dropped`/`reason`/`model`/`tokens`。
- **可见性**：`GET /api/board` 的 `planner` 字段给出最近一轮——触发来源（`auto`/`operator`）、`reason`、登记的意图引用（含 run id）、`dropped` 及原因、`model`/`tokens`、失败原因；未规划过时 `at` 为空。`planner_history` 是同一份数据的倒序全量（最近 50 轮，`planner` 即 `history[0]`），来自每轮追加一行到项目目录的 `planner-rounds.jsonl`，进程启动时回读；因此重启不会把上一轮抹成「未规划」，更早的拒绝原因也还能读。图谱页在指挥官卡下方渲染这张卡；会话页左栏是同形入口，选中后右栏读最近一轮并列出更早的轮次，两处共用 `PlannerRoundBody`。

## 5. 控制台

- `Overview` 的 frontier 按服务端热度顺序展示，行内显示热度值与 `why` tooltip。
- `woken_by` 非空显示"被新事实唤醒"标记；`shared_premise` 非空显示"共享前提"标记。
- 保留已有的"派发所选 N"批量显式派发；不新增自动派发开关。
- `hot_facts` 只在指挥官提示词里出现；控制台不新开页面，操作员需要时按 id 用事实接口读取。

## 6. 配置

- `max_runs`（项目）：建议 6，按模型与工具压测调整。
- `max_workers`（实例）：建议 12，作为硬顶。
- 每个意图可用 `max_turns` 控成本；蜂群不改变单 run 的任务书与验收口径。

## 7. 测试与验收

- `internal/board/heat_test.go`
  - 同一事实 1h/6h/24h 吸引力递减；
  - 证据加权、假设类沉底、撤回归零；
  - 失败且无事实的意图扣分；
  - 排序后截断仍保留早期高热意图；
  - 新字段不改变 `Digest`。
- `internal/board/next_test.go`
  - 取热度最高的独立意图；
  - 跳过已停止、非独立、`exclude` 命中；
  - `skills`/`node` 过滤。
- `internal/api/agent_next_test.go`
  - 两个并发 `/next` 只有一个 202；
  - 满槽返回 `capacity`；
  - `dispatched_by` 是参与者身份；
  - 无候选返回 `no_work`。
- `internal/api/intent_duplicate_test.go`
  - 同前提同标题 409；不同前提放行。
- web：frontier 标记与批量派发不回归。

行为验收用真实 6 run 对比改造前后：忙时只有 1 个 run 的占比、空槽且有积压的秒数、事实入账到被消费的延迟、重复意图率、`/next` 的 `no_work` 比例。

## 8. 不做的

- 不做 B（run 内 subagent 扇出），不改 harness。
- 不换 PostgreSQL，不改 SQLite 表结构。
- 不对已有 pending 意图做自动轮询派发，不给指挥官设派满配额；规划者只登记并起跑自己这一轮的提案。
- 不用热度做准入闸门：低热度意图仍可被显式派发。

## 9. 实施清单

| 文件 | 改动 |
| --- | --- |
| `internal/board/heat.go` | 新增吸引力、半衰期、意图热度、唤醒、热事实 |
| `internal/board/board.go` | `FrontierItem` 新字段、`View.HotFacts`、排序截断 |
| `internal/board/next.go` | `Next` + 过滤与排序复用 |
| `internal/board/*_test.go` | 热度、排序、领活候选 |
| `internal/api/agent_dispatch.go` | `agentNextIntent` |
| `internal/api/agent.go` | 注册 `POST /api/intents/next` |
| `internal/api/api.go` | 登记去重 |
| `internal/api/agent_next_test.go`、`internal/api/intent_duplicate_test.go` | 领活与去重的复现测试 |
| `internal/skills/assets/commander/SKILL.md` | 热度/热事实读法 |
| `internal/skills/assets/collaborate/SKILL.md` | 收尾领活循环 |
| `web/src/lib/types.ts`、`Overview.tsx`、`format.ts` | 热度与标记 |
