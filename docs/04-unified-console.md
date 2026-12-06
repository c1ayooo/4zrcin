# 04 · 运行页统一为现场对话（指挥官助手模式 + 三页收敛）

状态：已实施（M4 未排；本文档是唯一权威方案，取代 `docs/03`）
提出：2026-12-05 · 依据：2026-12-05 打样确认（`web/prototype/console.html`）
影响面：`web/src/views/GraphView.tsx`（导航/面板）、`web/src/views/Runs.tsx` 及 `RunCenter/ProjectState/StateCenter/Messages/MessagesView`（退役）、新增 `web/src/console/`、`internal/api`、`internal/model`、`internal/store`、`cmd/zrcin/hub.go`
相关：`docs/01-architecture.md`、`docs/02-key-mechanisms.md`、`AGENTS.md`

---

## 0. 一句话

把「运行」页改成对话式现场界面：指挥官即助手（没有独立的助手对象），操作员自然语言输入由助手生成**意图建议**，明确确认后才进入待派发队列；状态页与通信页移除，功能并入本页。

## 1. 已确认需求（2026-12-05 对齐结论）

1. 对话输入框固定页面底部、不随内容滚动；沿用现有运行页设计风格与视觉规范；各类屏幕尺寸可用（矮视口降级）。
2. 指挥官由「直接下发意图」调整为**助手模式**：先生成意图建议（草案卡），操作员**确认后**才下发；助手可读项目全局信息；**禁止未经确认直接下发意图**。
3. 不设独立助手对象——指挥官会话即助手模式。
4. 「状态」「通信」两页移除，功能并入运行页；整体视觉与现有设计一致。
5. 每次执行清晰展示：**意图说明 / 交接内容 / 结论**（固定结构卡）+ **事件流**（工具嵌块内联气泡内 + 尾部总折叠块，内联过的标灰）。
6. 气泡流左右分布：操作员消息右对齐，回复左对齐。
7. 消息操作：自己发的最后一条可**编辑 + 复制**，历史只能**复制**。
8. 回复内容走 **SSE**（事件增量流，逐段呈现）。
9. 输入框内嵌工具条：左下 `@`（引用意图/收件人）与 `📎`（附件上传），右下「发送」。
10. 进入会话默认显示最新内容；上滚 >80px 停止吸底并出现「回到最新」，回到底部恢复跟随。

## 2. 设计原则（对齐 AGENTS.md）

- **建议不是闸门**：确认动作只作用于「指挥官建议的意图进入待派发队列」这一步；不拦截执行者自主登记、不改工具审批、不改终点判定。
- **账本真值不变**：草案不是事实；助手回复与建议只落 run journal 事件；`Fact` 仍只来自执行者显式声明或受限派生。
- **不做静态硬拦截**：上传不做类型白名单；守卫/审批链路原样。
- **数据结构表达约束**：`draft` 状态在 store 层约束迁移方向（只能经 adopt 到 `pending`），不是运行时字符串判断。

## 3. 数据与协议增量

| 增量 | 位置 | 说明 |
|---|---|---|
| `StatusDraft`（意图） | `internal/model` | 草案；store 层仅允许 `draft→pending`（adopt） |
| `POST /api/intents/{id}/adopt` | `internal/api` | `draft→pending`，记操作员身份（`AdoptedBy/AdoptedAt`）；非 draft 返回 409 |
| `POST /api/uploads` | `internal/api` | multipart `files`；写入 `<CaseRoot>/_console/uploads/`（物理位置 `cases/_console/uploads`，随项目导出的 `cases/**` 带走）；单文件 8MiB（复用 `aopexec.MaxMediaBytes`）、单请求 64MiB（`MaxMediaTotalBytes`，`limits.go` 对该路径放宽）；`path` 字段相对案例根、正斜杠（同 `aopexec.Media.Path` 约定） |
| `attachments[]` | assistant 消息 | `{path,name,mime,bytes}`；路径必须位于项目目录内（防越权读）；plain directives 本期不支持附件（400 `attachments_unsupported`） |
| `POST /api/console/messages` | `internal/api` | 助手回合：`{text, attachments?, idempotency_key}` → 拼上下文（三份文档原文 + 账本摘要 + 运行态）→ 202 `{run_id}` 立即返回；回合为 detached goroutine，`Purpose:"console"` 的 run，modelclient 真流式生成，`replyStreamScanner` 增量解码 JSON 里 `reply` 字段实时写 `message_delta`，结束后 `message`（parseConsoleReply 为准）/`console_drafts`/`usage`（流内无 usage 则不记，不记零）/run 置终态并关 journal。模型失败 = journal `error` 事件 + run failed，非 HTTP 错误码 |
| `GET /api/runs/{id}/events/stream?from=<line>` | `internal/api` | 事件增量 SSE：`event: append`（`id:`=1-based 行号，`data:`=单事件 JSON）、15s 心跳、run 终态推 `event: close`；支持 `Last-Event-ID` 续传；不丢不重 |
| `Purpose:"console"` | `internal/api/commander` 同层 | 助手回合 run；不在 `supportPurpose`，事件可被 events 接口读取 |

**流式说明**：`modelclient.ChatStream` 以 `stream=true` 走 OpenAI / Anthropic SSE，增量过滤 `<think>` 等推理块后逐段回调；console 回合把回调文本经 `replyStreamScanner`（增量解码 JSON `reply` 字符串，处理跨块转义/代理对/UTF-8 截断）实时落 `message_delta`，前端经 SSE 随生成逐字呈现。stream=true 下端点若不回 SSE 文档则报错（不把整段 JSON 伪装成流）。

## 4. 前端结构

```
web/src/console/
  ConsoleView.tsx      # 面板主体：左栏会话列表 + 右栏详情 + 底部固定 Composer
  model.ts             # runs+intents+participants → 会话列表；draft 分组；深链解析
  stream.ts            # EventSource 消费 events/stream（Last-Event-ID 续传）
DraftCard              # 意图建议卡：确认下发（adopt）/ 改写（回填输入框）/ 放弃（留痕置灰）
```

- 左栏：指挥官（助手模式）常驻 + 意图分组（状态点：draft=紫、pending=灰、running=脉冲绿、done=对勾、parked=黄）+ 组内执行会话行（执行者 · run id · 事件数 · 时长）。
- 右栏（指挥官会话）：助手可见全局信息卡（只读说明 chips）+ 气泡流（操作员右、助手左，随 SSE 逐字流式）+ 意图建议卡；事件流折叠块仅执行会话显示。
- 右栏（执行会话）：结构卡「意图说明 / 交接内容 / 结论」+ 气泡流（工具嵌块内联，守卫拦截黄色附原因，审批系统气泡）+ 尾部事件折叠块（内联过的标灰「·已内联」）。
- 结构卡数据：意图说明 = intent title/description + 来源；交接 = journal `handoff`/`collab_message` 事件；结论 = 账本事实（`api.intent(id)` 关联 facts，`withdrawn` 标灰，无事实空态）。
- Composer：固定底部；指挥官会话可输入，`@` 打开意图引用选择器（光标处插入 `@id`；回合输入展开被引用意图全文，账本中不存在的引用如实标注「不存在」，最多 8 条）+ `📎` + 发送内嵌，执行会话整体置灰只读；Enter 发送、Shift+Enter 换行；发送失败红条提示不清空。
- 消息操作：最后一条用户消息可编辑（回填输入框）+ 复制，历史仅复制；执行会话历史仅复制。
- 导航：`NAV` 13→11（删 `state`/`messages`）；旧别名 `state→runs`、`messages→runs`；`RECORD_OWNERS` 的 `intent/goal/participant` 改归 `runs`；`?run/?run_group/?session/?call/?intent/?goal/?participant` 全部可达。
- 退役文件：`RunCenter.tsx`、`Runs.tsx`（被 ConsoleView 替代）、`ProjectState.tsx`、`StateCenter.tsx`、`Messages.tsx`、`MessagesView.tsx`、`Workers.tsx` 与 `ExternalActions.tsx`（唯一宿主 RunCenter 退役）、`lib/chat.ts`；`ChatComposer.tsx` 保留（概览页下发框仍用）。

## 5. 里程碑与验收

| 里程碑 | 内容 | 判据 | 状态 |
|---|---|---|---|
| M1 | draft+adopt；events/stream SSE；uploads；console/messages | 各配复现测试；受影响包测试通过 | 完成 |
| M2 | Console 面板（左栏/气泡流/结构卡/建议卡/Composer/SSE/回到最新） | 打开运行页即对话界面，确认下发全链路可走通 | 完成 |
| M3 | 导航收敛、别名、退役旧文件 | 菜单 11 项；旧 URL 不断；typecheck/build 过 | 完成 |
| M4 | modelclient 真流式（逐 token `message_delta`）+ 回合异步化（202 `{run_id}`） | 回复随生成逐字出现；受影响包测试通过 | 完成 |

## 6. 禁止事项

1. 不新增导航项（本页就是原「运行」，菜单只减不增）。
2. 不改 harness 事件写入路径与事件格式（console/messages 的 journal 事件走既有 `appendEvent` 合法 kind：`input`/`message_delta`/`usage`/`message`）。
3. 不做关键词/标题特判解析；建议生成是模型判断，schema 校验只挡「缺验收标准或来源」的草案包（拒绝后回复仍呈现，不静默丢弃）。
4. 不把草案自动置为 pending；不把上传内容自动登记为事实。

## 7. 风险与处置

| 风险 | 处置 |
|---|---|
| SSE 写超时（服务器 WriteTimeout 10m） | 连接建立即 `SetWriteDeadline(0)` 清零；心跳 15s |
| multipart 超全局 16MiB | `limits.go` 对 `/api/uploads` 路径放宽至 64MiB，仍受单文件 8MiB 约束 |
| 上传文件不随导出 | 落点选 `cases/_console/uploads/`（导出含 `cases/**`），不进 `.zrcin` |
| 模型不可用（未配置 base/key） | `Server` 增加 `ModelClient` 缝，hub 注入 `settings.Effective()`；未配置时 503 `model_not_configured`，回复不造假 |
| 草案 JSON 不合规 | 整包拒绝草案、保留 reply、journal 记 `warning`；不静默丢弃 |
