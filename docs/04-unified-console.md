# 会话页：指挥官助手与意图执行会话

「运行」页是对话式现场界面：指挥官在这里是助手，操作员用自然语言输入，由助手生成**意图建议**，操作员确认即派发；意图的每次执行是一个独立的执行会话，事件流内联在会话里。实现是 `web/src/console/`（界面）、`internal/api/console.go` 与 `internal/api/console_stream.go`（助手回合）、`internal/api/events_stream.go`（事件流）与 `internal/api/uploads.go`（附件）。

相关：[核心架构](01-architecture.md)、[关键机制](02-key-mechanisms.md)、[AGENTS.md](../AGENTS.md)。

## 1. 行为

- 默认打开**共享现场**：账本视角的三块面板——① 待领活意图流（`board.frontier`，按热度排序）、② 活跃流（`board.running_intents`，一行一条 run 读 `RunPulse`）、③ 热事实（`board.hot_facts`，未消费优先）。热度只解释与排序，不是派发准入，也不自动生成 run 或意图；点行下钻到执行会话过程视图或意图只读视图，原有的 SSE 随之接管。左栏常驻「共享现场」入口，选中态在会话里持久。
- 对话输入框固定在页面底部，不随内容滚动。
- 指挥官是**助手模式**：先生成意图建议（草案卡），操作员确认即派发（没空位或项目暂停时入待派发队列，恢复后自动派发）；助手可读项目全局信息；未经确认不进入队列。没有独立的助手对象，指挥官会话就是助手。
- 每次执行展示为单页**过程视图**（§7）：结论区在最前（状态、合计、结论全文），下接登记的事实与一步一行的过程主线，页尾是全量事件流折叠块；意图说明卡与子会话卡在结论区上方。
- 气泡流左右分布：操作员消息右对齐，回复左对齐。
- 消息操作：自己发的最后一条可**编辑 + 复制**，历史只能**复制**。
- 回复走 SSE，随生成逐段呈现；首字前在对话流末尾显示「commander思考中 · Ns」占位（点击发送即出现，事件流优先接 POST 返回的 `run_id`，首条 assistant 增量或失败事件到达即消失；前端占位，不改回合协议，`web/tests/console-thinking.test.ts`）。
- 输入框内嵌工具条：`@`（引用意图）与附件上传，右下「发送」。
- 进入会话的滚动位置：指挥官会话与运行中的执行会话吸底到最新内容；离底不到 80px 算贴底（内容变短被浏览器夹回底部也算），贴底带外位置上移且离底变远才取消吸底并出现「回到最新」；已结束的执行会话选中时停在顶部不跟随；运行状态变回 `running` 时恢复吸底并滚到最新。吸底期间关掉浏览器的滚动锚定，取消吸底后交还。

## 2. 设计原则

- **建议不是闸门**：确认动作只作用于「指挥官建议的意图进入待派发队列」这一步；不拦截执行者自主登记、不改工具审批、不改终点判定。
- **确认就是派发**：确认是操作员的显式派发决定，服务器在同一个请求里认领并起跑；只有派发被拒（并发已满、项目暂停）的确认才入待派发队列，恢复后由调度器起跑，不经指挥官轮次。指挥官登记的待派发意图要等显式派发；执行者对独立可派的意图可自行派发，其余仍等显式派发（见[评估闭环与意图并发](05-eval-loop-and-intent-concurrency.md) §3.1）。
- **账本真值不变**：草案不是事实；助手回复与建议只落 run journal 事件；`Fact` 仍只来自执行者显式声明或受限派生。
- **不做静态硬拦截**：上传不做类型白名单。
- **数据结构表达约束**：`draft` 状态在 store 层约束迁移方向（只能经 adopt 到 `pending`），不是运行时字符串判断。

## 3. 意图建议与确认

助手回合产出的每条建议落成一条 `draft` 状态的意图（`internal/model/model.go`）：

- 草案带标题、描述（目标、来源行与验收标准列表）、来源里事实类的 `from_fact_ids`，`created_by` 记为操作员加 `_assistant` 后缀。事实类来源照常挂载为前提，创建与采用都按登记接口的同一条规则校验：事实不存在或已撤回，草案不登记，journal 记一条 `warning` 指名草案与 id；采用被拒返回 400 `fact_ref_missing` / `fact_ref_unusable`，草案留在待确认。
- store 只允许 `draft` 两条出口：`POST /api/intents/{id}/adopt` 把草案置为待派发、记 `AdoptedBy` / `AdoptedAt`，并在同一请求里派发——起跑成功返回 `dispatched: true` 与 `run_id`，被拒（并发已满、项目暂停）返回 `dispatched: false` 与原因，意图留在待派发等调度器起跑；`POST /api/intents/{id}/drop` 把草案置为 `dropped` 并记 `DroppedBy` / `DroppedAt`。非草案一律 409 `intent_not_draft`。派发认领只接受 `pending` / `parked`，`draft` 与 `dropped` 都不可派发。
- 确认前草案出现在左栏「意图建议（待确认）」组里，不进入派发队列。建议卡上的「改写」把草案的标题与描述回填输入框；「放弃」调用 drop 接口，草案落到左栏「已放弃」组作为可见记录，待确认计数随之减少，刷新不会让被拒建议复活（放弃是账本状态，不是页面偏好）。

## 4. 助手回合

`POST /api/console/messages`，请求 `{text, attachments?, idempotency_key?}`，只有操作员的控制台会话能调。

**上下文**（`consoleRoundPrompt`）：项目三份文档原文（约束、起点、目标）、账本摘要（最新 50 条意图的状态、停放理由与停止原因，助手建议的标出来源；最新 100 条事实的 id、类型、标题与来源意图，已撤回的标注）、被 `@` 引用的意图全文（最多 8 条，每条描述截 1500 字符）及其登记的事实（每条意图最多 20 条）、操作员消息与附件块。运行态（run 状态、事件流、审批记录）不进上下文。

`image/` 附件读进内存作为回合消息的**图像段**随请求发出（OpenAI 的 data URL / Anthropic 的 base64 source，`internal/modelclient/content.go`）；同一附件路径引用两次只带一份图像段，附件块里注明「图像只附带一次」。非图片二进制维持「未读取，只能按路径引用」。

**回复**是 JSON：`{"reply": string, "drafts": [{title, goal, acceptance[], sources:[{kind, ref}]}]}`，来源的 `kind` 取 `fact` / `evidence` / `doc` / `thread` / `intent`：`fact` 挂载为前提，其余几种写进描述的来源行。解析规则（`parseConsoleReply`）：剥掉 ```` ```json ```` 围栏后解析；解析前只把 JSON 字符串字面量之外的全角逗号、全角冒号换回半角（中文输入法常把字段分隔符写成 `，`/`：`），字符串里的原文一个字节都不改，发生替换时 journal 另记一条 `warning`；不是 JSON 时把原文当作回复、不带草案；回复与草案都为空报错；任一草案缺标题、验收标准或来源时**整包草案作废、回复保留**，journal 记一条 `warning`。草案条数不设上限。事实类来源指向不存在或已撤回的事实时，那一条草案不登记，同一回复里的其余草案照常。

**回合是一次普通的 run**：`purpose` 为 `console`、节点为 `local`，接口立即返回 202 `{run_id}`，回合在后台 goroutine 里跑（上限 3 分钟），模型未配置时返回 503 `model_not_configured`。模型失败是 journal 里的 `error` 事件加 run 失败，不是 HTTP 错误码。

**流式**：`modelclient.ChatStream` 以 `stream=true` 走 OpenAI 或 Anthropic 的 SSE，过滤 `<think>` 等推理块后逐段回调；`replyStreamScanner` 增量解码 JSON 里的 `reply` 字符串（处理跨块转义、代理对与 UTF-8 截断），实时写 `message_delta`。端点不回 SSE 时解不出任何内容，按「模型返回空内容」报错，不把整段 JSON 伪装成流。

**journal 事件**（`<数据目录>/runs/<run_id>.jsonl`）：

| kind | 内容 |
| --- | --- |
| `input` | 操作员文本与附件块（不含三份文档与账本摘要），图片附件如实标注已附带，`prompt_section: console_round` |
| `message_delta` | 增量回复文本 |
| `message` | 闭合的助手回复，以解析结果为准 |
| `console_drafts` | 已落库的草案意图 id；没有草案时不写 |
| `usage` | token 用量；流里没有用量就不记，不记零 |
| `error` / `warning` | 模型失败 / 草案不合规 |

以上事件都带 UTC `at` 时间戳（RFC3339Nano）：从 input 到首个 message_delta 是首字延迟，到 message 是回合总时长，慢在哪一段从 journal 即可测量。输出键序固定先 `reply` 后 `drafts`（系统提示词约束）：回复从模型吐出第一个字就流式呈现，不等草案生成完。

## 5. 事件流

`GET /api/runs/{id}/events/stream?from=<行号>`：事件增量 SSE。

- `event: append`，`id:` 是 1 起的 journal 行号，`data:` 是该行事件的 JSON。
- 15 秒心跳；run 进入 `done` / `failed` / `canceled` 且 journal 回放完后推 `event: close` 并结束。
- `Last-Event-ID` 续传，不丢不重。
- 连接建立即清零写超时，不受服务器 10 分钟 `WriteTimeout` 影响。

harness 会话与复核凭据读事件流时遵守与事件接口相同的规则：报告、复核这类辅助运行的流一律 404，会话只能读自己意图的运行。

## 6. 附件上传

`POST /api/uploads`，multipart 字段 `files`。

- 落在 `<案例根>/_console/uploads`（物理位置 `cases/_console/uploads`），随项目导出的 `cases/**` 带走，不进 `.zrcin`。
- 单文件 8 MiB、单请求 64 MiB；全局请求体上限（`cmd/zrcin/limits.go`）对这条路径放宽到 64 MiB。
- 文件名清洗为 `[A-Za-z0-9._-]`，落盘名带纳秒时间戳与序号。响应 201 `{files: [{path, name, mime, bytes}]}`，`path` 相对案例根、用正斜杠。
- 声明 MIME 不是 `image/` 的文件按幻数嗅探（PNG/JPEG/GIF/WebP/BMP），认出就改记对应的 `image/*`——浏览器对拖拽截图常报 `application/octet-stream`。其余内容照原样记录。
- 助手消息的 `attachments[]` 引用上传结果：路径必须落在案例根内、文件存在且不超过 8 MiB，否则 400 `attachment_invalid`。文本类附件内联进上下文（超 256 KiB 截断）；`image/` 附件作为图像段随回合发出（见第 4 节）；其余二进制只给名字、大小与类型，并注明未读取。
- 上传内容不登记为事实。`POST /api/directives`（定向消息与持续指令）的请求没有附件字段，附件只能随助手消息提交。

## 7. 前端结构

```
web/src/console/
  ConsoleView.tsx      # 面板主体：左栏会话列表 + 右栏详情 + 底部固定 Composer；指挥官气泡流（FlowView）、草案卡（DraftCard）是文件内组件
  SharedScene.tsx      # 共享现场：frontier 意图流 / RunPulse 活跃流 / hot_facts 三块面板，热度只排序、下钻与显式派发
  ProcessView.tsx      # 执行会话的过程视图：结论区、登记的事实、一步一行与页尾事件流
  process.ts           # journal → 过程模型（buildProcess）：一轮一步、任务摘要、基准目录、事实归属
  scroll-follow.ts     # 吸底跟随的纯函数（nextPinned）：贴底判定与离底采样
  SubagentsCard.tsx    # 执行会话运行中渲染的子会话卡：5s 轮询在跑的子会话
  attachment.ts        # 图片附件判定（与上传识别同一规则：MIME 以 image/ 开头）
  model.ts             # runs + intents → 会话列表；意图分组；指挥官气泡流的 buildFlow / toolCallSummary
  stream.ts            # EventSource 消费 events/stream（Last-Event-ID 续传）
```

**左栏**：搜索框、常驻的指挥官入口（带待确认草案计数）、紧接其后的规划者入口（与指挥官同形的按钮，第二行是「最近规划 N 条 · 相对时间」或「还没有规划轮」；选中后右栏读最近一轮，规划轮不进意图分组、不改变派发准入）、按九组渲染的意图分组——运行中、等你操作、等待结果、待派发、意图建议（待确认）、已放弃、已停止、完成、已停放；状态为 `waiting` 且人工请求的回执未交的意图进「等你操作」，其余等待进「等待结果」。分组头是可折叠按钮（箭头 + 组内计数），收展状态经 sessionState 持久；指挥官与规划者入口都不受折叠影响。窄容器（<@3xl）下左栏收成 disclosure：默认收起、按钮带会话数摘要，展开后是有限高度、自己滚动的列表，选中一个会话即收；≥@3xl 仍是常驻两栏。每个意图是一张卡片：状态点与意图标题在卡片内，执行会话行是「run id · 事件数」与「model | provider | node · 时长」；没有执行会话的意图（不论分组）也是「标题行 + 一个条目」的卡片，条目在右栏打开只读的意图视图（所在分组的状态标签、放弃/采用记录、来源与验收、全文、创建时间），内容全部来自账本 intent 行。状态点：`draft` 紫、`pending` 与 `dropped` 灰、`running` 脉冲绿、`done` 绿、等你操作、`waiting` 与 `parked` 黄、`stopped` 用停止色。

**右栏（共享现场）**：三块面板从上到下——① 意图流 · 待领活：服务端已按热度降序给出 `board.frontier`（前端再显式排一次），每行显示热度值/热度条与 `frontierMarkers` 标记（唤醒、共享前提、可并行、无前提、前提已变、挂载事实数、热度），标题点开意图只读视图；行尾「派发」是一次显式 `POST /api/intents/{id}/run`，热度既不拦它也不代替它，派发中按钮禁用防重复，回执按服务器返回的 run id 或被拒原因原样显示，起跑后跟着打开这轮执行。② 活跃流 · 在跑：`board.running_intents` 一行一条 run，读 `RunPulse` 的最近动作（`last_tool`/`last_text`）、事件数、上下文占用与静默时长，派发来源取 `Run.dispatched_by`（`runForSession` 无关的独立字段）；点在跑行下钻到该 run 的过程视图，活跃流上方的「全部 / in_x」按意图 id 过滤。③ 热事实 · 供料：`board.hot_facts` 未消费优先，显示类型/id/标题/分数与「无消费者｜N 条意图」，只是提示、不可点也不生成意图。三块都无数据时各自给空态文案，不连事件流、不跟随吸底，从顶部读起。board 由外壳统一轮询后作为 prop 传入，派发后经 `onBoardReload` 刷新；本页不自拉 `/api/board`。

**右栏（指挥官会话）**：一行只读上下文说明（回合携带：项目三份文档原文、账本摘要、被 `@` 引用的意图全文与其事实）、气泡流、意图建议卡（确认并派发 / 改写 / 放弃）。确认后意图直接起跑（派发后右栏跟着打开这轮执行）；被拒时入左栏「待派发」组，原处留一行「已确认，暂未起跑：原因」。

**右栏（规划轮）**：选中左栏 planner 后，右栏只读展示 `board.planner` 的最近一轮——触发来源与相对时间、model/tokens、reason、登记的意图（已派发/待派发）、被丢弃项及原因、失败原因，以及操作员手动的「规划并派发」；正文与图谱的规划者卡共用 `components/PlannerRoundBody.tsx`，不额外请求。下面「更早的轮次」按 `board.planner_history`（服务端落盘、倒序、最近 50 轮）逐行列出时间、触发来源、条数/失败与 reason 首行；重启后历史仍在。这一栏不是对话：composer 禁用并显示「规划轮只读」。

**右栏（执行会话）**：单页过程视图，从上到下：意图说明卡（标题一行带来源与验收标签，有说明才可展开读全文）、等你操作卡（只在意图等人工且回执未交时渲染：请求原文、「已完成，继续」与「无法完成 / 跳过」，与访问与交接页「人工操作请求」共用 `components/OperatorWaitCard.tsx`；决策页「待你处理」tab 的「等你操作」行就点进这里）、子会话卡（只在运行中的执行会话渲染：在节点上在跑的原生子会话，行尾停止按钮，`useConfirm({destructive:true})` 确认，仅操作员能停；运行中 5 秒轮询）、结论区、登记的事实、一步一行的步骤列表、页尾事件流。进入会话的滚动位置：指挥官会话与运行中的执行会话吸底跟随——离底不到 80px 算贴底（内容变短被浏览器夹回底部也算），贴底带外位置上移且离底变远才取消吸底，吸底期间页面关掉浏览器的滚动锚定、取消吸底后交还；已结束的执行会话选中时滚到顶部并取消吸底，日志陆续到达也留在顶部；运行状态变回 `running` 时恢复吸底并滚到最新；「回到最新」只在运行中的会话出现（已取消吸底且离底不小于 80px）；事实行跳转发生在同一滚动容器里，跳转即取消吸底、不会被拽回。

**过程视图（执行会话）**：回答「派了什么活、分几步做的、每步为什么/做什么/结果如何、最后得出什么」，由 `buildProcess` 从同一 journal 派生（一轮 = 一步，沿用 turn 分组）。结论区：状态词（运行中恒为「进行中」，运行已结束且未失败但有失败任务时是「N 次失败」）、一行合计（步数 · 任务（失败）· 事实 · 证据 · 等模型/执行时长）、小标题定性后的正文（运行已结束是结论全文，markdown 渲染；运行中是最近的模型文本；没有结论文本时显示最后一条问题），有收尾想法时给展开开关。「只看失败」是只作用于步骤列表的切换开关，仅在至少一步带失败任务或问题时出现。登记的事实：每条一行（标题、证据数、撤回、前提与未归属标记，每条只出现一次），归属到步骤的行可点，点了展开那一步并把它滚进视野；超过 6 行先显示前 6 行，面板底部开关展开其余。步骤列表一行一步，收起的行是按钮：时间、想法首句、任务摘要（program、命令、行数、目录标签、+N）、结果摘要、成败图标、耗时与等模型标记、失败任务/事实/交接/产出计数（想法格行尾，为 0 不显示）；行内布局按容器宽度分一/两/三行三档，每行受行宽约束、文字格内截断，空间不够先截「→ 目标」再截结果，容器不到 `@md` 时不显示「→ 目标」、标记芯片上限收到 6rem。展开后依次：完整想法（取自模型思考时标注）、任务（完整命令或参数、请求行、完整输出）、交接、产出、问题、状态变化、该步登记的事实，没有内容的节不出现。运行中：最后一步在等模型或有任务未出结果时，行内有「等模型… / 进行中」脉冲标记，滚动区底部另有一条吸底状态栏（状态词、当前步时间、想法首句或任务摘要）。开场是步骤列表的首行，与步骤同一种行与展开区；没有执行记录时显示「该会话还没有执行记录」。页尾事件流是全量 journal 的折叠块，默认收起，展开后工具调用与结果标「已内联」并降透明度。视图不含任何判定：成功与否仍读 run 行与账本。

**Composer**：固定底部。指挥官会话可输入，`@` 打开意图引用选择器并在光标处插入 `@id`；回合输入里被引用的意图全文展开，账本里不存在的引用如实标注。Enter 发送、Shift+Enter 换行；发送失败红条提示且不清空输入。执行会话整体置灰只读。

**编辑最后一条消息**没有后端接口：只是把文本回填输入框，再发送即开新回合。

**数据来源**：board 由外壳（`App.tsx`）统一 5 秒轮询，经 `GraphView` 作为 prop 传入，本页不自拉；runs 与 intents 各 5 秒轮询，选中意图的详情 8 秒轮询。同一时刻只有一条 SSE：选中的执行 run，或最新的指挥官回合；共享现场与意图只读态不连任何事件流。流关闭时重读 runs 与 intents，把回合结束才落账的草案带进页面。较早的指挥官回合经一次性事件接口回放（每个最多 500 条）。

## 8. 旁路提问

对一个正在跑的执行会话，操作员基于「此刻的会话上下文快照」单独问一句模型；问答不进主线、不打断主线。实现是 `internal/api/sidequestion.go`（接口与预算）、`internal/aop/sidequestion.go`（转发）与 `web/src/console/SideQuestionSheet.tsx`（界面）。只挂在执行会话上；指挥官会话本来就能对话。

- **接口**（操作员专用，会话身份 403，照审批记录）：`POST /api/sessions/{id}/side-question`（请求 `{question}`，响应 `{record, text, omitted_tool_results, input_tokens, output_tokens, total_tokens, remaining}`，`record` 是服务端已落盘的那条问答记录（带真实版本号），前端直接追加、不从本地推算）与 `GET /api/sessions/{id}/side-questions`（问答列表 + 剩余次数）。会话 id 经 `runForSession` 定位 run、`hostForNode` 拨该节点（一次问答整体受完成上限约束，默认 120s，与宿主面同量级——挂住的节点到点收掉并释放 per-run 锁，超时 500 带单独文案），命名空间请求一次一答。错误码：会话不存在 404；缺 ask 400（外壳自构请求的防御分支）；引擎的上下文预算错误 413；回答被输出上限截断 422；会话没配模型 409；超时 500（单独文案）；其余 500 带「旁路提问失败：」前缀。429 只留给次数预算（剩余为 0）；413/422 不是次数问题，原因原样透出，前端显示错误、保留输入、不禁用。节点的拒绝带结构化类别（SIDE_QUESTION_NOT_FOUND/INVALID_ARGUMENT/BUDGET/OUTPUT_LIMIT/NO_PROVIDER/FAILED，节点按 errors.Is 哨兵分派），宿主原样透传 code，外壳按 code 映射状态码——链路上没有任何文案匹配。
- **预算**：预算只有一个主人——外壳。粒度是每个执行 run（每次派发）一个次数预算，续跑或重试是新预算；实例设置「旁路提问次数」（`/api/settings/side-question`，settings.json 的 `side_question.per_session_quota`——键名沿用按会话计的早期口径），0 表示关闭，默认 10。默认值是**成本停手线，不是判定**；达到后接口 429 且剩余为 0，界面禁用输入。
- **记录**：问答记录存外壳，每个执行 run（按 run id）一份追加 JSONL（`<案例根>/.zrcin/side-questions/<run_id>.jsonl`，照 notify-deliveries.jsonl 的追加做法），每行带版本号、时间、问题、回答、被省略的工具结果条数、用量。历史由外壳传给引擎：取最近 10 条（上限理由：引擎把历史计入请求预算，10 条覆盖来回追问且不挤占快照），顺序旧到新。
- **引擎接缝**（harness fork cm/side-question）：回答是一次无工具的独立 completion，基于主线消息快照与重导出的主线系统提示词；输入预算 = 窗口 − 输出预留 − 保护余量，超预算时按从旧到新把工具结果正文换成占位并计数上抛；模型试图调用工具时按约定回「旁路不能执行操作……」，原样显示。用量随回答上抛、随记录落盘；**尚未并入现有用量统计**（runs 的 usage 记账走 journal，旁路是独立通道）——是否并入待定。
- **界面**：执行会话头部条图标按钮（读屏标签「旁路提问」）打开右侧 DetailSheet：问答列表在上、输入框在底部；页头 meta 显示「旁路剩余 N 次」。界面无说明文字。

## 9. 导航

项目内导航是 11 项（不写组标题，段间一条 hairline）：概览 / 图谱 / 会话 / 项目文档 / 资产 / 证据 / 战场知识 / 报告 / 决策 / 执行环境 / 项目设置。原「状态」与「通信」两页并入会话页；运行态势（`?view=situation` → `?view=overview&tab=situation`）不占侧栏，是概览页的第二个 tab（tab 条「概览 / 运行态势」），项目页头的「更多」里保留跳转条目；项目文档是「文档 + 访问与交接」两个 tab（`?view=access` → `tab=access`）；证据组是四个 tab（证据/事实/流量/漏洞，`?view=vulns` → `tab=vulns`）；执行器是执行环境唯一的机器列表：本机、已登记执行器、未登记的手工 scan 与 cyber-audit 同页（`?view=executors`、旧 `?view=nodes` 都 → `tab=executors`；执行环境共 6 tab）；应用目录是实例级页面（`/g/?view=apps`，页内三 tab：应用 / MCP / 通知，`?tab=mcp` 到注册表表单，`?tab=notifications&im=<平台>` 定位到该平台的 IM 卡片；MCP 服务器注册表按 scan 节点共享），项目壳不再有这一项，旧书签 `?view=apps`、`?view=applications` 整页跳到全局壳；执行器页第一行是内置本机 `local`（`local:true`，不进台账、不可移除或部署），三只表盘显示本机 CPU／内存／磁盘，读 `internal/hoststat` 的 5 秒轮询结果，采样不可用时只写原因；远程执行器的 SSH 部署会上传控制面的 `cyber-scan` 并在启动后做 2 秒存活检查，接入 id（`node_id`）由执行器 id 派生，列表按节点快照回填 `online`。Hub 用 `-router-relay` 指向一个 socks5 中继，zrcin 以 4zrouter 反向端口转发把 Hub 接入端口发布出去，join 命令据此改名；未配置中继时远端目标拒绝部署（只有控制面本机能直连）。资产从「证据」二级 tab 升为一级页，证据组现为 4 tab（证据/事实/流量/漏洞）。当前实现是 agent-display「FORGE 视界熔炉」的 React 复刻：`web/src/views/Situation.tsx` 外包 `<Page title="运行态势">` 提供全站统一页头；大屏版式为 1920×1080 设计画布按容器等比缩放的中央星核 + 左右侧卡片 + 底部四块遥测 + 状态条，原大屏顶部标题/统计行与星核标注卡已移除，顶部只留全屏按钮；面板由 `web/src/situation/forge/ForgeSituation.tsx` 直接渲染，星核由 `ForgeCore.tsx` 画 2D 画布（左右卡片端口驱动线束），样式在 `forge.css`。数据每 5 秒从 `board`、`changes`、`usage` 经 `situation/forge-data.ts` 映射成 `ForgePayload`，不再走 iframe 与 `postMessage`。`web/public/agent-display/` 保留为设计来源与许可说明（PolyForm Noncommercial 1.0.0），页面不再加载它。旧账本 HUD 实现保留在 `web/src/views/SituationLedger.tsx` 与 `web/src/situation/`，不是当前界面：

- 旧别名 `state`、`focus`、`messages`、`inbox`、`workers`、`actions` 都指向 `runs`；`?run`、`?session`、`?intent`、`?participant` 可直达对应会话。`?run_group`、`?call`、`?goal` 在外壳层也归到会话页，但不会改变页面选中的会话。
- 本页只消费 run / session / intent / participant 四个参数；参与者 id 是指挥官时打开助手会话，否则打开该意图最近一次执行。深链只在进入该地址时应用一次：数据未到、找不到目标时留待下一次轮询重试；操作员在左栏手动选中会话后，地址里这四个参数被去掉（`replace`，不新增历史条目），之后轮询换来新快照也不会把选中态拽回地址里的会话。

（运行态势的数据口径：`recent_facts` 结果零件落在右侧结果卡片，星核上不再叠加标注卡；底部四块分别是 `changes` 事件流、`usage` 的 Token 分项、`facts.by_kind` 事实构成与 Token/漏洞/事实/完成意图遥测；未上报的 Token 行显示「—」，不补零。）

## 10. 边界与已知限制

- 同一项目连续提交多条消息不排队：每个请求各开一个回合并行运行，只有最新回合走实时流。
- `idempotency_key` 被接受但没有去重逻辑。
- 图片输入只在控制台助手这一条路径：指挥官、执行者、复核与报告的回合输入仍为纯文本。
- 带图回合要求模型端点支持多段内容；不支持时在模型侧报错进 journal，控制面不静默降级、也不预探测能力。
