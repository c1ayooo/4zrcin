# 运行页与操作员下发

「会话」页是账本视角的现场：左栏是共享现场入口、指挥官卡片和按状态分组的意图，右栏是共享现场、与指挥官的对话、选中的执行会话或意图的只读视图。页面上只有指挥官对话下面能写字，收件人固定是指挥官；选择收件人的下发框在「概览」页。实现是 `web/src/console/`（运行页、`CommanderConversation.tsx` 与 `CommanderThreadEntry.tsx` 的指挥官对话、`CommanderComposer.tsx` 的对话输入框）、`web/src/lib/commander-round.ts`（指挥官轮次的折叠）、`web/src/components/ChatComposer.tsx` 与 `web/src/lib/directive.ts`（下发框）、`web/src/lib/commander-conversation.ts`（对话线程）、`web/src/lib/operator-seen.ts`（已读集合）、`internal/api/events_stream.go`（事件流）、`internal/api/directives.go`（下发接口）与 `internal/api/operator_request.go`（收件箱）。

相关：[核心架构](01-architecture.md)、[关键机制](02-key-mechanisms.md)、[AGENTS.md](../AGENTS.md)。

## 1. 运行页

- 数据：`GET /api/runs` 与 `GET /api/intents` 每 5 秒轮询一次；`board` 由外壳统一轮询后传入，本页不自拉 `/api/board`。账本接口是唯一真值，前端不补服务器没给的字段。
- 左栏：「共享现场」常驻第一项，下面是「指挥官」卡片，再往下一条意图一组，组里挂它的执行会话。组按状态分：运行中、等你操作、等待结果、待派发、已停止、完成、已停放，顺序固定（`console/model.ts` 的 `GROUP_ORDER`）。组可折叠，折叠状态与选中项存会话存储，刷新保持。容器窄于 `@3xl` 时左栏是收起的列表，点开看，选中即收。
- 分组读账本字段：状态为等待且带未回答人工请求的意图归「等你操作」；待派发但带停止标记的意图归「已停止」。
- 右栏四种选中态：共享现场、与指挥官的对话、某个执行会话、没有执行会话的意图（只读卡片，不连事件流）。

## 2. 共享现场

`console/SharedScene.tsx` 读 `board` 的三块：

- **意图流 · 待领活**：`board.frontier`。全部待派发方向按热度降序排好（同热度最新在前）再截到前 20 条；前端再按热度排一次。
- **活跃流 · 在跑**：`board.running_intents`，一行一条 run，读最近动作、上下文占用与静默时长；派发来源取 `Run.dispatched_by`。
- **热事实 · 供料**：`board.hot_facts`，最多 10 条，未消费优先，其次按热度。

热度在读取 board 时算（`internal/board/heat.go`），不落库：

- 一条事实的热度随时间衰减（半衰期看断言形式与类型：假设分钟级，概括与凭据、漏洞、战利品、工件一天，主机、服务、端点与其他六小时），带可校验证据的更高。假设、推断与线索不是供料，不进热事实清单。
- 一个方向的热度是挂载事实的热度均值，加参考事实的一半，被新事实唤醒则加成，再减去前提缺失或已撤回、前提改版、与其他方向共享前提、上次尝试未产出事实的惩罚。`heat.why` 是这份拆解，`woken_by` 是唤醒它的事实，`shared_premise` 是挂了同一条前提的其他开放方向。
- `consumers` 是引用一条事实、或对它的实体感兴趣的待派发、在跑与等待中的方向数；`unconsumed` 是一个都没有。

热度只解释与排序，不是派发准入，也不自动生成 run 或意图；低热度的方向照样可派发。热度不进决策摘要，时钟流逝不会唤醒 commander。指挥官轮次的 board 带热事实清单（标题截到摘要层）；执行者会话的 board 不带它——排过序的清单会被读成任务队列。待领活行上的「派发」是操作员的显式决定，走普通准入 `POST /api/intents/{id}/run`，与别处的单条派发同一条路。回执只承诺服务器实际返回的事：起跑的 run id，或被拒原因（并发已满、项目暂停等）；起跑后页面切到这一轮执行。这个组件不连事件流，也不写账本。

## 3. 执行会话的过程视图

`console/process.ts` 的纯函数 `buildProcess` 把 run journal 的事件与意图的事实的行整理成过程模型，`console/ProcessView.tsx` 渲染：

- **结论区**在最前：状态、合计（token、事实数）与结论文本；运行中时这一块是「最近的模型文本」，没有结论文本时明说。
- **登记的事实**：选中期间每 8 秒读一次 `GET /api/intents/{id}`，该意图的事实一行一条；点一条事实跳到登记它的那一步。
- **过程主线**：一次模型往返一行，默认收起；展开看这一步的任务（程序、做了什么、目录、脚本行数、目标）、工具调用与输出、登记的事实。开关只看失败的步骤。
- **事件流**：全量事件折叠在页尾。
- **等你操作**：等人工的意图在这里直接回答，`POST /api/intents/{id}/operator/complete`，回执可标 `unavailable`；回答前如果持有浏览器租约先释放。回答后卡片撤下，留一行回执，换会话即清。

过程模型不做判断：工作成没成由账本说话，视图里的每个字符串要么是 journal 原文，要么是它的确定性改写。

## 4. 事件流

`GET /api/runs/{id}/events/stream`（`internal/api/events_stream.go`）。页面同一时刻只连选中 run 的一条流（`console/stream.ts`）。

- `event: append`，`id:` 是 1 起的 journal 行号，`data:` 是该行事件的 JSON 原文。
- 15 秒心跳注释帧；run 结束且 journal 回放完后推一条 `event: close`，`data: {"status": …}`，随后结束。
- `Last-Event-ID` 续传：重连从上一行之后重读，不丢不重。
- harness 会话与复核凭据读事件流时遵守与事件接口相同的规则：报告、复核这类辅助运行的流一律 404，会话只能读自己意图的运行。
- 连接建立即清零写超时，不受服务器 `WriteTimeout` 影响。
- 前端环境没有 `EventSource` 时不连流，已结束的运行照常从轮询读；一行解析不了的事件丢弃，不影响后面的。

## 5. 操作员下发

「概览」页的「下发」面板（`components/ChatComposer.tsx`）：一条正文，两个选择——发给谁和说什么。

会话页指挥官对话的下方有自己的输入框（`console/CommanderComposer.tsx`）：收件人固定是指挥官，没有说明段也没有回执，草稿单独存（`composer.commander.*`）。它多了两样东西，都只写在正文里——指挥官读到的就是发出的原文：

- `@` 引用一个意图：弹出的列表只列未结束的意图，可按 id 或标题筛；选中后正文里是 `@in_x`，点工具栏的 `@` 在末尾起一个。
- 附件：一次最多 5 个文件，选了就上传，正文之后每个文件一行 `- 名字（/api/files/file_x，N 字节）`。上传未完成不能发送；没随消息发出去的文件，移除时从服务端删掉。

发出去的请求与概览页同一条 `POST /api/directives`。

`POST /api/directives`，请求 `{text, target, intent_id?, persistent, steer, idempotency_key}`：

- `target: 'commander'`：一条消息，commander 的下一轮读它；新消息会唤醒指挥官排一轮（账本与消息变化本来就唤醒它）。项目或指挥官暂停时不排，消息照旧入账，恢复后由下一轮读取。它只影响下一轮决策，不改项目文档。
- `target: 'intent'` 加 `intent_id`：一条消息送给这个方向——正在跑就插话，否则排到它的下一轮；服务端同时记一条上报，commander 必须裁决。已完成或已停放的方向收不到：下拉里不出现，服务端返回 409，要它收到先重开。
- 下发框恒发 `persistent=false, steer=false`：一条下发是一次性的消息，不是持续约束。授权边界只来自项目三份文档与操作员开启的审批，下发框里没有「持续」选项，回执也不声称改了规则。
- 同一内容、同一收件人的传输重试共用一个幂等键，不产生第二条；任一项变了就换新键。只有服务器成功应答才清空草稿，不做乐观清空。
- 正文 1 字到 `store.MaxInstructionRunes`；超限或 target 非法返回 400 `directive_invalid`。

接口还接受本前端没有入口的三种形态：`persistent=true` 的持续约束（`target: 'project'` 或某个意图，版本化、可撤销的 instruction）、`steer=true` 的换向（取消当前轮次，带着这条注记继续）和 `target: 'executors'` 的群发。`POST /api/chat`（只写 IOA 记录的通信句，收件人 commander 或 all）同样没有前端入口。

操作员上传的文件（`internal/api/operator_files.go`）。指挥官隔着控制面工作，没有读本地文件的工具，所以文件除了落在项目目录，还有一个它能调用的读取接口：

- `POST /api/files`（multipart，字段 `file`，单个不超过 32 MiB，仅操作员）：文件存 `<项目目录>/operator-files/<id>`，记录是旁边的 `<id>.json`，没有第二份索引。
- `GET /api/files`、`GET /api/files/{id}`、`GET /api/files/{id}/content`：项目面与参与者面都可读。元数据带 `path`（相对项目目录）、`content_url`，小文本文件另带 `text`，一次读取就够。
- `DELETE /api/files/{id}`：仅操作员。记录先删，之后两边都是 404；消息里指向它的行还在。
- 内容一律按 `application/octet-stream` 加附件下发，上传的页面不会在控制台源上渲染。文件不进项目导出。

## 6. commander 回到操作员

- 「指挥」页三个 tab：决策（`GET /api/decisions`，最近 100 条）、待你处理（收件箱）、记忆。
- `GET /api/operator-inbox` 是「什么事在等人」的唯一读口，合并项目级授权请求、各意图的人工交接、回执过期的目标验收、运行告警和工具审批。`summary` 供侧栏角标、概览与详情共用，数字不会对不上；`recent` 是已不再等人的行，不计入 `total`。
- 「概览」页的「开始运行」：`POST /api/decide` `{reason: 'operator'}`，给 commander 排一轮决策。没有启用执行器或项目暂停时按钮不可点。
- 会话页左栏的「指挥官」卡片（`console/CommanderThreadEntry.tsx`）：状态点与当前阶段读外壳已有的 board，不多发请求；角标是还没看过的、发给操作员的消息数。点开是与指挥官的对话（`console/CommanderConversation.tsx`）。
- 对话读项目的 IOA 投影，也就是外壳那一条通信流（`/api/ioa/stream`）：只收操作员与指挥官两个方向的消息，按时间先后排；控制台注入消息时带的寻址头从正文里剥掉。连着同一个人发的几条，时间只标在最后一条下面。操作员自己那条带一个投递位置图标（收件箱已接收、IOA 已保存；未送达才写字），说的是记录在哪，不是对方读过。正文里的 `@in_x` 可以点开那个意图，附件行是一个可下载的文件。
- 指挥官的轮次在回复之前就进对话：消息发出后，页面读最近一轮指挥官运行的日志（`GET /api/runs/{id}/events/stream`），它的模型文本边生成边滚动——推理内容是灰的，正文是墨色的，状态行写它最近一次调用；一开始还没有内容时是三个点。一轮结束收成一行：回复过就只剩「思考过程」，没回复写明「这一轮没有回复」，出错带停止原因。只有被操作员的话（或「开始运行」）唤醒、且开始于最后一条消息之后的那一轮才算在回应；账本变化、心跳、截止时间唤醒的轮次是在看项目，不进对话（唤醒原因读 `board.decider` 的现场与 `last_wake`）。
- 轮次的日志里有模型文本，是因为指挥官这一轮的运行要求了它（`executor.Request.StreamText`，`internal/aopexec/streamtext.go`）：引擎本来就在流式输出增量，控制面其余运行照旧把增量折进最后一条消息，不多写日志行。流出来的字是模型打的草稿，不是结论；回复只认指挥官真正发给操作员的消息。
- IOA 没有已读回执，已读标记只存在控制台本地（`lib/operator-seen.ts`，按项目一份 id 集合）。全局提醒（`components/OperatorAlerts.tsx`）、卡片角标与对话读同一份集合：打开对话才把发给操作员的消息记为已读，提醒随之清零；提醒上的「打开对话」跳到 `?view=runs&participant=commander`。不给服务器写任何东西，看过不等于读过。

## 7. 深链与滚动

- 深链 `?run=`、`?session=`、`?intent=`、`?participant=` 在进入页面时定位一次；同一个地址不再重复应用，轮询换快照不会把人拽回地址里那个会话。`?participant=` 说的是 IOA 参与者 id：`commander` 打开与指挥官的对话（未读提醒与图谱的通信入口都用它）；意图参与者打开该意图最新一次尝试，其余回落到共享现场。
- 手动选择接管地址：去掉深链参数，刷新与前进后退才不会把人送回原处。
- 运行中的执行会话与指挥官对话吸底到最新内容；离底不到 80px 算贴底，贴底带外位置上移且离底变远才取消吸底并出现「回到最新」。已结束的执行会话、意图只读视图与共享现场停在顶部，不跟随；运行状态变回 `running` 时恢复吸底。吸底期间关掉浏览器的滚动锚定，取消后交还。

## 8. 边界

- 不是即问即答的助手：消息会唤醒指挥官，但回不回复、回复什么由指挥官判断；那一轮里它没发消息，对话里写明这一轮没有回复。
- 派发不经确认手续：共享现场与概览页的派发是操作员的显式决定，直接走普通准入；执行者自主登记与自行派发不经这里。
- 会话页上只有指挥官对话下面能写字，且只发给指挥官：加意图用「新建意图」（`POST /api/intents`），或让 commander 划分。
