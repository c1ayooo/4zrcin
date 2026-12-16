# 4zcontrol：模型失败分类、账号链、运行窗口与 WAF 识别

伴生模块 `4zcontrol` 在本构建里用到三个纯库：`llmfail`（模型网关失败分类）、`runwindow`（每日运行窗口的判定）与 `wafpolicy`（WAF 识别的证据归纳与停驻判定）。本文写外壳这一侧的接线：失败怎么分类、账号链怎么接管、什么时候暂停项目，项目每天什么时候允许执行，以及撞上 WAF 时怎么认、停住谁。依据 `internal/api/provider_failure.go`、`internal/api/route_failure.go`、`internal/llmroute`、`cmd/zrcin/llm_route.go`、`internal/api/run_window.go`、`internal/project/run_window.go`、`internal/lifecycle/outbound.go`、`internal/wafwatch`、`internal/api/wafwatch.go`，装配都在 `cmd/zrcin/hub.go`。

## 失败分类

`4zcontrol/llmfail` 的 `Classify`（固定顺序的规则表）把网关错误文本分成五类：`auth`（认证被拒）、`quota`（额度耗尽）、`rate`（限流）、`timeout`（请求超时）、`transient`（其余瞬时错误）。`Pauses()` 定停手线：auth、quota、timeout 三类暂停项目；rate 与 transient 不暂停——限流常被 run 内重试吸收，瞬时错误重试有意义。

分类只读 provider 合同文本：执行器输出的 stderr/Output 加 harness 停止原因，再加 run journal 里 harness 自己写的 `kind=error` 事件的原文（journal 尾部 400 行内，`internal/api/provider_failure.go` 的 `providerErrorEvidence`）。模型消息与工具结果不进分类。断链不进分类：`res.FailureClass == aop.FailureTransport` 直接返回——AOP 传输死亡是外壳自己的链路问题，归自动恢复处理；链路死亡的输出带本地超时字样，进凭据分类会被误读成 provider 超时。

内核自带的分类器（`providerFailure`，无链时生效）没有 timeout 类：auth/quota/rate 之外一律 transient。带链时分类统一走 llmfail 的一张表（`ClassifyProviderErrorText`），同一个文本来源，两条路径不会读出两个答案。

## 账号链的吸收与放行

账号链的席位在两条失败路径上（`internal/api/route_failure.go`，两条路径都汇到 `offerToRoute`）：执行器结算钩子（`AfterProviderFailure`）与指挥官回合失败。

- 路由在管（`RouteFailure` 非空）时：失败先交给账号链。链接管了（`handled`）就不暂停——run 保持失败不重放（已流式输出过一段也一样），运行警告记一条「账号链已接管，正在切换账号」；链已耗尽又不暂停的类别（限流/瞬时）接管但连接保持现状，警告如实说「账号链已耗尽」，不说正在切换；链没接管（链上全部 Key 不可用）时，`class.Pauses()` 成立才暂停，链给的原因（「账号链上全部可用账号均不可用」）替换默认原因句。
- 路由不在管（无链，测试或未配置）时：走内核自己的路径——auth/quota 判定成立即暂停。
- 链异步耗尽（后台走完全链才发现没 Key 可换）时，暂停回调带启动这次走链的那次失败的真实类别（`cmd/zrcin/llm_route.go` 记录 `owedPause`：auth/quota/timeout 三类都欠，切换成功即清欠，之后的耗尽按它自己的类别判定）——quota 耗尽的暂停渲染为「额度耗尽」，不会误报成「认证被拒」；超时启动的走链耗尽同样暂停，与同步路径一致。

**暂停动作**（`pauseForProviderFailure`）：停派发、暂停指挥官、取消在跑 run（意图落回待派发，报告与复核这类辅助运行一并取消——它们调用的是同一个故障模型）；只有 `POST /api/project/resume` 能恢复，恢复时机由人决定。原因句按分类固定措辞，不带模型服务的原始错误文本。

## 状态与恢复

暂停种类与原因落在项目的暂停状态里，操作员恢复（`POST /api/project/resume`）即清。模型故障没有独立的持久状态字段：恢复后下一次故障从头判断，没有跨恢复的去重或类别记忆。

## 运行窗口

`4zcontrol/runwindow` 只回答两个问题：某一时刻在不在窗口内、下一次开或关在什么时候。它不读时钟、不存东西、也不暂停任何工作——时钟由调用方传入，暂停由外壳执行。窗口是每日的启动时刻与暂停时刻加一个 IANA 时区；暂停时刻早于启动时刻时窗口跨午夜，两个时刻不能相同。配置带格式版本（`version`，现为 1），别的版本原样拒绝。停用的窗口（`enabled: false`）不限制任何时刻。

**配置**存在项目清单的 `run_window` 字段里，是项目级设置。项目面的两个接口：

- `GET /api/run-window` 返回 `{"run_window": <配置>|null}`。
- `PUT /api/run-window` 的请求体同上，`null` 清掉配置。配置先整体校验再落盘：任何字段不合法答 400 并带出错字段的原因，原配置不动；项目正在执行另一个操作（保存或删除）答 409。

**判定**（`internal/api/run_window.go`）有三个入口，都只在「允许 → 不允许」或反过来的切换上动作：

- 每个项目的定时器每 15 秒判一次（`WatchRunWindow`）。窗口边界是整分钟，到点之后在跑的执行最多再跑一刻钟。请求不触发判定：没有流量的项目到点照样暂停。
- 运行时挂载时判一次（`CheckRunWindowMount`）：窗口外挂载直接暂停；因窗口暂停的项目在窗口内重启则当场恢复。
- 保存配置后立刻判一次（`ApplyRunWindowChange`）：新表不含此刻就当场暂停，不等下一个 tick；清掉或停用窗口则释放窗口自己的暂停，不留「被窗口暂停、却没有窗口」的状态。

**暂停动作**（`pauseForRunWindowLocked`）：停派发、暂停指挥官、取消对外执行——意图运行与复测运行（`Lifecycle.CancelOutboundWithCause`，`internal/lifecycle/outbound.go`，原因码 `pause`）。报告与复核运行照常，它们不对外。暂停原因落清单（`pause_kind = run_window`），重启后仍认得出是窗口暂停的。

**恢复**只恢复窗口自己写下的暂停（`resumeForRunWindowLocked`）：操作员暂停、模型异常、重启暂停、尚未开始的项目都留给人。恢复走与「继续项目」相同的路径——先落盘、再恢复运行态。页面的「继续项目」对窗口暂停同样可用；操作员在窗口外手动继续后，要到下一次窗口关闭才会再次暂停。

**对其它模块**：窗口暂停也是一种项目暂停。复测是对外执行，窗口关闭时在跑的复测被取消，新的发起答 409，原因写明到启动时间后自动恢复（`internal/api/retest.go` 的 `retestPauseRefusal`）。

**状态与界面**：项目动作契约的 `state` 带 `kind = run_window` 与 `run_window_next_start`（下一次窗口启动时刻，RFC3339，带窗口时区的偏移），后者只在窗口暂停时出现。「继续」动作在窗口暂停下有自己的理由码 `paused_run_window`（可用，原因句写明到启动时间会自动恢复），不落进「人工暂停」那个默认分支。暂停原因那句话里不带时间戳，界面从结构化字段取时刻。控制台三处：项目设置页的运行窗口卡片（只读一行加编辑态）、页头的「窗口外」徽标、概览下一步一句里的「下次启动」。

**测试**：`internal/api/run_window_test.go`（关闭时取消哪些运行、只恢复自己的暂停、挂载的两种情形、跨午夜、路由与校验）、`cmd/zrcin/hub_runwindow_test.go`（启动时判定）、`web/tests/run-window.test.ts` 与 `web/tests/run-window-panel.test.ts`。

## WAF 识别与定点暂停

`4zcontrol/wafpolicy` 只做计算：`Evaluate` 把一轮证据（响应状态码、是否挑战页）按操作员给的两组状态码归成三态判定，`ShouldPause` 只在确认（封禁／挑战／限流）时给停驻。没有预置任何数值——识别项与出站最小间隔都为空的策略与未配置等价。策略带格式版本（`version`，现为 1）。

**策略**存在项目清单的 `waf_policy` 字段里（`internal/project/waf_policy.go`），是项目级设置。项目面的两个接口：

- `GET /api/waf-policy` 返回 `{"waf_policy": <策略>|null}`；清单里存了通不过校验的策略时原样返回，并带 `waf_policy_error` 说明原因。
- `PUT /api/waf-policy` 的请求体同上，`null` 清掉策略。先整体校验再落盘：状态码不在 100–599、同组重复、空白特征、负的 `slowdown_ms`、版本不对都答 400 并带出错字段的原因，原策略不动。

**判定**（`internal/wafwatch`）：每条保全下来的 HTTP 观察都交给它——日志在 `SaveCapture` 成功后调一次（`internal/api/journal.go` 的一行钩子，停驻逻辑在 `internal/api/wafwatch.go`）。输入两路：响应状态码对操作员配的两组；响应正文前 256 KiB 里是否出现任一特征（按子串，特征原样匹配）。挑战优先于封禁，封禁优先于限流。没有指纹输入，不改道、不换出口。项目没有策略时不判定；清单里的策略通不过校验时同样不判定，并记一条日志。

**停驻**只针对一个意图：登记一条人工等待（`kind: waf`、`reason: blocked|challenge|rate_limited`，请求文案写明原因、目标与「其余意图不受影响」），按取消原因 `waf` 取消当前运行。结算时 `waf` 与 `operator_wait`、`action_wait` 同属让出一家——等待留住，意图落回 waiting，项目的暂停闸不动。同意图已有未完成的 WAF 等待时不重复登记，一连串被封的请求只停一次；重复命中时文案点名「第 N 次」（计数来自同意图取消原因为 `waf` 的运行）。辅助运行（复核、报告、复测）命中时不登记等待——它们不是意图的当前运行——命中事实写进该运行自己的告警。操作员在等人工卡上点「风险已解除，继续派发」，走既有的 `POST /api/intents/{id}/operator/complete`，意图回待派发。

**控制面标记防伪造**：等待上的 `kind`／`reason` 只有控制面能写。执行者的人工请求入口把请求体里的这两个字段剥掉（`internal/api/access.go` 的钩子）——否则模型在请求里写 `"kind":"waf"` 就能伪造控制台的 WAF 徽标；登记处只接受空或 `waf`，且 `reason` 不能脱离 `kind`（`internal/store/operator.go`）。

**界面**：项目设置页的「WAF 识别」卡（只读列表加编辑态，含出站最小间隔）、等人工卡的 WAF 徽标与「风险已解除，继续派发」、运行行的取消标签「WAF 停住」。

**出站减速**：操作员点「风险已解除，继续派发」之后的那一轮按策略里的 `slowdown_ms`（出站最小间隔，毫秒；缺省或 0 不减速）把出站调用拉开。只减速，不改道、不换指纹、不暂停——减速期间再次确认命中，仍由上面的停驻停住意图。

- **派发处从账本推导**（`internal/wafwatch/slowdown.go` 的 `SlowdownOf`，调用点在 `internal/api/wafwatch.go` 的 `wafSlowdownFor`）：意图上带着一条已经了结的 WAF 人工等待（`kind: waf` 且已有完成时刻）的这一次派发，就是「继续」产生的那一轮。不另存标记，条件随等待产生、随等待消失；其余派发（普通派发、执行者自己请求的人工操作）一律不减速。
- **载荷随本轮请求走**（`4zcontrol/wafpolicy/slowdown_wire.go`）：类型 URL `type.googleapis.com/4zrcin.WafSlowdown`，值是 JSON `{"min_interval_ms": N}`，附在本轮 `RunTurn` 请求自有的 `extensions` 里（`internal/aop/client.go`）——协议只加不改，没有新增协议消息。间隔不为正就不附，其余回合与原来逐字节一致。控制面与节点扩展共用这一个包，线格式不会两头各写一份。
- **节点侧**（`4zcontrol/extension/wafslowdown`，在 `cyber-scan` 根装配）：引擎把本轮请求的 `extensions` 挂到工具调用的运行上下文上（引擎 fork 补丁 38、39，见 `../cyber-harness/FORK.md`），扩展在 `tool.before` 这一个出站关口读载荷，同一会话的出站调用彼此至少相隔一个间隔。载荷只属于本轮：同会话的下一轮不带载荷就不减速。子会话（子代理）开场时共享父会话的时间线，不会绕过间隔；读不出的载荷一律不减速。
- **运行行**记 `waf_slowdown: true`，图上的运行摘要行据此标「出站减速中」。

**测试**：`internal/wafwatch/wafwatch_test.go`（三条判定路径、无策略、非法策略、扫描上限）、`internal/api/wafwatch_test.go`（停一个意图、结算保留等待、去重、辅助运行告警、轮次文案、日志钩子、防伪造、写入门、两个接口）；出站减速：`internal/wafwatch/slowdown_test.go`（哪些派发减速、间隔多少）、`internal/api/wafslowdown_test.go`（经真实唤醒路径派发：继续的那一轮带间隔并落 `waf_slowdown`、普通派发不带、未配间隔不带）、`internal/aop/wafslowdown_test.go` 与 `internal/aopexec/wafslowdown_test.go`（载荷只在本轮请求里、透传到回合选项）。前端：`web/tests/waf-policy.test.ts`、`web/tests/waf-policy-panel.test.ts`、`web/tests/waf-wait-card.test.ts`、`web/tests/graph-run-summary.test.ts`。
