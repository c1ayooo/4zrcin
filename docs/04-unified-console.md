# 运行页与操作员下发

「会话」页是账本视角的现场：左栏是共享现场入口加按状态分组的意图，右栏是选中的执行会话或意图的只读视图。页面本身只读——操作员对指挥官说话的地方是「概览」页的「下发」框。实现是 `web/src/console/`（运行页）、`web/src/components/ChatComposer.tsx` 与 `web/src/lib/directive.ts`（下发框）、`internal/api/events_stream.go`（事件流）、`internal/api/directives.go`（下发接口）与 `internal/api/operator_request.go`（收件箱）。

相关：[核心架构](01-architecture.md)、[关键机制](02-key-mechanisms.md)、[AGENTS.md](../AGENTS.md)。

## 1. 运行页

- 数据：`GET /api/runs` 与 `GET /api/intents` 每 5 秒轮询一次；`board` 由外壳统一轮询后传入，本页不自拉 `/api/board`。账本接口是唯一真值，前端不补服务器没给的字段。
- 左栏：「共享现场」常驻第一项，下面一条意图一组，组里挂它的执行会话。组按状态分：运行中、等你操作、等待结果、待派发、已停止、完成、已停放，顺序固定（`console/model.ts` 的 `GROUP_ORDER`）。组可折叠，折叠状态与选中项存会话存储，刷新保持。容器窄于 `@3xl` 时左栏是收起的列表，点开看，选中即收。
- 分组读账本字段：状态为等待且带未回答人工请求的意图归「等你操作」；待派发但带停止标记的意图归「已停止」。
- 右栏三种选中态：共享现场、某个执行会话、没有执行会话的意图（只读卡片，不连事件流）。

## 2. 共享现场

`console/SharedScene.tsx` 读 `board` 的三块：

- **意图流 · 待领活**：`board.frontier`。服务端已按热度排序，前端再按热度排一次，缺热度的按 0 处理、保持服务端原有次序。
- **活跃流 · 在跑**：`board.running_intents`，一行一条 run，读最近动作、上下文占用与静默时长；派发来源取 `Run.dispatched_by`。
- **热事实 · 供料**：`board.hot_facts`，未消费优先。

热度只解释与排序，不是派发准入，也不自动生成 run 或意图。待领活行上的「派发」是操作员的显式决定，走普通准入 `POST /api/intents/{id}/run`，与别处的单条派发同一条路。回执只承诺服务器实际返回的事：起跑的 run id，或被拒原因（并发已满、项目暂停等）；起跑后页面切到这一轮执行。这个组件不连事件流，也不写账本。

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

`POST /api/directives`，请求 `{text, target, intent_id?, persistent, steer, idempotency_key}`：

- `target: 'commander'`：一条消息，commander 的下一轮读它。项目暂停时排队，恢复后由下一轮读取。它只影响下一轮决策，不改项目文档。
- `target: 'intent'` 加 `intent_id`：一条消息送给这个方向——正在跑就插话，否则排到它的下一轮；服务端同时记一条上报，commander 必须裁决。已完成或已停放的方向收不到：下拉里不出现，服务端返回 409，要它收到先重开。
- 下发框恒发 `persistent=false, steer=false`：一条下发是一次性的消息，不是持续约束。授权边界只来自项目三份文档与操作员开启的审批，下发框里没有「持续」选项，回执也不声称改了规则。
- 同一内容、同一收件人的传输重试共用一个幂等键，不产生第二条；任一项变了就换新键。只有服务器成功应答才清空草稿，不做乐观清空。
- 正文 1 字到 `store.MaxInstructionRunes`；超限或 target 非法返回 400 `directive_invalid`。

接口还接受本前端没有入口的三种形态：`persistent=true` 的持续约束（`target: 'project'` 或某个意图，版本化、可撤销的 instruction）、`steer=true` 的换向（取消当前轮次，带着这条注记继续）和 `target: 'executors'` 的群发。`POST /api/chat`（只写 IOA 记录的通信句，收件人 commander 或 all）同样没有前端入口。

## 6. commander 回到操作员

- 「指挥」页三个 tab：决策（`GET /api/decisions`，最近 100 条）、待你处理（收件箱）、记忆。
- `GET /api/operator-inbox` 是「什么事在等人」的唯一读口，合并项目级授权请求、各意图的人工交接、回执过期的目标验收、运行告警和工具审批。`summary` 供侧栏角标、概览与详情共用，数字不会对不上；`recent` 是已不再等人的行，不计入 `total`。
- 「概览」页的「开始运行」：`POST /api/decide` `{reason: 'operator'}`，给 commander 排一轮决策。没有启用执行器或项目暂停时按钮不可点。

## 7. 深链与滚动

- 深链 `?run=`、`?session=`、`?intent=`、`?participant=` 在进入页面时定位一次；同一个地址不再重复应用，轮询换快照不会把人拽回地址里那个会话。`?participant=` 说的是 IOA 参与者 id：意图参与者打开该意图最新一次尝试，其余回落到共享现场。
- 手动选择接管地址：去掉深链参数，刷新与前进后退才不会把人送回原处。
- 运行中的执行会话吸底到最新内容；离底不到 80px 算贴底，贴底带外位置上移且离底变远才取消吸底并出现「回到最新」。已结束的执行会话、意图只读视图与共享现场停在顶部，不跟随；运行状态变回 `running` 时恢复吸底。吸底期间关掉浏览器的滚动锚定，取消后交还。

## 8. 边界

- 没有同步的助手会话：操作员的一句话由 commander 的下一轮决策读取，不会即时回复；要它现在就读，点「开始运行」。
- 派发不经确认手续：共享现场与概览页的派发是操作员的显式决定，直接走普通准入；执行者自主登记与自行派发不经这里。
- 运行页只读：加意图用「新建意图」（`POST /api/intents`），或让 commander 划分。
