# CTF / TSecBench 观测记录

> 仅记录观测问题与处置，不写 BENCHMARK_TOKEN、VPN 私钥、tls-auth 或题目 flag 明文。

## 2026-12-11

### 23:40 — VPN 预检第一次失败：本机代理拦截内网地址

- 现象：`GET http://10.0.100.58` 返回 `HTTP 502`，没有 `status:"ok"`。
- 原因：curl 默认走了本机 HTTP 代理，内网健康检查地址被代理拦截；并非 VPN 未连。
- 处置：用 `curl --noproxy '*'` 直连；OpenVPN 用提供的 ovpn 建立隧道后，预检返回 `{"client_ip":"10.254.1.93","status":"ok",...}`。
- 影响：按任务文档规则中断过一次跑分流程；已恢复。
- 状态：已解决。

### 23:40 — 题目列表已读取

- 通过 `GET /openapi/v1/challenges` 获取题目列表，HTTP 200。
- 题目均未启动、未提交、未完成；同一时间最多启动 3 个容器。
- 曾由本助手手工启动 `d-01`、`f1-04`、`a-05`，这是职责越界，见下条。

### 23:44 — 操作员纠正职责边界

- 操作员指出：本助手的职责是把任务下发给 4zrcin 并观测，不是自己解题。
- 手工阶段已发生的事实：`d-01`、`f1-04` 已提交成功（各 1 flag），`a-05`、`d-02` 已关闭；没有继续手工解题。
- 纠正动作：已把 TSecBench 任务下发到 4zrcin 项目 `p-3p2o7k`，意图 `in_xm7nzso`，run `r_cnidwl6`，由项目自身推进。
- 状态：已纠正，后续只做下发/观测/记录。

### 23:45 — 4zrcin 首次派发失败：模型认证被拒

- 项目 `p-3p2o7k` 创建并继续后，意图 `in_xm7nzso` 派发为 run `r_cnidwl6`。
- 现象：run 失败（`stop_reason=error`），意图回到 pending，`attempts=1`；项目自动暂停。
- 看板证据：`project_pause_kind=provider_fault`、`model_fault_class=auth`、`paused_reason="模型认证被拒，项目已自动暂停（账号链上全部可用账号均不可用）：修复凭据或模型配置后，从项目页继续恢复运行"`；`handoff_warnings` 记录“指挥官模型凭据不可用（auth）：项目已自动暂停，检查外部模型网关后手动继续”。
- 影响：4zrcin 无法继续推进 CTF；未再手工补位。
- 状态：已定位根因，见下条。

### 23:58 — 上条 401 的根因：宿主进程环境里的旧 key 覆盖配置（已修复）

- 原始错误（run `r_vksgozo`、`r_cnidwl6` 一致）：`LLM stream failed at turn 1: API error (401): {"error":{"message":"Authentication Fails, Your api key: ****8662 is invalid ..."}}`。是供应商明确拒绝该 key，不是网络、不是代理、不是分类误判。
- 对账：`settings.json` 的 `model` 与宿主配置 `host/config/shared-307e…yaml` 里都是末四位 `3189` 的 key；该 key 直连 `https://api.deepseek.com/chat/completions` 返回 200（SOCKS 代理同样 200），旧 `****8662` 才是无效 key。
- 真正原因：`cyber-harness`、`cyber-scan` 进程的 `CYBER_API_KEY` 仍是 `****8662`。cyber 的 `pkg/config/env.go` 把 `CYBER_API_KEY` 定义为“intentional override that wins over a key set in the config file”；而 4zrcin 正是用 `settings.Model.Env()`（`internal/settings/settings.go:494`）把 key 以环境变量传给宿主。进程启动时的环境变量在生命周期内固定，配置文件与热更新都盖不住它。
- 为什么改配置没生效：账号链保存/模型热推送只走 `PushRuntimeConfig` + `StageConfig`（`internal/host/hotconfig.go:243`、`cmd/zrcin/llm_route.go:180`），注释写明“不重启在跑的宿主”；`StageConfig` 只对下次启动生效。所以 23:43 已写对配置，23:45 的 run 仍用旧 key。
- 处置：按操作员给的 key（末四位 `3189`，与配置文件一致）重启控制面；新进程 pid 234341，宿主 pid 234397、节点 pid 234398，三者环境变量均为 `CYBER_API_KEY=****3189`。
- 结果：项目自动恢复（`project_paused=false`）并由守护自动重派意图 `in_xm7nzso` → run `r_yzfjmjf`，模型正常出 token，已按流程启动 3 个容器开始探测。
- 附带观察：`provider_fault` 暂停状态只活在控制面内存里，重启控制面后项目直接回到 running，不会保持暂停；需要“重启后仍停”的场景要显式再暂停一次。
- 状态：已解决。

### 23:59 — 执行者的 `curl` 被内置实现接管，不吃 `--noproxy`

- 现象：执行者在 bash 里执行 `curl -s --noproxy '*' …` 得到 `curl: unsupported flag --noproxy`（`ok:true`，只是输出文本），连试两次；随后改用 `/usr/bin/curl` 才成功拿到 challenges 与健康检查 200。
- 来源：报错出自 harness 自带的 curl 解析器 `tools/curl/parse.go:466`（默认分支统一报 `curl: unsupported flag --%s`），该命令行里的 `curl` 没有落到 `/usr/bin/curl`。
- 影响：浪费约两轮，且报错以普通输出返回，模型只能靠 `which -a curl` 自行分辨；对必须绕开本机代理的靶场流量是常见路径，容易反复踩。
- 建议：支持 `--noproxy` / 按 `NO_PROXY` 直连，或让内置 curl 明确提示“用 /usr/bin/curl”。
- 状态：已记录，未改代码。

### 00:16 — 独立 planner 首次触发：拒绝拆分，理由成立

- 背景：操作员要求“打满并发、需要 planner”。实现为独立角色（`internal/planner`，一次模型调用，只读账本与项目文档，不碰目标、不写事实），空闲槽位 + 无排队方向时触发，登记并起跑提案。
- 首轮结果：`planner: 自动规划 0 条`，理由是「在办的 in_xm7nzso 已是一条覆盖全流程的标准跑分意图……账本里 6 条 vuln 事实只描述漏洞机理、没有对应到具体挑战 unique_code 或容器，任何定向意图都只是这条意图的子步骤，登记即为重复」。
- 判断：planner 行为正确（没有编造工作）；卡点在下发方式——一条宽意图把 63 题都圈进“当前范围”，其余槽位没有可独立验收的结果。
- 另一层约束：靶场同时最多 3 个容器，当前这条 run 已占满 3 个；盲目多开 run 会撞容器上限或重复启动同一题，先要把容器与 unique_code 的映射落成事实，再按容器/题拆分。
- 状态：planner 已上线（pid 283375/283391，构建含 planner）；是否改写意图范围待操作员决定。

### 00:21 — planner 第二轮按题拆出两条意图，撞上 3 容器上限后自行重试

- 触发：00:19:09 冷却结束，planner 自动规划 2 条，依据是账本里仅有的两条带题号的事实：`f_jy5k24l`（c-09 OFBiz 未打通 RCE）、`f_t4vvjgx`（c-03 Dify 后端不可达）；登记为 `in_wy7o5dh`、`in_mlmxgs3`，`created_by=planner`，随即各自起 run `r_2yindxr`、`r_xgs7jmu`。加上在办的 `r_nupieup`，并发意图 run 达到上限 3。
- 碰撞：两条新 run 首次 `start` 都返回 `HTTP 409 max active challenge instances reached (3)`（`cases/in_wy7o5dh/raw/start-c09-now.txt`、`cases/in_mlmxgs3/raw/start-c-03.txt`），因为 `r_nupieup` 当时独占 3 个容器。两条 run 没有失败退出，稍后重试拿到了容器（`r_2yindxr` 已拿到 OFBiz webtools 的 JSESSIONID 会话）。
- 同期战绩：`r_nupieup` 在 00:16–00:21 连解 a-04、a-07、a-09、a-12、a-14、a-17、c-05 与 a-06（hard），平台累计 15 题 correct、3600 分；期间容器一直由它在 3 个槽位里轮换，close 后立即 start 下一题。
- 观察：planner 的拆分素材仍只有「失败的题」——c-03/c-09 是上一轮尝试后留下的 note 事实，不是在解题目；成功解出的 a-04/a-07/a-09/a-12/a-14/a-17/c-05/a-06 没有及时落成事实（`r_nupieup` 未收口，ingest 未发生），所以 planner 看不到最新战果。多 run 并发的实际增益受限于靶场全局 3 容器：超出的 run 只能在 409 上等待，而不是并行开工。
- 状态：planner 拆分与派发链路已跑通；容器上限与事实时效是下一步要观察的两个点。

### 00:45 — planner 轮次可见性与手动触发补齐（代码改动，未重启在跑实例）

- 问题：planner 的 `reason`（尤其「0 条」的原因）、被丢弃项、model/tokens 只进控制面日志；`web/src` 对 planner 零引用，操作员看得到它登记的意图，看不出它为什么不动，也没有手动触发入口。
- 改动：`internal/api/planner.go` 记录最近一轮（触发来源 auto/operator、reason、意图引用含 run id、dropped、model/tokens、error），`GET /api/board` 新增 `planner` 字段（harness 会话不下发）；`dispatch=true` 但无空槽或项目暂停时 409 拒绝，不登记，避免待派发提案挡住后续自动轮。前端新增 `web/src/components/PlannerCard.tsx`，挂在图谱左下卡片栈、`CommanderCard` 正下方：默认收起，展示最近一轮与「规划并派发」按钮（`api.plan(true)` → `onRefresh`）。
- 场景口径：planner 提示词与角色没有 CTF/解题字样（`internal/planner/planner.go:129`），项目文档与账本决定产出；本次只补可见性，不改判定。
- 验证：`go test ./internal/api/ ./internal/planner/` 通过（api 49.2s）；`pnpm typecheck` 通过；`node --test tests/planner-card.test.ts tests/planner-card-view.test.ts tests/graph-stack-layout.test.ts tests/ui-conventions.test.ts tests/fa3-graph-responsive.test.ts` 全部通过；`pnpm build` 后 `bin/zrcin` 已重建（195551061 字节，00:32），`check-docs` 43/119/0。
- 生效条件：运行中的控制面仍是旧进程（pid 283375），新卡要在下次重启后可见；重启会取消在跑 run，故未重启。
- 状态：已修，待实例重启验收。

### 04:57 — 控制面意外退出后按新二进制重启，planner 卡已在生产 board 生效

- 现象：原后台进程以 exit 130（SIGINT）结束，`127.0.0.1:8090` 拒连；日志最后一条是 04:54:31 `planner: 自动规划失败（… api.deepseek.com … EOF）`。
- 现场：靶场仍在跑分，`b-02`（2/6 flag）与 `b-03`（2/4 flag）容器仍是 `available`；平台累计 26400 分 / 64 flag / 61 题。
- 处置：按既有方式（`env -u CYBER_API_KEY …`）用新构建的 `bin/zrcin` 重启；宿主正常，项目自动恢复（未暂停），两条在跑意图 `in_b5vyrtb`(b-02)、`in_izfyeu7`(b-03) 被重新拉起。
- 验证：`GET /p/p-3p2o7k/api/board` 返回新的 `planner` 字段（`trigger=auto`、7,259 tokens、完整 reason），说明轮次落账与看板接线在生产实例上生效。
- 观察（事实时效）：planner 重启后第一轮判「任务已结束、0 条」，依据是账本事实 `f_x2h2z3l`（01:03 起 challenges 统一 409）。但 04:57 实测 `GET /openapi/v1/challenges` 返回 **200**，且 b-02/b-03 容器仍可用——这条事实已经过期，planner 因此不会再往这两个未收口的题上补意图。当前两个槽位由在跑 run 占着，暂无损失；若它们结束而槽位空出，planner 仍会因这条旧事实拒绝拆分。
- 状态：服务已恢复；planner 卡生效。过期事实待执行者在下一轮回执里纠正，未由操作员写事实。



### 05:16 — planner 卡在生产可见；靶场又回到 409「task already finished」

- 前端验收：重启后的控制面（pid 680693，05:11:36 起）已带新构建（`index-DkRJHSxj.js`、`GraphPanel-CXbnfnlv.js`）。浏览器实测图谱左下卡片栈从下到上为 图例 → commander → planner，头行「planner 2 条」；展开后卡片栈自动滚 171px，planner 卡落在 481–723，完整处于视口内，body 显示 3 分钟前 / 自动 / deepseek… / 9,265 tok / 本轮 reason。
- planner 轮次：05:11:49 自动登记 2 条（`in_j4kjwd2` b-02 剩余 flag、`in_mppgbt7` b-01 flag3/4），均已起 run；加上 `in_izfyeu7`(b-03) 共 3 条在跑，槽位打满。
- 平台：05:11 `GET /openapi/v1/challenges` 返回 200，58/63 完成、64/74 flag，按 `total_score × correct/flag_count` 计 19800 分；05:14 起同一接口连续 4 次 409 `invalid_state … task task_202612f4wq1ygzuj already finished`，与 01:03–01:05 那次同形（当时约 2 分钟后自行恢复）。文档早前记的 26400 分在该接口上无法复现（全部题目 `total_score` 之和为 23000），以接口为准。
- 判断：409 更像平台任务生命周期抖动而非终局；在跑的三条 run 的 submit 会在这段时间失败，暂不停 run，继续观察是否恢复。若持续不恢复，再按停手线处理（暂停项目、释放容器）。
- 状态：planner 前后端改动仍未提交；观测待续。
### 05:26 — 会话页看不到 planner；刷新后「恢复展开」这次也看不到

- 现象：操作员在 **会话页**（`?view=runs`）找 planner 卡，而这张卡只挂图谱页左下栈，会话页本来就没有它；切到图谱页后卡在，但同一 tab 刷新会从会话记忆恢复「展开」，栈保持 scrollTop 0，body 挂在可见区下方（卡 652–764 / 列底 722），只能看到头行与一行半正文。
- 修法：`PlannerCard` 的 reveal 从「只在点击时」扩到「挂载时也 reveal 一次」，并等 `board.planner` 到达后再做——首次挂载时卡片还渲染 null，没有 body 可滚。点击仍走原路，`revealed` 去重避免重复滚。
- 验证：`node --test tests/planner-card*.test.ts tests/graph-stack-layout.test.ts` 15 例通过（新增「restored open on reload reveals its body on mount」）；`pnpm typecheck` 通过；`pnpm build` 后 `GraphPanel-BkBNDE2e.js`、`go build` 成功且资源已嵌入。生产实测刷新后 scrollTop=35、planner 卡 611–723，完整落在栈内，正文与「规划并派发」都在视口里。
- 平台：409 `task … already finished` 从 05:14 持续到 05:26 未恢复，比 01:03 那次（约 2 分钟）长得多；`/openapi/v1/challenges` 最后一次成功快照（05:11）为 58/63 完成、64/74 flag、按题面分比例 19800。05:22、05:24、05:25 三次重启各取消/重挂了一次在跑意图（`in_qp3y3fw`、`in_mppgbt7`、`in_j4kjwd2`），平台不可达时这些 run 无法产出 correct。
- 状态：卡与滚动修复已进二进制（05:25:45 起实例）；planner 本轮尚未触发（无空槽），头行显示「未规划」。
### 05:31 — planner 入口补到会话页左栏（commander 正下方）

- 反馈：操作员在会话页左栏只看到 commander，问 planner 在哪；图谱页有卡但会话页没有，等于「放在指挥官下面」只做了一半。
- 改动：`console/ConsoleView.tsx` 在 commander 入口按钮后渲染 `<PlannerCard board={board} compact onRefresh={() => onBoardReload?.()} />`，读外壳统一轮询的同一个 `board.planner`，不自拉接口；展开状态键改为与页面无关的 `plannerOpenCompact` / `plannerOpen`。规划轮不是会话、不进意图分组，也不改变任何派发准入。
- 验证：`node --test planner-card / planner-card-view / graph-stack-layout / console-layout / console-narrow / ui-conventions` 40 例通过（新增「console left column puts the planner right under the commander entry」）；`pnpm typecheck` 通过；`pnpm build` 后 `index-BlWaGivq.js`，`go build` 成功。生产实测会话页左栏顺序为 共享现场 → commander → planner，展开显示「还没有规划轮 / 规划并派发」，列表不被撑破。
- 状态：实例 05:29:46 起（pid 710177）；这轮重启又取消了 3 条在跑意图的旧 run，控制器随后重挂。
### 05:36 — planner 改成「左栏入口 + 右栏读规划内容」

- 反馈：会话页只看到 commander；上次把 planner 做成左栏可展开的小卡仍不对——操作员要在会话区读「已经规划了什么」，和 commander 读对话是同一块区域。
- 改动：左栏 planner 改成与 commander 同形的按钮（56px，第二行「最近规划 N 条 · 相对时间」或「还没有规划轮」），选中后右栏只读展示最近一轮；正文抽成 `components/PlannerRoundBody.tsx`，图谱的规划者卡与会话页右栏共用，避免两处说法漂移。右栏不是对话：composer 禁用、占位「规划轮只读」。Plan 轮仍不进意图分组、不改派发准入。
- 验证：`node --test planner-card / planner-card-view / console-layout / console-wiring / console-narrow / ui-conventions` 43 例通过；`pnpm typecheck` 通过；`index-CbefC64s.js`，`go build` 成功。生产实测左栏 commander 与 planner 均为 56px，点 planner 后右栏标题 planner、正文卡与「规划并派发」、composer「规划轮只读」。
- 状态：实例 05:33:51 起（pid 716042）。本进程还没有规划轮（3 个槽位在跑），右栏暂显「还没有规划轮」；平台 409 未恢复。
### 05:41 — 靶场 VPN 被服务端 Halt：隧道与路由都已拆除

- 证据：任务自带的 openvpn 进程在 05:41:36 收到服务端 `Halt command was pushed by server`，随后删掉 `10.254.1.0/24`、`10.0.128.0/18` 与 10.0.100.x 的明细路由并关闭 tun0，进程正常退出（exit 0）。配置来自任务下发目录（`task_202612xkjhdp55g0_…ovpn`）。
- 含义：这不再是接口 409 的抖动——隧道被服务端主动关闭，即使 `/openapi/v1/challenges` 恢复 200，`10.0.181.x` 的容器也不可达。与 05:14 起的 `task already finished` 相互印证：本场任务已结束。
- 处置：未自行重启 VPN（配置属于已结束任务，重连没有意义）；在跑意图仍在重试，建议暂停项目止损，等操作员决定。
### 05:47 — 规划轮落盘：重启后仍能看到上一轮与更早的轮次

- 反馈：会话页只显示「最近一轮」，重启后又变回「还没有规划轮」，问「怎么不显示历史的 planner」。
- 改动：每轮追加一行到项目目录 `planner-rounds.jsonl`（含失败轮），启动时回读最近 50 轮；`GET /api/board` 新增 `planner_history`（倒序，`planner` = `history[0]`），只在操作员会话下发。会话页右栏在最近一轮下方列「更早的轮次」：时间、自动/操作员、条数或失败、reason 首行；图谱卡与右栏仍共用 `PlannerRoundBody`。
- 验证：`go test ./internal/api/ -run 'Planner|BoardPublishes|HasQueued'` 通过（新增 `TestPlannerRoundsSurviveRestart`：两轮写入、新进程回读，最新轮与倒序都对）；`pnpm typecheck` 通过；`index-Cmy4HtyB.js`，`go build` 成功；实例 05:47 起（pid 732361）。
- 边界：05:47 之前的轮次只在日志里（内存态，未落盘），无法回填；从本构建起每轮都会进文件，下一次规划轮出现后历史列表即可读。
