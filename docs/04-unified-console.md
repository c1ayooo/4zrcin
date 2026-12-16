# 运行页与操作员下发

「会话」页是账本视角的现场：左栏是共享现场入口、指挥官卡片和按状态分组的意图，右栏是共享现场、与指挥官的对话、选中的执行会话或意图的只读视图。页面上只有指挥官对话下面能写字，收件人固定是指挥官；选择收件人的下发框在「概览」页。实现是 `web/src/console/`（运行页、`CommanderConversation.tsx` 与 `CommanderThreadEntry.tsx` 的指挥官对话、`CommanderComposer.tsx` 的对话输入框）、`web/src/lib/commander-round.ts`（指挥官轮次的折叠）、`web/src/components/ChatComposer.tsx` 与 `web/src/lib/directive.ts`（下发框）、`web/src/lib/commander-conversation.ts`（对话线程）、`web/src/lib/operator-seen.ts`（已读集合）、`internal/api/events_stream.go`（事件流）、`internal/api/commander_chat.go`（对话车道）、`internal/api/sidequestion.go`（旁路提问）、`internal/api/directives.go`（下发接口）与 `internal/api/operator_request.go`（收件箱）。

相关：[核心架构](01-architecture.md)、[关键机制](02-key-mechanisms.md)、[AGENTS.md](../AGENTS.md)。

## 1. 运行页

- 数据：`GET /api/runs` 与 `GET /api/intents` 每 5 秒轮询一次；`board` 由外壳统一轮询后传入，本页不自拉 `/api/board`。账本接口是唯一真值，前端不补服务器没给的字段。
- 左栏：「共享现场」常驻第一项，下面是「指挥官」卡片，再往下一条意图一组，组里挂它的执行会话，运行行行尾带结束标记（如「失败 · 有产出」，读时由结束类别给出；没有结算记录的旧行退回状态词，不冒充产出判断，取消的运行保持原有「已取消」标色），已完成的意图卡片标题旁另有「溯源已变 N」计数——完成时落账的事实之后被更正或撤回的条数。组按状态分：运行中、等你操作、等待结果、待派发、已停止、完成、已停放，顺序固定（`console/model.ts` 的 `GROUP_ORDER`）。组可折叠，折叠状态与选中项存会话存储，刷新保持。容器窄于 `@3xl` 时左栏是收起的列表，点开看，选中即收。
- 分组读账本字段：状态为等待且带未回答人工请求的意图归「等你操作」；待派发但带停止标记的意图归「已停止」。
- 右栏四种选中态：共享现场、与指挥官的对话、某个执行会话、没有执行会话的意图（只读卡片，不连事件流）。

## 2. 共享现场

`console/SharedScene.tsx` 读 `board` 的五块：

- **意图流 · 待领活**：`board.frontier`。全部待派发方向按热度降序排好（同热度最新在前）再截到前 20 条；前端再按热度排一次。行下的「前提」标注行（`premise_reliability`，每行上限 8 条）每条前提一个标记：单次、N 次一致、N 次结果不同、否定、距今时长、更正次数，核验与复测各带自己的字段；没有可归属覆盖格的前提不带观察次数与一致性标记。
- **活跃流 · 在跑**：`board.running_intents`，一行一条 run，读最近动作、上下文占用与静默时长；派发来源取 `Run.dispatched_by`。
- **热事实 · 供料**：`board.hot_facts`，最多 10 条，未消费优先，其次按热度。
- **翻转 · 覆盖格**：`board.premise_flips`，同一覆盖格上可归属观察前后结果不同，按观察时间排，两侧各带事实链接、断言版本与观察时间；行头各段用「 · 」分隔。
- **决策轮序列**：`board.progress_series`，行是计数、列是轮，旧到新，最近 8 个计入轮。

热度在读取 board 时算（`internal/board/heat.go`），不落库：

- 一条事实的热度随时间衰减（半衰期看断言形式与类型：假设分钟级，概括与凭据、漏洞、战利品、工件一天，主机、服务、端点与其他六小时），带可校验证据的更高。假设、推断与线索不是供料，不进热事实清单。
- 一个方向的热度是挂载事实的热度均值，加参考事实的一半，被新事实唤醒则加成，再减去前提缺失或已撤回、前提改版、与其他方向共享前提、上次尝试未产出事实的惩罚。`heat.why` 是这份拆解，`woken_by` 是唤醒它的事实，`shared_premise` 是挂了同一条前提的其他开放方向。
- `consumers` 是引用一条事实、或对它的实体感兴趣的待派发、在跑与等待中的方向数；`unconsumed` 是一个都没有。

热度只解释与排序，不是派发准入，也不自动生成 run 或意图；低热度的方向照样可派发。热度不进决策摘要，时钟流逝不会唤醒 commander。指挥官轮次的 board 带热事实清单（标题截到摘要层）；执行者会话的 board 不带它——排过序的清单会被读成任务队列。待领活行上的「派发」是操作员的显式决定，走普通准入 `POST /api/intents/{id}/run`，与别处的单条派发同一条路。回执只承诺服务器实际返回的事：起跑的 run id，或被拒原因（并发已满、项目暂停等）；起跑后页面切到这一轮执行。这个组件不连事件流，也不写账本。

前提标注与翻转清单是读时投影，颜色只提「先读再依赖」，不是判定：悬停明写「单次观察不是已核验」「多次一致不是已核验」——一致只表示同一覆盖格上多次观察结果相同。翻转清单是最多 10 条的抽看（最新在前），界面不写「共 N 条」，全量走 `GET /api/coverage`。决策轮序列的三个计数在界面上叫「动作、知识、验收」，四个分量沿用「新增 事实、能力、访问、覆盖」；「未测」一行是窗口内没有结算记录的运行数，为零或缺席显示「—」，不与零产出混写。清单里的事实复用现成的 `?view=graph&fact=` 打开。这三块是指挥官与操作员的读面，执行者的 board 被会话投影剥掉；翻转清单与决策轮序列各自为空时整块不渲染。

## 3. 执行会话的过程视图

`console/process.ts` 的纯函数把 run journal 的事件整理成过程模型：`buildSummaryProcess` 吃摘要事件流的折叠帧（会话页的过程视图用它），`buildProcess` 吃原文事件（展开区间取回后的详情渲染复用它）；`console/ProcessView.tsx` 渲染。选中执行会话时，过程视图上面还有选中意图的卡片；因运行完成落 done 的意图，卡片下方带「完成溯源」卡（`components/DoneProvenanceCard.tsx`，可复用组件）：完成那次运行冻结的事实指针——事实 id 加结算当时的断言版本——逐条列出，之后被更正或撤回的带标记，结束类别是「完成且无产出」时整卡只有「完成但无产出依据」一句；键缺席（旧运行行、判定完成的意图）不渲染。

- **结论区**在最前：状态词、一行合计与结论文本；运行中时这一块是「最近的模型文本」，没有结论文本时明说。已结束的运行，状态词就是结束类别（如「已完成 · 有产出」「失败 · 有产出」；在跑或没有结算记录的旧行沿用原状态词）。合计一行是「工具 N（失败 M）· 事实 a/b · 证据 c 条 · 执行 Xs」（`ProcessView.tsx` 的 `numbers`），数字全部来自折叠事件流与事实读取，不推步骤数与模型等待时长。随后一行「结算」：事实、线索、可校验证据的计数（缺原件与前提已变按需出现），加新增 事实、能力、访问、覆盖 四个分量；没有记录写「没有记录」，不写全零。
- **登记的事实**：选中期间每 8 秒读一次 `GET /api/intents/{id}`，该意图的事实一行一条，带前提/已撤回标注，只读——平铺视图没有步骤锚点，事实行不再跳转到登记它的那一步。
- **过程主线（平铺行）**：步骤不再是「一次模型往返一行」，而是一张按 journal 顺序平铺的面板——每个工具调用一行（工具名 + 参数首行 + 成败 + 时长，来自折叠流的 `tool_summary`），连续的同角色推理并成一块（首行预览），错误与警告自成一格。收起的行是按钮，展开才经 `GET /api/runs/{id}/events?from=&to=` 取那段原文（工具行=调用行号→结果行号，推理行=上一行末+1→本行末，含中间的 status/injected），取回后按区间缓存，跑既有 `buildProcess` 渲染全过程（任务原文、输出、交接、问题）。开关只看失败的行（失败工具 + 问题行）。
- **事件流**：折叠帧清单收在页尾（§4 的摘要流原样列表）。
- **等你操作**：等人工的意图在这里直接回答，`POST /api/intents/{id}/operator/complete`，回执可标 `unavailable`；回答前如果持有浏览器租约先释放。回答后卡片撤下，留一行回执，换会话即清。

过程模型不做判断：工作成没成由账本说话，视图里的每个字符串要么是 journal 原文，要么是它的确定性改写。

## 4. 事件流

`GET /api/runs/{id}/events/stream`（`internal/api/events_stream.go`）。页面同一时刻只连选中 run 的一条流（`console/stream.ts`），会话页连的都是折叠模式。

两种模式，同一条路由、同一套准入与生命周期规则：

- **默认模式**：`event: append`，`id:` 是 1 起的 journal 行号，`data:` 是该行事件的 JSON 原文。
- **摘要模式（`?mode=summary`）**：给会话页的过程视图与对话轮折好的行（`events_stream.go` 的 `streamFold`）。折叠规则：连续的 `message_delta` 折成每 turn 一行（role 变化或 `turn_id` 变化即断开，text 合并；journal 里的增量本身按执行器的 400 字符/条截断，要逐字原文走展开接口）；`tool_call` 到达即出一行不带 `ok` 的 `tool_summary`（执行中就是「进行中」，不读「等模型…」），`tool_result` 到达时按 `call_id` 把它替换成带 `duration_ms`、`ok`、`call_line` 调用行号的结果帧；`usage` 行折叠掉（token 分账的读者是账本与 `/api/runs/{id}/usage`，不是会话页）；其余行原样透传。帧带 `folded:true`。
- 扫描结束时（含 settle 前的最后一次扫描）由 `finish()` 补派生帧：没等到结果的 `tool_call` 折成带 `result_missing:true` 的 `tool_summary`。这类帧只在扫描结束才可推导、重连时会整段重扫再推导，所以从不按游标抑制（游标只推进）——帧带 `call_id`，前端按键替换，不会叠层；id 取「调用行号，或已发最大 id+1」保证单调。前端按 `call_id` 替换的同一规则也用于执行中的 pending 帧与重连重发。
- 两种模式的 `id` 都是 journal 行号（折叠行取它覆盖的最大行号），帧内严格递增，`Last-Event-ID` 续传不丢不重；重连从日志第 1 行整扫重建折叠状态，只发 id 大于游标的帧。
- 15 秒心跳注释帧；run 结束且 journal 回放完后推一条 `event: close`，`data: {"status": …}`，随后结束。
- harness 会话与复核凭据读事件流时遵守与事件接口相同的规则：报告、复核这类辅助运行的流一律 404，会话只能读自己意图的运行。
- 连接建立即清零写超时，不受服务器 `WriteTimeout` 影响。
- 前端环境没有 `EventSource` 时不连流，已结束的运行照常从轮询读；一行解析不了的事件丢弃，不影响后面的。

**原文展开**：`GET /api/runs/{id}/events?from=&to=`（与既有 tail 接口同一路由，带 `from` 或 `to` 参数即走区间读取）。`from`/`to` 都是 1 起的 journal 行号、含端点，一次最多 2000 行；`from<1` 返回 400，超行数也返回 400，`to<from` 收敛为单行。响应 `{events:[{position,event}],total,from,to}`，`total` 是全文件行数，前端据此给区间定位。这是摘要流折叠行的唯一展开入口：折叠行说「我覆盖哪些行号」，这里给那些行的逐字原文。

## 5. 操作员下发

「概览」页的「下发」面板（`components/ChatComposer.tsx`）：一条正文，两个选择——发给谁和说什么。

会话页指挥官对话的下方有自己的输入框（`console/CommanderComposer.tsx`）：收件人固定是指挥官，没有说明段也没有回执，草稿单独存（`composer.commander.*`）。它多了两样东西，都只写在正文里——指挥官读到的就是发出的原文：

- `@` 引用一个意图：弹出的列表只列未结束的意图，可按 id 或标题筛；选中后正文里是 `@in_x`，点工具栏的 `@` 在末尾起一个。
- 附件：一次最多 5 个文件，选了就上传，正文之后每个文件一行 `- 名字（/api/files/file_x，N 字节）`。上传未完成不能发送；没随消息发出去的文件，移除时从服务端删掉。

发出去的请求是对话车道 `POST /api/commander/chat`，不再走 `POST /api/directives`（见下）。

### 会话页输入框：对话车道（`internal/api/commander_chat.go`）

发给指挥官的会话消息由一条独立车道承接（2026-12-16 裁决）：`purpose=commander-chat` 的对话轮，参照决策轮起跑但完全独立——独立工作目录（`Dir(CaseRoot)/commander-chat`）、独立会话指针（`session_pointer.go` 按 purpose 匹配）与独立会话身份（`chatIdentity`，与决策轮的 `commanderIdent` 分离，撤销时两个都收）；Resume 续话即对话历史。消息**不再唤醒决策轮**：决策轮仍由账本变化等既有原因唤醒，并在它的收件箱注入里读到这条原文（`ioa_view.go` 对指挥官消息只记投递位置、不再 `Wake("message")`；已被 live 投递、saved 收件箱渲染不到的那条正文，由 `native_inbox.go` 的 `commanderMailBodySection` 逐字补进提示词，按 `message_id` 判重，行/字节上限沿用收件箱预算）。对话轮与决策轮可并行，准入闸门（项目暂停/删除/收口）与决策轮一致。

- `POST /api/commander/chat`，请求 `{text, idempotency_key}`：`text` 1 字到 `store.MaxInstructionRunes`，`idempotency_key` 必填（正文上限与下发接口同源）。消息本身照常写 IOA（`kind=chat`，事件 id 按 key 确定性派生，durable 幂等），所以对话投影有完整历史、决策轮也能看到。
- 成功 202 `{run_id, created:true, message_id}`——轮次后台起跑（不占 HTTP 请求），POST 返回即拿 `run_id` 连 `GET /api/runs/{run_id}/events/stream`；同时 `commander_round` 帧照发（`purpose=commander-chat`，前端据此自动接流）。
- 重试同 key 同文本 200 `{run_id, created:false}`（无 `message_id`，前端不回显不编造）；同 key 不同文本 409 `code=commander_chat_idempotency_conflict`；同一项目同时只允许一轮对话，占线 409 `code=commander_chat_busy`（决策轮在跑不构成占线）；项目暂停/删除/收口 409 `code=commander_chat_paused`（闸门在写消息之前生效，暂停的项目不落对话消息）；起跑失败 500 `code=commander_chat_start_failed`，不回退旧 run id；无 IOA 传输 503 `code=message_transport_unavailable`。幂等表落盘在项目数据目录（`commander-chat-keys.json`，保留最近 200 条），重启后同 key 同文本仍是 200 `created:false`。
- 对话轮 `StreamText=true`，回复边生成边经该轮的事件流流出；**回复就是模型的正文**（推理不算）：轮次成功收尾后，正文按确定性事件 id（从 run id 派生）以 `kind=chat` 落 IOA 投影（operator 收件），对话历史与决策轮由此读到它；交付失败只记日志，不把轮次判失败。提示词带对话身份、笔记全文/指针（与决策轮同一规则）、board 摘要、最近 8 条/16KiB 对话（来自 IOA 投影，双向 operator↔commander，本轮消息原文按事件 id 排除在历史外、逐字附在末尾）。`GET /api/commander/chat` 返回 `{run:{run_id,purpose,status,exit_reason,started_at,ended_at}|null}`，是当前/最近对话轮的唯一读口（刷新、换项目回来时接流用）。

`POST /api/directives`（概览页下发框），请求 `{text, target, intent_id?, persistent, steer, idempotency_key}`：

- `target: 'commander'`：一条消息，写 IOA（`kind=directive`）并等 commander 的下一轮读它——消息不唤醒决策轮，到达靠下一轮的收件箱注入；它只影响下一轮决策，不改项目文档。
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

- 「指挥」页三个 tab：决策（`GET /api/decisions`，最近 100 条）、待你处理（收件箱）、记忆。决策行在「上下文 N%」旁写「交接线 N」（`context_line`，只在预算起作用时出现，token）——低百分比下的交接轮由此可读。
- `GET /api/operator-inbox` 是「什么事在等人」的唯一读口，合并项目级授权请求、各意图的人工交接、回执过期的目标验收、运行告警和工具审批。`summary` 供侧栏角标、概览与详情共用，数字不会对不上；`recent` 是已不再等人的行，不计入 `total`。
- 「概览」页的「开始运行」：`POST /api/decide` `{reason: 'operator'}`，给 commander 排一轮决策。没有启用执行器或项目暂停时按钮不可点。
- 会话页左栏的「指挥官」卡片（`console/CommanderThreadEntry.tsx`）：状态点与当前阶段读外壳已有的 board，不多发请求；角标是还没看过的、发给操作员的消息数。点开是与指挥官的对话（`console/CommanderConversation.tsx`）。
- 对话读项目的 IOA 投影，也就是外壳那一条通信流（`/api/ioa/stream`）：只收操作员与指挥官两个方向的消息，按时间先后排；控制台注入消息时带的寻址头从正文里剥掉。连着同一个人发的几条，时间只标在最后一条下面。操作员自己那条带一个投递位置图标（收件箱已接收、IOA 已保存；未送达才写字），说的是记录在哪，不是对方读过。正文里的 `@in_x` 可以点开那个意图，附件行是一个可下载的文件。
- 指挥官的轮次在回复之前就进对话：进对话的是对话车道的轮（`purpose=commander-chat`，§5）。消息发出后，对话轮的 run 行落账即推 `commander_round` 帧（`cmd/zrcin/ioa_stream.go`），前端只认 `purpose=commander-chat` 的帧并立即接上这一轮的事件流（摘要模式，`GET /api/runs/{id}/events/stream?mode=summary`）；本地还不知道对话轮时（刷新、换项目后回来）先读一次 `GET /api/commander/chat`。它的模型文本边生成边滚动——推理内容是灰的，正文是墨色的，状态行写它最近一次调用；一开始还没有内容时是三个点。一轮结束收成一行：回复过就只剩「思考过程」，没回复写明「这一轮没有回复」，出错带停止原因。决策轮（`purpose=commander`）不进对话——它经收件箱注入看到消息原文，回复走 IOA 投影进对话。轮次排在它开始之后的第一条消息之前（`commander-round.ts` 的 `roundIndex`），与唤醒原因无关。
- 轮次的日志里有模型文本，是因为指挥官这一轮的运行要求了它（`executor.Request.StreamText`，`internal/aopexec/streamtext.go`）：引擎本来就在流式输出增量，控制面其余运行照旧把增量折进最后一条消息，不多写日志行。流出来的字是模型打的草稿，不是结论；回复只认指挥官真正发给操作员的消息。
- IOA 没有已读回执，已读标记只存在控制台本地（`lib/operator-seen.ts`，按项目一份 id 集合）。全局提醒（`components/OperatorAlerts.tsx`）、卡片角标与对话读同一份集合：打开对话才把发给操作员的消息记为已读，提醒随之清零；提醒上的「打开对话」跳到 `?view=runs&participant=commander`。不给服务器写任何东西，看过不等于读过。

### 旁路提问（`internal/api/sidequestion.go`、`internal/sidequestion/`）

操作员就选中的执行会话问一个问题，执行轮照常跑，互不阻塞。旁路是模型的一次无工具补全，**不写账本**——没有事实、没有证据、没有 journal 行，执行者与指挥官都看不到；用量只记在问答记录与 SSE 事件上。上下文快照由运行现场拼出：该 run journal 的过程文本（assistant 正文 + 工具调用/结果摘要）、意图标题/描述、`ListFacts` 事实行，加最近的旁路问答；harness 会话身份调用一律 403（这是操作员控制台的面板）。

- `POST /api/runs/{id}/side-questions`，请求 `{question, client_request_id}`：`question` 1–4000 字符，`client_request_id` 1–128 字符，幂等靠它（同 key 重试返回同一条记录，在跑 202、已落定 200）。每个 run 同时只允许一个进行中的旁路，冲突 409。模型未配置 503。
- `GET /api/runs/{id}/side-questions` 返回 `{items:[Exchange], current}`，历史在进程内存里（重启即清空，不落库）。
- `GET /api/runs/{id}/side-questions/{requestID}/events`：SSE，`event: snapshot`、`id` 是记录的 `sequence`；每 250ms 推进、15 秒心跳；`Last-Event-ID`（header 或 `?last_event_id=`）续传按 sequence 重放；落定后重放一次即关，所以对已结束的问答重连仍能拿到完整记录。答案取消或超时（300 秒）不落任何模型文本，记录写停止原因。
- `POST /api/runs/{id}/side-questions/{requestID}/cancel`：停掉进行中的回答。
- 路由取项目设置解析模型连接（`cmd/zrcin/hub.go` 与 `ModelSettings` 同处接线，`s.SideModelClient`），配置缺失时 503，不兜底别的模型。

## 7. 深链与滚动

- 深链 `?run=`、`?session=`、`?intent=`、`?participant=` 在进入页面时定位一次；同一个地址不再重复应用，轮询换快照不会把人拽回地址里那个会话。`?participant=` 说的是 IOA 参与者 id：`commander` 打开与指挥官的对话（未读提醒与图谱的通信入口都用它）；意图参与者打开该意图最新一次尝试，其余回落到共享现场。
- 手动选择接管地址：去掉深链参数，刷新与前进后退才不会把人送回原处。
- 运行中的执行会话与指挥官对话吸底到最新内容；离底不到 80px 算贴底，贴底带外位置上移且离底变远才取消吸底并出现「回到最新」。已结束的执行会话、意图只读视图与共享现场停在顶部，不跟随；运行状态变回 `running` 时恢复吸底。吸底期间关掉浏览器的滚动锚定，取消后交还。

## 8. 边界

- 不是即问即答的助手：会话消息起一个对话轮（§5 对话车道），但回不回复、回复什么由指挥官判断；那一轮里它没发消息，对话里写明这一轮没有回复。消息不唤醒决策轮——决策轮仍由账本变化等既有原因唤醒，经收件箱注入读到消息原文。
- 旁路提问的答案不进账本：它是操作员的读面，执行者与指挥官看不到；要落结论仍由执行轮登记事实与证据。
- 派发不经确认手续：共享现场与概览页的派发是操作员的显式决定，直接走普通准入；执行者自主登记与自行派发不经这里。
- 会话页上只有指挥官对话下面能写字，且只发给指挥官：加意图用「新建意图」（`POST /api/intents`），或让 commander 划分。
