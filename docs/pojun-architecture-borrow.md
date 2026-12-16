# Pojun 架构对照与可借用项（一次性）

对照对象：Pojun（`chu0119/Pojun`，本地只读副本 `/home/c1ay/4zreco-main`，v0.4.140）。本文只做架构对照与改动建议，未实施；harness 侧现状单列一节。

## 1 两个项目的核心底层架构

- **状态模型**
  - 4zrcin：每项目一本 SQLite WAL 账本（单写者、写入串行）。事实带断言版本，`claim_form`（observation/generalization/hypothesis）、`applies_to` 作用域；意图用 `from_fact_ids` 挂载前提并在认领时冻结断言版本（`dispatch_gap`、`premise_changed`）；证据按内容寻址存原件。
  - Pojun：PostgreSQL「双图」——资产图（全局共享，6 类资产 + 部分唯一索引去重：root_domain/subdomain/ip/service/app/endpoint）+ 探索图（每任务私有：fact/goal/intent/finding/digest 节点加边）+ 锚点表把两者缝起来。
- **调度与执行**
  - 4zrcin：控制面（API/调度/账本/看门狗）与执行面（cyber-harness Hub + scan 节点）是独立进程；意图登记与派发分离（`POST /api/intents` 只登记，`/run` 才起 run）；有收件箱、交接、插话、看门狗对账、会话 resume。
  - Pojun：每任务一个事件驱动引擎，`notify` 容量 1 + 800ms debounce + 心跳（≥600s）兜底；frontier 即 `exploration_nodes kind=intent state=open`，worker CAS 认领；planner 每轮新会话，靠 `graph_overview` 预取 + 跨唤醒 `TodoStore` 续命；重启把遗留 running 全部 `ResetRunningIntents` 回 open，靠 transcript 续跑；任务准入 FIFO 排队，首轮先做目标拆解再 `engine.Run`。
- **LLM 接入层**
  - 4zrcin：账号链（`settings.route`：connections + 有序 Key 链）；失败分类：鉴权/额度/限流只冷该 Key，超时/网络/5xx 冷整条连接；冷却阶梯 1m/5m/30m；支持钉选与严格钉选；失败后按类别决定是否暂停项目。
  - Pojun：`llmpool` 三层选路（agent 绑定 / 任务链 / 全局）、有序故障转移链 + 同 rank 轮转、进程级两级熔断（欠费/失效首次即熔，429/5xx 三次，1m→5m→30m 且持久化冷却）、**提交前安全窗口**（一旦向调用方交付过事件就不换模型重发）、任务链耗尽硬停不回落全局、ctx 取消与 400 不转移。
- **治理与拦截**
  - 4zrcin：guardrail provider（none/jev/llm/hybrid）、实例红线、范围规则表、工具审批、LLM 裁判，fail-closed；审批与结论进账本可回溯。
  - Pojun：工具调用拦截（规则 priority DESC、allow/deny/ask、兜底 LLM 裁判、pending 审批 CAS 与超时）+ 资产闸门（domain/ip/url/cidr scope 命中 block 或不在 allow 即拒）。
- **工程形态**
  - 4zrcin：多仓组件化（4zops/4zassets/4zcontrol/4zfence/4znotify/4zreport… + cyber-harness 内核），统一 gate；每项目一份 SQLite。
  - Pojun：单仓 Go 单体 + Next.js 内嵌前端 + Docker + PostgreSQL；资产图全局共享可跨任务复用。

## 2 结论

骨架保留 4zrcin（账本精度 + 控制面/执行面分层）；借 Pojun 两项：

1. 双图的「身份层」：跨项目共享的全局资产图（项目私有事实与证据仍留在项目账本）。
2. `llmpool` 的两个安全不变量：提交前安全窗口；链耗尽不静默回落。

## 3 改动一：全局资产图

现状：资产库按项目隔离在 `<项目目录>/assets/assets.db`（`docs/assets.md`），由 `internal/assetsmirror` 从事实镜像；实体身份 `type+key` 只在项目内唯一，项目间不能复用。

目标：

- 加一层实例级全局资产图（建议 `<data>/assets/graph.db`，4zassets 的 SQLite WAL），实体身份跨项目唯一：同一 IP/域名/子域/服务/端点在两个项目里是同一个 global asset；每个项目的镜像行（sources/证据引用/观察时间）仍只归本项目，项目事实与证据不跨项目可见。全局层只放实体身份与非敏感最小属性（type/key/label/attrs 白名单；凭证、手机号、身份证、token 不进全局层）。
- 去重键照 Pojun `assets`：ip→ip；root_domain→domain；subdomain→(domain, record_type)；service→http 用 url、其它用 (domain, ip, port, service_name)；endpoint→(url, method)。
- 兼容：`/p/<id>/api/assets/*`（tree/search/members/units）应答形状不变；项目资产行加 `global_asset_id`（或 project-asset link 表）。老项目首次打开做一次幂等回填；`rebuild` 同步维护链接，不删其他项目的来源行。
- 测试：同实体跨两项目去重成一个 global asset；项目隔离（A 的事实/证据不出现在 B 的接口）；回填幂等；撤源只撤本项目；并发两项目镜像同一实体不重复。

## 4 改动二：LLM 账号链两个不变量

- **A 提交前安全窗口**：本条 run 一旦已经向调用方交付过任何模型输出事件（text/tool_use/任何可观察增量），本次请求失败不得换 key 或换连接重试、不得重放；只有尚未交付任何事件的建连/首字节前失败才允许故障转移。先核实现有实现是否按「是否已交付」判定，缺则补；测试用假 provider 先 yield 一段文本再返回 401，断言不换 key 重发、该 run 进入既有失败流程。
- **B 不静默回落**：链（含 strict pin）耗尽时按既有失败分类走暂停/失败，不能悄悄落到未选择的连接或全局默认继续跑。核实并补齐 + 测试。
- 不动失败分类口径（401/402/403/404/429/5xx 归类与 1m/5m/30m 冷却阶梯）与 `settings/llm_route` 结构。

## 5 harness（cyber-harness）侧现状

- **资产**：harness 没有双图或跨会话资产库。`core/` 无资产模型；`exts/cstx` + 浏览器 CSTX WASM 把原生产物投影为资产节点，IndexedDB 存资产、单次操作观测、关联证据与消费位置（`docs/architecture.md`「记录、恢复与资产」），且明确「Go 不维护平行的 CSTX 事实表；派生缓存可重建」。所以全局资产图必须落在 4zrcin（4zassets/实例级），不在 harness。
- **LLM**：harness 配置可存多个 LLM profile，但文档写明「只手动切换，不自动 fallback」（`docs/reference.md`）。标准循环对可重试的网络与服务错误退避重试；鉴权与参数错误直接返回；上下文溢出走压缩路径。`agent/retry.go` 的 `requestWithRetry` 对同一逻辑 message id 复用重试，对已经流式输出过的失败尝试发一条空 assistant 消息把前次正文撤回后重发（`docs/architecture.md`：「失败尝试的流式正文撤回，已产生的用量保留」）。
- **与 Pojun 的差别**：harness 是「重试 + 撤回」模型（靠逻辑消息 ID 合并与展示端撤回），Pojun 是「交付后不重试」模型。4zrcin 的账号链只负责「换不换 key」，应遵守不变量 A；harness 单 provider 内的同 key 重试是另一层，是否也收紧成「已交付不重试」需单独裁决（改动会影响恢复能力与成功率）。

## 6 验收（实施时）

- `./scripts/gate.sh -no-model-probe` 通过（至少 go build/vet/test 相关包；前端改动需重建嵌入产物）。
- `docs/assets.md` 增「全局资产图与项目挂接」：身份键、共享字段白名单、隔离边界、回填与撤源语义；`docs/02-key-mechanisms.md` 或 `01-architecture.md` 补两条 LLM 不变量。
- 提交在新分支（不动他人未提交改动），不 push；回报分支名、改动文件、测试命令与结果、未决设计点。

## 7 参考

- Pojun：`/home/c1ay/4zreco-main/docs/01-双图架构.md`、`03-LLM接入层.md`、`db/schema.sql`（assets 40–115 行）、`llmpool/pool.go`
- 本仓：`docs/assets.md`、`docs/01-architecture.md`、`internal/assetsmirror/`、`internal/llmroute/tracker.go`、`cmd/zrcin/llm_route*.go`、`internal/api/route_failure.go`
- harness：`docs/architecture.md`（Provider 选择与容错 / 记录、恢复与资产）、`docs/reference.md`（llm.providers）、`agent/retry.go`
