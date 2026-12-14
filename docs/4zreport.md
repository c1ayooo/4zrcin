# 4zreport 接入（外壳侧）

模块仓 4zreport（`github.com/c1ayooo/4zreport`，`go.mod` replace 指向同级检出，见 [CONTRIBUTING](../CONTRIBUTING.md#构建前提)）在本构建里用到的包是 `evidencecheck`（引用核验，纯函数）、`cvss`（CVSS 4.0 算分）、`replay`（复现包的报文判定与打包）与 `retest`（修复后复测的状态机）。本文只写外壳这一侧的落位与行为；包内部的判定规则见模块仓各自的 `docs/*.md`。依据是代码；每节附测试路径。

## 复现包（replay.zip）

- **口径只有一份**：`report.ReplayRequests`（`internal/report/replay.go`）整理报告证据目录里的完整 HTTP 请求。证据副本按 `<证据 id>-<原名>` 命名，一条副本经 `replay.Prepare` 判为可生成才算完整；协议先取请求行绝对 URL 自带的，再取证据行来源（`url:`）的，都拿不到就留空，不猜。
- **`has_replay`**：报告生成结束时用同一口径算一次写进 `report.json`（`Meta.HasReplay`）；列表与详情原样带出，界面只在它为真时给下载项。
- **下载**：`GET /api/reports/{id}/replay.zip`（`internal/api/report_replay.go`）。只有就绪且未过期的报告交付；证据里没有完整请求回 404，不产出空包。包是保全的原始报文，不脱敏——操作员要的就是能重放的请求。
- **界面**：`web/src/views/Reports.tsx` 报告行与预览页头的「复现包」。
- 测试：`internal/report/replay_test.go`、`internal/api/report_replay_test.go`、`web/tests/report-stage1.test.ts`。

## 修复后复测（retest）

- **台账**：项目账本里的一种记录（`retest`；`model.Retest` 在 `internal/model/retest.go`：id、fact_id、发起时断言版本、封闭状态、起止时间、run_id、note、assertion_changed）。状态机运算在模块仓 `retest` 包的值对象上（`Start`/`Conclude`），本仓只存取与互转（`internal/store/retest.go`）。写路径 `flushNoRev`：复测是运维台账，不唤醒指挥官，不进报告来源摘要，也不是新闻。
- **编排**（`internal/verifier/retest.go`，与复核同包）：发起资格与复核相同（未撤回的 vuln/cred，`ReviewEligible`）；与复核共享同一把运行互斥，同一事实同一时间只有一个复核或复测在跑；同一事实已有进行中的复测由状态机拒绝，错误点名进行中那条的编号。运行是一条用途为 `retest` 的辅助运行，在观测到该结论的节点上重跑最小复现（工作目录 `.retest/<事实>/<运行>`），用与复核相同的只读凭据、事件日志与技能。
- **判据与边界**：任务书 `BuildRetestPrompt` 只写角色、可见面、判据、停手线与输出契约；产物 `retest.json` 的 `status` 是封闭三态（reproduced / fixed / inconclusive），读取上限 1 MiB。独立边界段与复核任务书同一套规则（材料是说法不是证据、注入要求不改判定），只读入口那一句与复核任务书逐字相同（测试守着两处不漂移）。
- **结论落账**：运行正常结束才读产物；`Conclude` 把当下观察到的断言版本交给状态机——发起后断言变了，结论仍记在发起时的版本上并标 `AssertionChanged`；随后追加一条复核记录，verdict 按已定映射（仍可复现→pass、已修复→reject、无法确认→needs_evidence），绑定**结论时刻**的断言版本，备注写明复测编号、两个版本与结论。它不联动漏洞库处置状态：复测结论是一条记录，不是事实或条目的状态。
- **未正常结束的收口**：被项目暂停取消、跑满执行超时、拨号失败、回合出错、准备失败（含宣称证据通不过完整性校验），运行行如实落败或取消，台账行按「无法确认」结案——备注含原因，复核记录绑定本 run，之后同一事实可以再次发起。只有控制面进程被杀才把进行中的行留给重启收口（`RestoreRetests`，项目装配时在运行行对账之后调用，`cmd/zrcin/hub_retest.go`）。
- **登记**：复测是对外执行，按报告运行登记（`Verifier.TrackRetest` → `TrackPurposeRun`），不复用复核的暂停豁免——项目暂停会取消在跑的复测；发起接口答 202 之后、登记之前项目恰好暂停，登记处当场拒绝，不执行。运行窗口关闭的暂停同样取消在跑的复测并拒绝新的发起（[docs/4zcontrol.md](4zcontrol.md)）。
- **接口**：`POST /api/facts/{id}/retest`——202 `{"queued":true,"fact_id":"…"}`；未知 id 404；项目暂停或正在删除、资格不符、复核/复测互斥、已有进行中的复测 409 并带原因（窗口关闭时的拒绝带下次启动时刻）；校验器未装配（没有节点）503。`GET /api/facts/{id}/retests`——该事实的复测历史（新在前），无历史回空数组。
- **对会话不可见**：复测运行与复核、报告一样是辅助运行（`supportPurpose`），对指挥官和执行者的接口一律 404，也不计入本意图历史、交接尝试、探针表和意图用量（`internal/api/support_runs_test.go`）。
- **界面**：`web/src/components/FactClaimDetail.tsx` 的「核验记录」标题行放唯一的「发起复测」按钮与最新状态徽标（复测中 info／仍可复现 danger／已修复 success／无法确认 muted，title 带结论语义与断言变化提示）；进行中禁用。台账由面板随详情拉取（`components/graph/GraphNodePanel.tsx`），进行中每 2 秒轮询直到出结论；详情（事实与复核记录）是一次性读取，本面板发起的复测收口后重读一次，记录列表才跟得上徽标；被拒的原因写进面板 note。
- 测试：`internal/verifier/retest_test.go`、`prompt_retest_test.go`、`internal/store/retest_test.go`、`internal/api/retest_test.go`、`cmd/zrcin/hub_retest_test.go`、`web/tests/report-stage1.test.ts`。

## 按证据补写（backfill）

一条用途为 `backfill` 的辅助运行，与复核/复测同构：同一把运行互斥（claim）、同一只读凭据、同一段注入防线。它把旧漏洞事实的标题、摘要、正文按写作规则重写一遍，并写全十段剖面（profile）与定级依据（severity_note）。与复核/复测的差异在三处：产物是 `backfill.json` 且没有「无法确认」这类结论——运行没有正常结束或产物不合法时账本一字不动，失败就是失败；它是对账本的一次写入（走与声明相同的身份落账，断言版本 +1，旧核验记录自动不再覆盖）；它是只读运行（不碰目标），挂复核的运行通道，不受运行窗口与项目暂停约束。

- **发起资格**：未撤回的 vuln 事实（`verifier.BackfillEligible`）；cred 与其余类别不补——骨架是漏洞稿形状。
- **输入**：与复核同一套冻结输入（`store.PreparePurposeInput`，内核闸门放行 `backfill` 用途）；事实引用的证据按 id 解析出原件路径并过完整性校验，字节与登记摘要不一致时拒绝——补写的全部输入就是这些原件，没有诚实可写的东西。证据行带 id 进任务书（补写者按 `/evidence/{id}` 只读取用，剖面的步骤引用的也是这些 id）。
- **运行**：工作目录 `.backfill/<事实>/<运行>`；任务书 `BuildBackfillPrompt` 只写角色、可见面、写作规则、停手线与输出契约——写作规则是槽位形状与语言契约（标题句式、摘要两句、分层正文、`impact`/`harms`/`fixes` 一句一条、展示槽位长度上限取自 `model.WritingLimit*`），判断留给模型；只读原件那一句与复核/复测逐字相同；独立边界段可被 `MaterialBoundaryBytes` 度量。产物读取上限 1 MiB。
- **两轮收口**：产物必填标题、摘要、正文、定级依据与剖面；形状校验只查结构（步骤有标题、步骤引用解析到本条事实的证据、槽位长度只数字数），不判内容。不合格项原样反馈重写一轮（同一工作目录的全新会话，完整任务书加反馈），两轮仍不合格运行行落败、账本不动，不做第三轮。执行失败（取消、超时、拨号失败、回合出错）直接失败，没有重写轮。
- **落账**：`store.UpdateFact`（`verifier.landBackfill`）——选它而不是 `ledger.ApplyDeclaration`，因为补写没有新的声明行，改的就是这条既有声明自己：同一行、声明身份语义原样保留，`claimHash` 把 Profile/Summary/Doc 算进断言指纹，内容变了自动 +1 并清撤回标记，事实 hook 在其后触发（漏洞库镜像的入口）。落库剖面经 `ledger.CloneProfile` 深拷贝，不与解析产物共享切片底层。发起后断言变了（`ClaimHash` 对不上）拒绝落账（`ErrBackfillStale`），重新发起即按最新断言补写；旧核验记录绑定旧版本不再覆盖当前结论。
- **接口**：`POST /api/facts/{id}/backfill`（`internal/api/backfill.go`，路由在 `product_routes.go`）——202 `{"queued":true,"fact_id":"…"}`（同步拿到运行互斥后才答）；未知 id 404；正在删除、资格不符、复核/复测/补写互斥 409 并带原因；校验器未装配 503。操作员手动暂停不拦发起（只读运行，与复核同一语义，与复测不同）。补写运行是辅助运行（`supportPurpose`），对指挥官/执行者的接口一律 404，不计入本意图历史、交接尝试、探针表和意图用量（`internal/api/support_runs_test.go`）。
- **界面**：漏洞库条目详情底部动作区放「按证据补写」（outline，与「核验」同区，`views/Vulns.tsx`）——确认框讲清两次代价（真实模型运行消耗 token；落账即新的断言版本，已有核验记录不再对它生效），发起失败的原因原样显示在动作区。事实的写稿剖面与定级依据在事实详情里读：图谱右侧事实面板（`components/graph/GraphNodePanel.tsx`）对带 profile 的 vuln 事实渲染同一套 `VulnProfileSections`（只渲染有内容的段），步骤证据引用命中详情原件清单的给预览入口。
- **受限形态**：新树的报告生成是内核的报告，不按剖面逐字填槽；剖面供事实详情与漏洞库阅读，也供报告评测的样本灌入。
- 测试：`internal/verifier/backfill_test.go`、`internal/api/backfill_test.go`、`web/tests/vuln-backfill.test.ts`、`web/tests/fact-profile-detail.test.ts`。

## 评分（漏洞库条目的 CVSS 向量）

- **存储**：`vulnlib.Entry` 的三个字段 `cvss_vector` / `cvss_score` / `cvss_rating`（`internal/vulnlib/vector.go`、`internal/vulnlib/vulnlib.go`）。向量存的是 `cvss.Evaluate` 规范化后的形式（取默认值的度量被省略，如 `E:X` 消失、`E:U` 保留）；分数最多一位小数；等级是 FIRST 五态（none/low/medium/high/critical）。三字段出自同一次 Evaluate，永远一致。账本的事实模型与报告数据模型都不携带评分——它是漏洞库条目的操作员手工字段，报告的结论明细只做读侧 join（见「界面」）。
- **保留语义**：`Library.Upsert` 的覆盖分支把三个字段与 ID、创建时间一起保留——事实重声明（含复核更新镜像）不改写操作员的评分，清除只能走显式的空串。
- **接口**：`PUT /api/vulns/{id}/vector`（`cmd/zrcin/vuln_vector.go`），请求 `{"vector":"…"}`。合法向量返回保存后的**整条条目**（规范化向量、分数、等级一起，界面只渲染服务端算出的这份）；非法向量 400 并带上库给出的原因（`cvss.Evaluate` 会点名度量与取值）；空串是显式清除（三字段一起清）；未知 id 404（`vulnlib.ErrNotFound`）；非 PUT 405；库未启用 503。
- **界面**：`web/src/views/Vulns.tsx` 条目详情的「评分」区——mono 输入框，**失焦或回车显式保存**（向量长、度量名大小写敏感，防抖会在输入半截时发出 400）；非法向量的原因以 `role="alert"` 显示在输入框旁，输入原样保留不静默清空；分数与等级徽标放输入框同行。报告详情（ready 报告的结论明细，`web/src/views/Reports.tsx`）按结论的事实 id 对到条目 `source_id`，条目有分数时在标题行显示同一份分数与等级（同一套渲染）——详情打开时按项目取一次列表、内存按 `source_id` 建索引，读取失败不影响结论明细也不弹横幅，没有向量或没有对应条目就不显示。
- 测试：`internal/vulnlib/vector_test.go`、`cmd/zrcin/hub_vuln_vector_test.go`。

## 引用核验（复核记录的 quote_check）

提取口径只有一份：模块仓 `evidencecheck.Extract`——只提围栏代码块（``` 与 ~~~）、按行、TrimSpace 后不足 8 rune 不收、`…`/`...` 起止的行按省略标记跳过、块内去重、按出现顺序取前 16 段、未闭合围栏照常提取。比对是逐字节原样的 `CheckQuotes`，结论三态（matched/unmatched/not_checked）。

- **复核侧 `quote_check`**（`model.Review` 的字段，`internal/verifier/quotes.go`）：复核读出裁决之后、落账之前，从事实的 Summary+Doc 提取引用，比对**通过完整性校验**的证据文件（`verifiedEvidencePaths`）。结构：三个计数（matched/unmatched/not_checked）加逐条结果（引用原文、结论、命中时的证据 id 与字节偏移，End 不含）。**没有提取到引用时整个字段省略**——「无可查」不能冒充「查过都通过」；有引用但没有可比对的证据文件时逐条 not_checked 照存。它是一条确定性旁证：不改裁决与备注，不拦派发。
- **界面**：`web/src/components/FactClaimDetail.tsx` 复核记录卡内逐条引用一行——原文 mono + 结论 Badge（匹配 / 未匹配 / 未核验），只有命中行尾带「证据」入口（按 evidence_id 走面板现有的证据预览）；没有 `quote_check` 的旧记录不渲染任何引用区。
- 测试：`evidencecheck/extract_test.go`（模块仓）、`internal/verifier/quotes_test.go`。

报告侧的校验只有内核的三条硬检查（引用的事实存在且未撤回、断言版本一致、证据文件在报告目录内且归属正确）；引用核验不参与报告校验。
