# 4zcontrol：模型异常暂停、运行窗口与 WAF 出站减速

伴生模块 `4zcontrol`（`llmfail`、`runwindow`、`wafpolicy` 三个纯库，节点侧行为在 `extension/wafslowdown`）在外壳这一侧的台账、接口面与执行通道。本文只写当前实现，依据 `internal/api/provider_failure.go`、`internal/api/run_window.go`、`internal/api/goal_continue.go`、`internal/api/project_actions.go`、`internal/api/wafwatch.go` 与 `cmd/zrcin/hub.go` 的接线。

## 模型异常暂停

失败分类只有一份，在 `4zcontrol/llmfail`（`llmfail.go` 的 `Classify`，固定顺序的规则表）：`auth`（认证被拒）、`quota`（额度耗尽）、`rate`（限流）、`timeout`（请求超时）、`transient`（其余瞬时错误）。外壳只经常量把这枚枚举映射到自己的词表（`internal/api/provider_failure.go:29-36`），不另立分类。`Pauses()`（`llmfail.go:64`）定停手线：auth、quota、timeout 三类暂停项目；rate 与 transient 不暂停——限流常被 run 内重试吸收，瞬时错误重试有意义。

分类只读 provider 合同文本：执行器输出的 stderr/Output 加 harness 停止原因，再加 run journal 里 harness 自己写的 `kind=error` 事件的原文（`providerErrorEvidence`，journal 尾部 400 行内）。模型消息与工具结果不进分类；外壳自己写的本地错误行（媒体保全失败与两处转发载荷解码失败）在事件行里带 `error_source: "shell"` 结构化标记，收集证据时按它跳过——本地「i/o timeout」字样不能读成 provider 超时（harness 投影的错误行不带该字段，照常进证据）。

**账号链的吸收与放行**（`handleGatewayFailure`，两条路径都汇到这里：执行器结算钩子与指挥官回合）：

- 路由在管（`RouteFailure` 非空）时：失败先交给账号链。链接管了（`handled`）就不暂停——run 保持失败不重放，journal 记一条「账号链路由已接管，正在切换账号」的警告；链没接管（链上全部 Key 不可用）时，`class.Pauses()` 成立才暂停，路由给的原因替换默认原因句。
- 路由不在管（`RouteFailure` 为空）时：`class.Pauses()` 成立即暂停。

**断链不进分类**：`res.FailureClass == aop.FailureTransport` 直接返回。AOP 传输死亡是外壳自己的链路问题，归自动恢复（autoresume 的 transportDeath 路径）处理；链路死亡的输出带本地超时字样，进凭据分类会被误读成 provider 超时。

**复测的闸门**：复测是对外执行（重跑验证），与复核的 D137 豁免相反——窗口关闭与模型故障暂停期间发起复测回 409（窗口的带下一次开启时间，故障的带类别），已在跑的复测随对应快照取消并按「无法确认」收口；操作员自己的暂停（manual/commander/not_started/restart）不拦复测。发起接口答 202 之后、运行登记之前窗口恰好关闭的，由登记之后的第二次核对挡住（同一个判定），复测不执行。

**去重与恢复复位**：同一类故障连续出现只登记、通知一次（`llmfail.NewDedupe` 的 `ShouldAnnounce`）；并发 run 先后失败时，后到的要么被暂停闸、要么被去重挡住。因模型故障暂停期间换成**新的故障类别**（如 quota 暂停后到达 auth 失败）：`model_fault_class` 更新为新类别、按「交错类各通知一次」的语义为这个新类别通知一次，暂停种类与已取消的运行不动；同类再次失败不再通知。因别的原因暂停时（操作员暂停、运行窗口、待命），后到的模型失败不改类别也不通知——那次暂停的原因不是它。项目恢复运行时去重复位、`model_fault_class` 清空（api.go 的恢复路径 `modelFaultDedupe.Reset()` + `setModelFaultClass("")`），下一次故障从头通知。

**账号链异步耗尽的类别**：巡检走完全链才发现耗尽时，暂停回调带的是触发欠账的那次凭据失败的真实类别（`cmd/zrcin/llm_route.go` 的 `chainExhausted` 记录 lastCredentialFailure 的类名）——quota 耗尽的暂停与通知渲染为「额度耗尽」，不会误报成「认证被拒」。

**暂停动作**（`pauseForProviderFailure`）：停派发、暂停指挥官（Decider.PauseFor）、取消在跑 run（全扫：意图落回待派发，报告、复核与复测一并取消——它们调用的是同一个故障模型；窗口关闭的豁免清单见下节）；只有 `POST /api/project/resume` 能恢复，恢复时机由人决定。原因句按分类固定措辞（「模型认证被拒/额度耗尽/请求超时……从项目页继续恢复运行」），**不带模型服务的原始错误文本**。

**通知**：暂停同刻发出 `model_fault_pause`（4znotify 的 `notify.EventModelFaultPause`），标题带项目名、摘要带恢复建议，同样不带 provider 错误原文。API 层没有通知器，hub 在装配时注入 `srv.ModelFaultPauseNotify`（`cmd/zrcin/hub.go:509`），经 `h.notifier.Emit` 投递，走通知中心与已配置的勾选通道。

**状态字段**：`model_fault_class`（quota/timeout/auth）随暂停进入 project_actions 合同的 `state`（`internal/api/project_actions.go:97` 的 `projectState`，字段定义 `goal_continue.go:87`），是运行态内存，恢复即清；页头徽标读它显示「模型额度耗尽 / 模型请求超时 / 模型认证被拒」（`web/src/lib/run-window.ts:53-61`，`GraphView.tsx` 头部条）。

## 运行窗口

项目的每日授权执行时段。配置在项目清单的 `run_window`，字段是 `4zcontrol/runwindow` 的 Config：`version`、`enabled`、`start_time`、`pause_time`（HH:MM）、`time_zone`（IANA 名，拒绝 "Local"）（`runwindow/runwindow.go:27-33`）。保存走项目更新接口（`PUT /api/projects/{id}`，hub.go:2476-2491）：`runwindow.Validate` 全字段校验——**enabled 为 false 也校验**，非法的窗口不能以禁用状态存活；不合法一律 400 带字段原因，原配置不动；`"null"` 是显式清除。未配置等于未启用。窗口判定在 `runwindow`：左闭右开，启动晚于暂停即跨午夜，夏令时空档与重叠按该模块文档口径，时间按配置时区解释。

**执行通道**（`internal/api/run_window.go`）：

- 每个项目一个 15 秒的定时检查（`WatchRunWindow`，hub.go:859 挂载时启动，随项目上下文停止；时钟可注入供测试）。间隔的理由写在 `runWindowTickInterval`（run_window.go:13-19）：窗口边界是分钟级，15 秒把到点超调压到四分之一分钟以内，每分钟四次纯内存检查对账本与指挥官无可感知成本；**请求不触发检查**——没有流量的项目也要在到点暂停。
- 到点暂停（`pauseForRunWindowLocked`）：只对「上一刻允许 → 这一刻不允许」的翻转动作；停派发、暂停指挥官，并取消**对外执行**的 run——意图与复测（复测是对目标的验证执行，挂在独立的 retest 登记处，`CancelIntentRunsWithCause` 一并取消并按「无法确认」收口）；报告与复核不是对外执行，照常写完。暂停种类 `run_window` 落盘（`project.PauseKindRunWindow`），原因句固定「运行窗口已到暂停时间，到启动时间后自动恢复」，不带时间戳。
- 到点恢复（`resumeForRunWindowLocked`）**只认窗口自己写的暂停**：当前暂停种类必须是 `run_window`，手动暂停、模型异常、重启暂停、未启动都不动。恢复走操作员的恢复路径（先落盘状态再走运行时半段），所以模型故障去重复位与重派发与「继续项目」完全一致；操作员在窗口外手动恢复过的项目，到下一个关闭点照旧再停。
- 挂载判定（`CheckRunWindowMount`，hub.go:386、:446 在 runtime 装配后、重启恢复之后调用）：挂载时已在窗口外即按 `run_window` 暂停；窗口内不因窗口做任何事。
- 配置更新后即时判定（`ApplyRunWindowChange`，hub.go:2566 保存后调用）：等价于按新表走一次 tick——基线复位为当前判定；允许（或禁用、清除）立即按窗口打开的路径解除 `run_window` 暂停；不允许则立即暂停未暂停的项目。项目不能停在「窗口写的暂停」上却没有窗口，也不能在刚关闭的窗口里继续跑。

**状态字段**：`run_window_next_start`（RFC3339，带窗口自身时区偏移），只在当前暂停种类是 `run_window` 时给出（`RunWindowNextStart`，run_window.go:197-204），随 project_actions 合同的 `state` 下发；页头徽标显示「窗口外」（`run-window.ts:64`，只认 `run_window` 这个机器码）。

## WAF 出站减速

WAF 的识别与定点暂停在 `docs/01-architecture.md` 的 WAF 段；这里是减速的配置与派发通道。操作员在项目 `waf_policy` 里填 `slowdown_ms`（毫秒，`4zcontrol/wafpolicy.Config` 的字段，负数在 `Validate` 拒绝；留空/0 = 不减速，外壳不预置数值），保存走既有的 `PUT /api/projects/{id}` 版本化校验。派发时 `internal/wafwatch.SlowdownOf` 从账本推导——意图带着已回执（`CompletedAt != nil`）的 `Kind:"waf"` operator wait 即为恢复轮——成立且间隔为正时，dispatch 给该轮挂 `4zrcin.WafSlowdown` 载荷（`internal/aop.WafSlowdownExtension`）并记 `Run.WafSlowdown`；节点侧 `4zcontrol/extension/wafslowdown`（引擎 `pkg/assembly` 装配）按载荷串行化该会话出站工具调用并保持最小间隔，载荷缺席的轮次清门。其他一切派发不带载荷。

## 界面落位与测试

| 项 | 界面 | 测试 |
| --- | --- | --- |
| 模型异常暂停 | 页头状态徽标（`web/src/views/GraphView.tsx` 头部条，`web/src/lib/run-window.ts:53`）；通知经 4znotify 进通知中心与勾选通道（`web/src/views/Notifications.tsx`） | `internal/api/provider_failure_test.go`、`internal/api/provider_fault_pause_test.go` |
| 运行窗口配置 | 项目设置页「运行窗口」面板（`web/src/components/RunWindowPanel.tsx`，挂 `web/src/views/ProjectSettings.tsx`；保存走 `api.updateProject`） | `internal/api/run_window_test.go`、`web/tests/run-window.test.ts` |
| 暂停状态字段 | 页头徽标「窗口外」与分类文案、状态横幅（`web/src/lib/project-status.ts` 读 project_actions 合同的 `state`） | 同上两条 |
| WAF 识别与减速配置 | 项目设置页「WAF 识别」面板（`web/src/components/WafPolicyPanel.tsx`：状态码两组、挑战页特征、出站最小间隔毫秒） | `internal/api/wafwatch_test.go`、`internal/wafwatch/slowdown_test.go`、`web/tests/waf-policy-panel.test.ts` |
| WAF 停驻与减速呈现 | 等人工卡 WAF 徽标与「风险已解除，继续派发」（`web/src/components/OperatorWaitCard.tsx`）；恢复轮运行摘要行「出站减速中」（`web/src/components/graph/RunSummaryLine.tsx`，读 `Run.waf_slowdown`） | `internal/api/wafslowdown_test.go` |
