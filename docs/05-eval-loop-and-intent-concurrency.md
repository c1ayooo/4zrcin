# 评估闭环与意图并发：现状核对与改造方案

本文记录一次核对及其结论：harness 两层循环各对应卡尔曼闭环的哪些要素，4zrcin 怎样接入评估循环并把裁决交回指挥官，意图并发在机制上和 bench 数据上是什么样。机制细节以[核心架构](01-architecture.md)为准，这里只写与核对有关的落点；§4 只列尚未实现的改造与待定事项。核对日期 2026-12-11。

相关：[核心架构](01-architecture.md)、[关键机制](02-key-mechanisms.md)、[工具契约与提示词](prompt-and-tool-contract.md)、[AGENTS.md](../AGENTS.md)。

## 背景

起因是一段把卡尔曼闭环对应到 harness 两层循环的说法。卡尔曼闭环的要素是：先验预测、带噪观测、残差、增益、后验修正、后验成下一轮先验、靠历史残差趋势收敛。本文逐条核对那段话，并据此回答两个问题：4zrcin 怎么接入这条闭环；意图为什么看起来串行，怎么并发。

核对范围：

- harness：`../cyber-harness` 的 master，提交 `666de5a4`，即 4zrcin `go.mod` replace 指向的检出。下文 harness 路径都相对这个目录。
- 数据：本机 bench 实例（`--data /home/c1ay/zrcin-bench/data`），2026-12-11 08:41 的只读快照。5 个有运行记录的项目，65 条意图 run，153 轮指挥官。结论只到这个范围。

## 结论

1. 那段话主体属实，有三处事实性出入。两层循环和 history 回灌确实都在上游；但代码里没有残差和增益的对应物，后验是追加而不是融合。
2. 4zrcin 已经在用评估循环，不需要再接入。裁决记在 run 行上，并经 frontier 进入指挥官每轮的输入。
3. 意图并发的机制已经具备，并发多少由计划形状决定。调度没有压活，上限也不是瓶颈；指挥官每轮输入带并发余量。

## 1. harness 两层循环的核对

### 1.1 逐条核对

| 说法 | 判定 | 依据 |
| --- | --- | --- |
| `agent/loop.go:86` `for turn=1;;turn++` | 属实 | `:86` |
| 每轮先 drain inbox（`:92-110`） | 属实，行号略短 | 该块到 `:114` 结束，drain 在 `:93` |
| 执行结果经 `Feedback()` 投影成模型可见的 ToolResult（`core/tool/hooks/feedback.go:12`） | 行号对，语义偏 | 它只在出错时改结果，`err == nil` 时原样返回（`feedback.go:16-18`） |
| 再 append 回 transcript（`:547`） | 不实 | `:547` 追加的是 `executeToolCalls` 里的局部切片；写回 transcript 在 `:228` |
| 下一轮基于完整 transcript 再决策 | 基本属实 | 基于 transcript（`:126`）成立，但超阈值会压缩（`:129-136`） |
| `agent/evaluator/loop.go:64` `RunWithEval` | 属实 | `:64` |
| feedback 注入成下一轮 input（`:200`） | 属实 | `:200`；裁判调用失败时 `:156` 另有一条 |
| 把 history 回灌给裁判（`evaluator.go:50-55`、`buildProgress :186`） | 属实 | `type Round` 在 `:50-55`，`buildProgress` 在 `:186`，传参在 `loop.go:133` |
| `Continue=false` 是收敛停手 | 半对 | 它是裁判决定的停手，含义是未完成且无进展（`loop.go:170-173`） |
| 20 轮上限只是失控兜底（`:17-20`） | 属实 | `defaultRoundCeiling = 20`，触顶只告警（`:174-177`） |

### 1.2 三处更正

- **`Feedback()` 的作用。** 它把执行错误叠进结果，成功路径是恒等函数。把结果变成模型可见消息的是 `modelToolResultMessage`（`agent/loop.go:616`），它同时按 `MaxResultSize` 截断。调用点在 `agent/loop.go:607`。
- **停手出口有两条。** `Pass=true` 是达成目标（`agent/evaluator/loop.go:165`）；`Continue=false` 是未达成且无法再推进。提示词把 `continue=false` 定义为卡住、被无法解决的问题阻挡、或标准无法满足（`exts/prompt/defaults.go:187`）。按卡尔曼用语，收敛更接近 `Pass=true`。
- **两处措辞过头。** inbox 装的是 user、peer、session、system 来源的消息（`agent/inbox/message.go:14-19`），工具结果走 `agent/loop.go:228`，不经过 inbox。20 是默认值：`ParseBudget`（`agent/evaluator/budget.go`）里纯数字是硬上限，自然语言里的数字只抬不降。

### 1.3 卡尔曼要素对照

| 卡尔曼要素 | 代码里的对应 |
| --- | --- |
| 先验预测 | 内层是上一轮留下的 transcript（`agent/loop.go:126`）；外层是上一轮保存的整段会话（`agent/agent.go:278-288`） |
| 带噪观测 | 内层是工具结果（`agent/loop.go:228`）；外层是裁判的 verdict（`agent/evaluator/loop.go:123`） |
| 残差 | 没有。没有任何代码计算预测与观测之差 |
| 增益 | 没有。最接近的是 `InheritContext`：裁判按上下文占用给的布尔值，决定保留还是压缩、清空会话（`agent/evaluator/loop.go:186-197`），与残差大小无关 |
| 后验修正 | 追加而不是融合。transcript 只增不改，唯一的改写是压缩摘要 |
| 后验成下一轮先验 | 两层都有（`agent/loop.go:126`；`agent/evaluator/loop.go:103`、`:200`） |
| 靠历史残差趋势收敛 | 外层部分具备，内层没有。内层的停手条件只有：无 tool calls 且无待处理输入、`terminate`、`MaxTurns`、token 预算、出错 |

### 1.4 裁决为什么带噪

- **裁判看到的是自述。** `buildTrace`（`agent/evaluator/evaluator.go:208-241`）只列工具调用名，没有参数和返回；每条 assistant 文本裁到 200 字节，最终输出裁到 3000 字节，整体从头裁到 16000 字节。Final output 排在最后，轨迹一长就先被裁掉。这一条是按代码推出来的，没有在真实运行里复现。
- **裁判与执行者是同一个模型。** `agent/session/session.go:1380` 把 `config.Model` 同时传给裁判。`--eval-model`（`pkg/config/options.go:94`）只在配置与分发层流转。
- **裁判每轮无状态，历史被裁得很短。** 每次 `Evaluate` 是一次新的两消息调用（`evaluator.go:154-163`）。Progress 里每条往轮的 `reason` 和 `feedback` 裁到 200 字节，约 65 个汉字，换行压成空格（`evaluator.go:200-203`、`core/truncate/clip.go:10-21`），也看不到往轮的轨迹。

history 回灌有测试：`TestRunWithEvalRunsWhileEvaluatorAsksToContinue` 断言末轮提示词含往轮记录（`agent/evaluator/loop_test.go:252-256`）。`go test ./agent/evaluator -count=1` 在该检出通过。

### 1.5 归属与行号

- 两层循环和 history 回灌是上游代码：引入提交 `fff34c33` 包含在本地 `upstream/master` 引用里。fork 在这些文件上追加的是评估器用量统计和 RunGoal 装饰器。
- 文中行号按 fork 检出。在 `upstream/master` 上有几处偏移：`agent/evaluator/loop.go` 的 `:156`、`:200` 是 144、188 行，`buildProgress` 的 `:186` 是 178 行，`Feedback` 调用点的 `:607` 是 601 行，`:547` 是 542 行。

## 2. 4zrcin 侧的评估闭环

### 2.1 接线

- 4zrcin 不直接引用 harness 的 evaluator 包。验收标准作为 `AgentRunOptions` 扩展随 turn 下发（`internal/aop/client.go:531`），评估目标和节奏口径走 RunGoal 扩展（`exts/4zsession/session.go:73`）。
- harness 会话在验收标准非空时进入评估循环（`agent/session/session.go:1378`），否则直接跑普通 agent 循环（`:1390`）。评估循环是按意图选用的。
- 裁决不经返回值。会话层丢弃了它（`session.go:1386`，`result, _, err`）。4zrcin 从 `eval_end` 状态事件解码出裁决（`internal/aopexec/eval.go`），落到 run 行的 `eval_pass`、`eval_reason`、`eval_rounds`、`eval_max_rounds`（`internal/lifecycle/lifecycle.go:704-710`，字段定义在 `internal/model/model.go:1367`）。`eval_pass` 是指针，没有裁决时为 nil。

### 2.2 裁决回到指挥官

- `FrontierItem` 带 `eval_pass`、`eval_reason`、`eval_rounds`、`eval_max_rounds`（`internal/board/board.go:125`），在取最近一次 run 的 `last_stop`/`last_declared` 处一并填充（`board.go:635`）。`eval_pass` 保持指针，没有裁决时为 nil，不读成未通过。
- `ForPrompt` 经 `promptFrontier`（`board.go:428`）把 `eval_reason` 按 `PromptSummaryRunes` 裁剪后再进提示词，接口视图保留全文；裁决不进 `Digest`。
- 裁判写下的验收缺口是下一轮计划的输入，是否采信由指挥官判断。它不改变意图状态，不拦判完成，也不触发重试。

### 2.3 数据

数据取自 2026-12-11 的快照，早于裁决进 frontier：

- 58 条意图里 43 条填了验收标准。有一个项目 12 条意图都没填，评估循环一次没跑。
- 32 次带裁决的运行：28 次停在第 1 轮，2 次到第 2 轮，2 次到第 3 轮；最终未通过 3 次。
- 3 次未通过里有 1 次 run 状态是 `done`，意图现在也是 `done`（p-xup6r4，run `r_if5p4se`）。裁判第 3 轮的理由是：验收要求排除的一种请求在边缘被 WAF 拦截、从未到达应用层，属未判定；端点预算已用完，约束又禁止重试与规避，任务受外部阻塞。

## 3. 意图并发

### 3.1 机制

- **上限有三层。** 项目级 `max_runs`，`--max-runs` 默认 3，项目可覆盖（`cmd/zrcin/main.go:90`）；实例级 `--max-workers`，默认不限（`:91`）；宿主就绪检查。准入集中在 `internal/lifecycle/lifecycle.go:579`，到上限返回 409（`internal/api/api.go:1368`）。上限数的是意图 run，指挥官、复核、报告和子会话不计入。
- **并发上限在派发时读取，实例默认值可在线调整。** `maxRunsLimit`（`internal/api/api.go:1774`）每次调用现读，顺序是项目 manifest 的 `max_runs`、实例默认值、启动参数。实例默认值与 `max_workers` 存在 `settings.Runtime` 的 `max_runs`/`max_workers`（指针，nil 继承启动参数，0 = 不限），经 `/api/runtime-settings` 的 PUT 落盘后即时生效：hub 把它们包成 `Server` 的 `InstanceMaxRuns`/`InstanceMaxWorkers` 回调（`cmd/zrcin/hub.go:605`），派发时读，不需要重启。设置页「意图并发」面板两项留空表示继承。
- **并发余量进轮次提示词。** hub 把 `Lifecycle.ProjectCapacity` 接到 runner 的 `Capacity` 回调（`cmd/zrcin/hub.go:876`），每轮读一次（`internal/decider/runner.go:1539`）；`CommanderRoundPrompt` 的「本轮」段末尾输出 `并发：上限 X，在跑 Y，空闲 Z`（`internal/decider/decider.go:206`）。上限 0 写「不限」，回调没接时不出这一行。数字是现场事实，不新增派满规则。
- **调度是一个项目一个指挥官会话，一轮做一次决定。** 唤醒合并去抖，静默 3 秒，最长 15 秒（`internal/decider/runner.go:1294`）。心跳 5 分钟（`internal/decider/runner.go:224`），只在有未读变化，或运行中的意图出现新的失败、静默时才起轮（`:1181` 是 `heartbeatWorthwhile` 的判断）。
- **普通的 pending 意图没有调度器自动派发，派发始终是一次显式决定。** `pump()`（`internal/api/collab.go:134`）自动恢复被暂停或重启中断的、等待条件已满足的，以及操作员确认过、当时没空位的建议；其余要等指挥官、操作员调 `POST /api/intents/{id}/run`，或由执行者对**独立可派**的意图自行派发。独立指前提事实已落账且未撤回、不依赖运行中意图的产出、没有停止标记（`internal/board/board.go` 的 `IndependentFor`）。执行者派发与显式派发走同一条准入与上限检查，run 行 `dispatched_by` 记下派发者；依赖活产出、已停放、已停止或超出上限时返回带 `code` 的 409，交回指挥官或操作员。执行者登记新意图时以 `intent_registered` 唤醒指挥官（去抖、不强制）。frontier 每行带 `independent` 标记，控制台据此提示可并行并支持勾选批量显式派发。控制台助手建议经操作员确认即派发（[会话页](04-unified-console.md) §2）。
- **单条意图内部可以并行。** 执行者和指挥官都能用 harness 原生 `subagent` 派生子会话（`docs/01-architecture.md:137`）。子会话用量计入所属 run，不占 `max_runs`。

### 3.2 数据

| 项目 | 意图 run | 指挥官轮次 | 峰值并发 | 只有 1 个在跑的忙时 | 链式意图 | 轮次中位时长 | 轮次中位 token |
| --- | --- | --- | --- | --- | --- | --- | --- |
| p-7aqu24 | 14 | 29 | 2 | 60% | 6/11 | 37 秒 | 85.5 万 |
| p-a3dbgg | 11 | 28 | 3 | 58% | 10/12 | 47 秒 | 105.9 万 |
| p-mrc4sv | 10 | 18 | 3 | 57% | 1/7 | 38 秒 | 56.0 万 |
| p-pmttky | 26 | 65 | 3 | 48% | 23/25 | 42 秒 | 81.7 万 |
| p-xup6r4 | 4 | 13 | 2 | 94% | 1/3 | 41 秒 | 58.3 万 |

链式意图指 `from_fact_ids` 里至少有一条事实由另一个意图产出。token 是 run 行的账面值，按模型调用累加，含每步重发的上下文。口径见附录。

### 3.3 读数

- **并发跟计划形状走，不跟调度走。** p-pmttky 重启前 7 条 run，86% 的忙时只有 1 个在跑；重启后 19 条 run，74% 的忙时是 3 个在跑。实例、上限、机制都没变，变的是这一段计划里同层有多少独立意图。
- **调度没有压活。** 65 次 run 结束里，32 次结束时已有指挥官轮次在跑；其余 33 次里 28 次在 5 秒内起了下一轮。超过 5 分钟的 4 次是 1 次失败后的空闲（18 分钟）和进程重启前的 3 条取消（70 分钟）。
- **有空位且有积压的情况很少。** run 结束时账本里有已登记未派发的意图、同时有空位，剔除进程重启后共 3 次，下一条 run 分别在 30、52、72 秒后启动，约等于一个指挥官轮次。
- **串行的来源是计划本身是链。** 58 条意图里 41 条挂载了其它意图产出的事实，后一条要等前一条的 run 登记事实后才能登记。
- **每次派发要花一个指挥官轮次。** 153 轮里 106 轮没有起 run，37 轮起了 1 条，8 轮起了 2 条，2 轮起了 3 条。65 次启动里 59 次能归到轮次内，其余走恢复或操作员路径。
- **余量。** 快照取自余量进提示词之前：当时提示词里只有一句规则（`internal/decider/decider.go:439`），没有数字，指挥官只能靠 `/run` 的 409 试探。现在每轮输入带一行上限、在跑、空闲，见 §3.1。

上面是改造前的读数。当前实现增加了执行者领活（`POST /api/intents/next`，按读时热度排序、CAS 认领）、frontier 的热度/唤醒/共享前提标记、board 的 `hot_facts` 与登记去重；这些都不改并发上限和准入路径。机制见[单节点蜂群](07-single-node-swarm.md)。

## 4. 后续改造与待定

以下只列尚未实现的改造与待定事项。

### 4.1 让裁判看证据（P1，先走产品根）

- **现状。** 裁判只看工具调用名、助手文本和最终输出（§1.4）。
- **产品根做法。** 裁决已随 §2.2 进 frontier，读账本的指挥官能看到裁判理由，也能读事实和证据，由它判断。harness 裁判留在 run 内做收手检查。不动两仓契约。
- **fork 备选。** harness 没有账本，能给的只有会话内的工具结果。可以让 trace 带上工具结果里控制面回执的事实 ID 与证据引用。改动面比产品根做法大，收益不确定，排在后面。

### 4.2 裁判换独立模型（待确认）

- **现状。** 裁判与执行者是同一个模型（§1.4）。4zrcin 只记录裁判路由的哈希（`internal/executor/executor.go:122`）。
- **不是单点改动。** `--eval-model` 到达不了会话。要做需要四件事：一个新的 RunTurn 扩展载荷；`exts/4zsession` 里一个装饰器；`agent/session/session.go` 里一个登记过的 hook；4zrcin 侧下发。hook 受 `FORK.md` 每条至多 20 行的预算约束。
- **先要确认的事。** 模型路由层怎么按角色选路。4zrcin 的模型由外部网关路由，这件事没弄清之前不排期。

### 4.3 暂缓

- **历史裁剪与跨轮趋势。** 32 次带裁决的运行里只有 4 次走到第 2、3 轮，现在修 200 字节裁剪收益很低。
- **跨 run 的裁判历史。** 同一意图重试时，每次 run 的评估循环都从空历史开始。bench 里所有意图都只跑了一次，没有数据说明这是问题。

## 5. 明确不做

- 不在 4zrcin 里另写一个评估器。
- 不引入数值化的残差或增益公式。两者都是用规则替换模型判断（`AGENTS.md` §1）。
- 不做自动派发普通 pending 意图的调度器。派发仍是一次显式决定：指挥官、操作员，或执行者对独立可派意图的受限自行派发；没有轮询队列把登记自动变成运行（`AGENTS.md` §1）。
- 不给指挥官设派满配额的规则。
- 不因裁判未通过而拦截判完成或改意图状态（`AGENTS.md` §2）。

## 6. 验证

按 `docs/prompt-and-tool-contract.md` §6 的顺序。断言提示词文本不能自证有效，验收看行为。

1. **单测（已通过）。** `go build`、`go vet` 与 `go test ./internal/board ./internal/decider ./internal/settings ./internal/api ./internal/lifecycle ./cmd/zrcin -count=1` 全绿。与本文直接相关的用例：
   - 裁决进 frontier：`TestFrontierCarriesLastVerdict`（`internal/board/frontier_test.go`），覆盖字段带出、无裁决时缺省、提示词副本裁剪、`Digest` 不变。
   - 余量进提示词：`TestCommanderPromptReportsCapacity`（提示词层）；`TestRunnerFeedsRoundCapacityFromTheCallback`、`TestRunnerOmitsCapacityWithoutACallback`（`internal/decider/capacity_test.go`，runner 层）；`TestAttachStateWiresRoundCapacityToAdmission`（`cmd/zrcin/hub_capacity_test.go`，hub 接线）。四个守卫测试通过。
   - 实例默认值在线调整：`TestRuntimeSettingsIntentConcurrency`、`TestRuntimeSettingsEndpointControlsIntentConcurrency`、`TestRuntimeConcurrencyOverridesAreLive`；前端有 `optionalConcurrencyProblem` 取值用例和新面板“只发改过的字段”用例（`web/tests/fa1-settings-forms.test.ts`、`web/tests/fa1-settings-ui.test.ts`）。
   - 派活加速与执行者派发：`TestExecutorRegistrationWakesTheCommander`、`TestDispatchCapacityRefusalCarriesACode`（`internal/api/dispatch_acceleration_test.go`）；`TestFrontierMarksIndependentDirections`（`internal/board/frontier_test.go`）；`TestExecutorDispatchesAnIndependentPendingDirection`、`TestExecutorDispatchRefusesWorkOutsideItsScope`、`TestExplicitDispatchRecordsOperatorAndCommander`（`internal/api/agent_dispatch_test.go`）。前端有 `web/tests/intent-dispatch.test.ts`、`web/tests/frontier-markers.test.ts`。

   前端 `typecheck`、`test`（1249 项）通过，`build` 已重建 `internal/web/static`。
2. **隔离端到端（待操作员）。** 临时目录加假模型，不在运行中的实例上做。
   - 裁决：造一条带验收标准的意图，让假裁判回未通过。下一轮指挥官提示词的 frontier 里有 `eval_pass: false` 和理由；指挥官对这条意图做出了处置，重试、改写、停放或带说明判完成。
   - 热更新：在设置页把实例 `max_runs`/`max_workers` 调小，不重启，确认新的 `/run` 立即按新上限返回 409；调回后立即放开。
   - 余量：预置不少于上限条互不依赖的 pending 意图，提示词带三个数字，指挥官在一轮里派到上限或派完为止。
   - 执行者派发：让一个执行者在收尾时对一条独立 pending 意图自行 `POST /api/intents/{id}/run`，确认 202、`dispatched_by` 记其参与者身份；再对一条挂载活产出的意图调同一路由，确认 409 `intent_not_independent`。
3. **fork 项。** 每项按 `FORK.md`：登记 hook，`make check-fork STRICT=1`，推送前全量 `go test ./...`。
4. **复测。** 用附录口径比较改造前后的三个数：只有 1 个在跑的忙时占比；有空位且有积压时的等待时长；带未通过裁决且下一轮被处置的意图数。

## 7. 待定

1. 已判完成的意图要不要也带最近一次裁决；现在的 frontier 只覆盖 pending 意图。
2. 裁判是否换独立模型，取决于 §4.2 里路由层怎么表达角色。
3. fork 改动（让裁判看工具结果证据）的排期。

## 附：测量口径

- **意图 run**：run 行 `purpose` 为空。
- **忙时**：至少一条意图 run 在跑的时间。并发占比按时间加权。
- **链式意图**：`from_fact_ids` 里至少一条事实的 `intent_id` 是另一个意图。
- **已登记未派发**：意图从 `created_at` 到首次 run 启动之间。从未运行的意图以 `updated_at` 为上界，停放和停止的决定记在这个时间。
- **轮次归属**：run 的启动时刻落在某轮指挥官的起止区间内，结束后有 2 秒宽限。
- **账本读取**：账本是对象表，每个 id 取 `seq` 最大的一行。只读打开。
- 测量脚本是一次性的，没有入库。
