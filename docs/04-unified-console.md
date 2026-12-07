# 运行页：指挥官助手与意图执行会话

「运行」页是对话式现场界面：指挥官在这里是助手，操作员用自然语言输入，由助手生成**意图建议**，操作员确认后才进入待派发队列；意图的每次执行是一个独立的执行会话，事件流内联在会话里。实现是 `web/src/console/`（界面）、`internal/api/console.go` 与 `internal/api/console_stream.go`（助手回合）、`internal/api/events_stream.go`（事件流）与 `internal/api/uploads.go`（附件）。

相关：[核心架构](01-architecture.md)、[关键机制](02-key-mechanisms.md)、[AGENTS.md](../AGENTS.md)。

## 1. 行为

- 对话输入框固定在页面底部，不随内容滚动。
- 指挥官是**助手模式**：先生成意图建议（草案卡），操作员确认后才下发；助手可读项目全局信息；未经确认不下发意图。没有独立的助手对象，指挥官会话就是助手。
- 每次执行清晰展示：**意图说明**（结构卡）加**单一时间线**——工具调用（命令+输出，可展开）、已声明结论按声明时间交错成绿色结论行、交接（同伴/注入）内联在发生位置，操作员按顺序读到「意图 → 事件 → 结论 → 交接」的循环；尾部另有总折叠块（全量 journal，内联过的标灰）。执行会话默认展示**过程视图**（§7）：结论先行、一轮=一步的人读主线；另有观测视图。
- 气泡流左右分布：操作员消息右对齐，回复左对齐。
- 消息操作：自己发的最后一条可**编辑 + 复制**，历史只能**复制**。
- 回复走 SSE，随生成逐段呈现。
- 输入框内嵌工具条：`@`（引用意图）与附件上传，右下「发送」。
- 进入会话默认显示最新内容；上滚超过 80px 停止吸底并出现「回到最新」，回到底部恢复跟随。

## 2. 设计原则

- **建议不是闸门**：确认动作只作用于「指挥官建议的意图进入待派发队列」这一步；不拦截执行者自主登记、不改工具审批、不改终点判定。
- **账本真值不变**：草案不是事实；助手回复与建议只落 run journal 事件；`Fact` 仍只来自执行者显式声明或受限派生。
- **不做静态硬拦截**：上传不做类型白名单。
- **数据结构表达约束**：`draft` 状态在 store 层约束迁移方向（只能经 adopt 到 `pending`），不是运行时字符串判断。

## 3. 意图建议与确认

助手回合产出的每条建议落成一条 `draft` 状态的意图（`internal/model/model.go`）：

- 草案带标题、描述（目标、来源行与验收标准列表）、来源里事实类的 `from_fact_ids`，`created_by` 记为操作员加 `_assistant` 后缀。创建时照常挂载前提事实。
- store 只允许 `draft` 两条出口：`POST /api/intents/{id}/adopt` 把草案置为待派发并记 `AdoptedBy` / `AdoptedAt`；`POST /api/intents/{id}/drop` 把草案置为 `dropped` 并记 `DroppedBy` / `DroppedAt`。非草案一律 409 `intent_not_draft`。派发认领只接受 `pending` / `parked`，`draft` 与 `dropped` 都不可派发。
- 确认前草案出现在左栏「意图建议（待确认）」组里，不进入派发队列。建议卡上的「改写」把草案的标题与描述回填输入框；「放弃」调用 drop 接口，草案落到左栏「已放弃」组作为可见记录，待确认计数随之减少，刷新不会让被拒建议复活（放弃是账本状态，不是页面偏好）。

## 4. 助手回合

`POST /api/console/messages`，请求 `{text, attachments?, idempotency_key?}`，只有操作员的控制台会话能调。

**上下文**（`consoleRoundPrompt`）：项目三份文档原文（约束、起点、目标）、账本摘要（最新 50 条意图的状态与停止原因）、被 `@` 引用的意图全文（最多 8 条，每条描述截 1500 字符）、操作员消息与附件块。运行态（run 状态、事件流、审批记录）不进上下文。

`image/` 附件读进内存作为回合消息的**图像段**随请求发出（OpenAI 的 data URL / Anthropic 的 base64 source，`internal/modelclient/content.go`）；同一附件路径引用两次只带一份图像段，附件块里注明「图像只附带一次」。非图片二进制维持「未读取，只能按路径引用」。

**回复**是 JSON：`{"reply": string, "drafts": [{title, goal, acceptance[], sources:[{kind, ref}]}]}`，来源的 `kind` 取 `fact` / `evidence` / `doc` / `thread`。解析规则（`parseConsoleReply`）：剥掉 ```` ```json ```` 围栏后解析；不是 JSON 时把原文当作回复、不带草案；回复与草案都为空报错；任一草案缺标题、验收标准或来源时**整包草案作废、回复保留**，journal 记一条 `warning`。草案条数不设上限。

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
  ConsoleView.tsx      # 面板主体：左栏会话列表 + 右栏详情 + 底部固定 Composer；DraftCard、ObservationView 是文件内组件
  SubagentsCard.tsx    # 执行会话的子会话卡：运行中 5s 轮询，run 结束后取一次快照并停刷
  attachment.ts        # 图片附件判定（与上传识别同一规则：MIME 以 image/ 开头）
  ConsoleView.tsx      # 面板主体：左栏会话列表 + 右栏详情 + 底部固定 Composer；DraftCard、ObservationView 是文件内组件
  model.ts             # runs + intents → 会话列表；意图分组；buildFlow / mergeFactsIntoFlow / buildObservation
  stream.ts            # EventSource 消费 events/stream（Last-Event-ID 续传）
```

**左栏**：搜索框、常驻的指挥官入口（带待确认草案计数）、按八组渲染的意图分组——运行中、等待结果、待派发、意图建议（待确认）、已放弃、已停止、完成、已停放。分组头是可折叠按钮（箭头 + 组内计数），收展状态经 sessionState 持久；指挥官入口不受折叠影响。窄容器（<@3xl）下左栏收成 disclosure：默认收起、按钮带会话数摘要，展开后是有限高度、自己滚动的列表，选中一个会话即收；≥@3xl 仍是常驻两栏。每个意图是一张卡片：状态点与意图标题在卡片内，执行会话行是「run id · 事件数」与「model | provider | node · 时长」；没有可执行 run 的卡片（草案、已放弃）整卡可点，打开右侧抽屉读建议全文与放弃/采用记录（`intentProvenanceLine`），内容全部来自账本 intent 行。状态点：`draft` 紫、`pending` 与 `dropped` 灰、`running` 脉冲绿、`done` 绿、`waiting` 与 `parked` 黄、`stopped` 用停止色。

**右栏（指挥官会话）**：一行只读上下文说明（回合携带：项目三份文档原文、账本摘要、被 `@` 引用的意图全文）、气泡流、意图建议卡（确认下发 / 改写 / 放弃）。

**右栏（执行会话）**：头部二级栏右侧有「过程 / 对话 / 观测」切换（选择经 sessionState 持久，默认过程）。对话视图：意图说明卡（意图标题、描述与来源）在最前；其下是单一时间线——`tool_call`/`tool_result` 并成可展开的命令块（含输入与输出），`collab_message` 与 `injected` 内联为「同伴 / 注入」交接块，该意图已声明的事实按 `created_at` 交错为绿色结论行（撤回的降透明度标注，早于全部事件的开在时间线头部）；最底部是事件折叠块（全量 journal，内联过的标灰）。

**过程视图（执行会话，默认）**：回答「派了什么活、分几步做的、每步为什么/做什么/结果如何、最后得出什么」。由 `buildProcess` 从同一 journal 派生（一轮 = 一步，沿用 turn 分组）。顶部总览行：状态（进行中/已完成/失败与失败次数）、步数、工具调用与失败、结论与证据计数。步骤卡按固定四层呈现——想法（`stepIdea` 取叙述首个非空行为一句引言，完整叙述与收尾经「展开完整叙述」折叠）、动作（可展开的命令块，含输入输出）、交接/产出/问题行、登记（该步时间跨度内声明的结论，晚于 `turn_ended` 但早于下一步开始的仍归该步）。第一个 `turn_started` 之前注入的简报与交接单独成「开场」卡。执行前已成立（前提）或无法归属到具体步骤（无时间戳、早于全部步骤）的记录进「前提与未锚定记录」卡，不假装属于任何步骤。

**观测视图（执行会话）**：同一份 journal 的只读投影，由 `buildObservation` 一次派生（docs/04 §7），回答「为什么做 / 做了什么 / 得出什么 / 状态怎么变」。顶部总览条：运行状态、轮次、工具调用与失败、交接、结论与证据计数、问题数。其下按 `turn_id` 分组的轮次卡——空开场轮显示注入简报等前奏事件，每轮依次是：叙述（本轮首条非空 assistant message）、状态变化（连续相同 `status.state` 折叠）、交接、产出（artifact）、可展开的工具块（与对话视图同一渲染）、错误/警告、结论（本轮末条非空 assistant message，与叙述相同则不重复）。底部是事实与证据区（有效/撤回/证据计数、前提标注、缺失前提提示）。面板不含任何判定：成功与否仍读 run 行与账本。

**结构卡（三个视图共用）**：意图说明卡（意图标题、描述与来源）在最前；其下是子会话卡（在节点上在跑的原生子会话，行尾停止按钮，`useConfirm({destructive:true})` 确认，仅操作员能停；运行中 5 秒轮询，运行结束后取一次快照并停刷）。

**Composer**：固定底部。指挥官会话可输入，`@` 打开意图引用选择器并在光标处插入 `@id`；回合输入里被引用的意图全文展开，账本里不存在的引用如实标注。Enter 发送、Shift+Enter 换行；发送失败红条提示且不清空输入。执行会话整体置灰只读。

**编辑最后一条消息**没有后端接口：只是把文本回填输入框，再发送即开新回合。

**数据来源**：runs 与 intents 各 5 秒轮询，选中意图的详情 8 秒轮询。同一时刻只有一条 SSE：选中的执行 run，或最新的指挥官回合；流关闭时重读 runs 与 intents，把回合结束才落账的草案带进页面。较早的指挥官回合经一次性事件接口回放（每个最多 500 条）。

## 8. 导航

项目内导航是 11 项。原「状态」与「通信」两页并入本页：

- 旧别名 `state`、`focus`、`messages`、`inbox`、`workers`、`actions` 都指向 `runs`；`?run`、`?session`、`?intent`、`?participant` 可直达对应会话。`?run_group`、`?call`、`?goal` 在外壳层也归到运行页，但不会改变页面选中的会话。
- 本页只消费 run / session / intent / participant 四个参数；参与者 id 是指挥官时打开助手会话，否则打开该意图最近一次执行。

## 9. 边界与已知限制

- 同一项目连续提交多条消息不排队：每个请求各开一个回合并行运行，只有最新回合走实时流。
- `idempotency_key` 被接受但没有去重逻辑。
- 图片输入只在控制台助手这一条路径：指挥官、执行者、复核与报告的回合输入仍为纯文本。
- 带图回合要求模型端点支持多段内容；不支持时在模型侧报错进 journal，控制面不静默降级、也不预探测能力。
