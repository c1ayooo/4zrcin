# 4zreport 接入（外壳侧）

模块仓 4zreport（`github.com/c1ayooo/4zreport`，`go.mod` replace 指向同级检出，见 [CONTRIBUTING](../CONTRIBUTING.md#构建前提)）提供四个可组合的包：`evidencecheck`（引用核验，纯函数）、`cvss`（CVSS 4.0 算分）、`replay`（复现包与脚本）、`retest`（复测状态机）。本文只写外壳这一侧的落位与行为：台账形状、接口、编排与界面；包内部的判定规则见模块仓各自的 `docs/*.md`。依据是代码；每节附测试路径。

## 评分（漏洞库条目的 CVSS 向量）

- **存储**：`vulnlib.Entry` 的三个字段 `cvss_vector` / `cvss_score` / `cvss_rating`（`internal/vulnlib/vulnlib.go`）。向量存的是 `cvss.Evaluate` 规范化后的形式（取默认值的度量被省略，如 `E:X` 消失、`E:U` 保留）；分数最多一位小数；等级是 FIRST 五态（none/low/medium/high/critical）。三字段出自同一次 Evaluate，永远一致。账本的事实模型与报告数据模型都不携带评分——它是漏洞库条目的操作员手工字段，报告的结论明细只做读侧 join（见「界面」）。
- **保留语义**：`Library.Upsert` 的覆盖分支把三个字段与 ID、创建时间一起保留——事实重声明（含复核更新镜像）不改写操作员的评分，清除只能走显式的空串。
- **接口**：`PUT /api/vulns/{id}/vector`（`cmd/zrcin/hub.go` 的 `serveVulnVector`），请求 `{"vector":"…"}`。合法向量返回保存后的**整条条目**（规范化向量、分数、等级一起，界面只渲染服务端算出的这份）；非法向量 400 并带上库给出的原因（`cvss.Evaluate` 会点名度量与取值）；空串是显式清除（三字段一起清）；未知 id 404（`vulnlib.ErrNotFound`）；非 PUT 405；库未启用 503。
- **界面**：`web/src/views/Vulns.tsx` 条目详情的「评分」区——mono 输入框（aria-label「CVSS 向量」），**失焦或回车显式保存**（向量长、度量名大小写敏感，防抖会在输入半截时发出 400）；非法向量的原因以 `role="alert"` 显示在输入框旁，输入原样保留不静默清空；分数（`.zrcin-nums` mono）与等级徽标放输入框同行。报告详情（ready 报告的结论明细，`web/src/views/Reports.tsx` 的 `ReportFindingItem`）按结论的事实 id 对到条目 `source_id`，条目有分数时在标题行显示同一份分数与等级（同一套渲染）——详情打开时按项目取一次列表、内存按 `source_id` 建索引，读取失败不影响结论明细也不弹横幅，没有向量或没有对应条目就不显示。
- 测试：`internal/vulnlib/vector_test.go`、`cmd/zrcin/hub_vuln_vector_test.go`、`web/tests/report-stage1.test.ts`。

## 复现包（replay.zip）

- **has_replay 在生成时算定**：报告生成落完证据副本后，按 `report.ReplayRequests` 统计证据目录里有没有「完整的 HTTP 报文」——判定口径归模块 `replay.Prepare`（报文截断、缺 Host、头部不完整等都不生成，原因由它给出）。结果写进 report.json 的 `has_replay`，之后列表与详情接口原样带出。
- **下载接口**：`GET /api/reports/{id}/replay.zip`（`internal/api/api.go` 的 `serveReportReplay`）在下载时按**同一口径**（`ReplayRequests` → `replay.Archive`）组装 zip：Burp 可导入的 `requests/…-request.http` 逐条文件、`manifest.json`（方法/目标/Host/scheme/正文 SHA-256）与 `skipped` 列表。协议（scheme）依次取报文请求行的绝对 URL、证据行 `From` 的 `url:` 来源、留空（不猜，脚本按 http:// 生成）。
- **交付门槛与边界**：只有 ready（经 `effectiveStatus` 重算）的报告交付，非 ready 回 409（与正文同一交付规则）；证据里没有完整报文回 404，不返回空包。复现包是保全原件，**不脱敏**（原始凭据头按原样保留），也**不进交付报告模板**。
- **界面**：`web/src/views/Reports.tsx` ready 行的下载项并列 index.md 与「复现包」，后者只在 `has_replay` 为真时渲染。
- 测试：`internal/report/replay_test.go`（含生成级 `TestGenerateStampsHasReplay`）、`internal/api/report_replay_test.go`、`web/tests/report-stage1.test.ts`。

## 报告过期明细（changed_facts）

- `GET /api/reports` 对 stale 报告（`effectiveStatus` 判定）逐条附 `changed_facts`：该报告 findings.json 里断言版本与账本当前 `claim_version` 不一致的结论，形如 `{fact, title, report_version, ledger_version}`。**版本未变的不列**；账本里已不存在的事实带 `removed: true` 并省略 `ledger_version`（0 不是合法的断言版本，不用它占位）。上限 20 条，超出截断并带 `changed_facts_truncated: true`。ready/draft 报告整体省略这两个字段，不用空数组冒充「核对过、没变化」。
- **界面**：`web/src/views/Reports.tsx` 的 stale 徽标悬停文字逐行列出「标题：报告 vN / 账本 vM」；removed 的行写「账本中已不存在」；截断时追加「仅列出前 20 条」。
- **边界**：stale 与明细以内容指纹为准，而指纹的事实维度只有计数（证据数、引用数、撤回数）——只改结论文本、不动证据数量的改写（断言版本加一）不会让报告过期，明细也不出现。这类改写仍会进 `precheck` 的 unreported 清单。
- 测试：`internal/api/reports_changed_test.go`、`web/tests/report-stage1.test.ts`。

## 引用核验（evidence_quotes / quote_check）

提取口径只有一份：模块仓 `evidencecheck.Extract`——只提围栏代码块（``` 与 ~~~）、按行、TrimSpace 后不足 8 rune 不收、`…`/`...` 起止的行按省略标记跳过、块内去重、按出现顺序取前 16 段、未闭合围栏照常提取。比对是逐字节原样的 `CheckQuotes`，结论三态（matched/unmatched/not_checked）。

- **复核侧 `quote_check`**（`model.Review` 的字段，`internal/verifier/quotes.go`）：复核读出裁决之后、落账之前，从事实的 Summary+Doc 提取引用，比对**通过完整性校验**的证据文件（`verifiedEvidencePaths`）。结构：三个计数（matched/unmatched/not_checked）加逐条结果（引用原文、结论、命中时的证据 id 与字节偏移，End 不含）。**没有提取到引用时整个字段省略**——「无可查」不能冒充「查过都通过」；有引用但没有可比对的证据文件时逐条 not_checked 照存。它是一条确定性旁证：不改裁决与备注，不拦派发。
- **报告侧 `evidence_quotes`**（`internal/report/validate.go`）：findings.json 每条的 description、reproduction，连同十段骨架的复现步骤（标题、上下文、请求块、结果）与危害段，提取引用，比对**报告目录内该条结论自己的证据副本**（safeJoin 限定；归属已由 `evidence_inside` 核对，复现步骤里的证据引用也在这条里判归属）。**OK 恒为 true**——报告不因它变 incomplete，转写是否逐字不是交付门槛。结构化计数放 `Check.QuotesTotal` / `Check.QuotesUnmatched`（前端文案由字段拼，不解析 Detail 文本）；Detail 首段是「引用核验：N 段，M 段未在证据中定位」，随后是「报告内副本」说明与未匹配引用（前 5 条）。报告校验另有两条同口径的只提示检查：`steps_consistent`（复现步骤的标题与证据引用计数，归属判定并入 `evidence_inside`）与 `counts_consistent`（report.json 的 `severity_counts` 与 findings 行按账本等级的分解核对）。
- **界面**：`web/src/components/FactClaimDetail.tsx` 复核记录卡内逐条引用一行——原文 mono + 结论 Badge（匹配 success／未匹配 danger／未核验 muted），只有命中行尾带「证据」入口（按 evidence_id 走面板现有的 `EvidencePreview`，不新造预览组件）；没有 `quote_check` 的旧记录不渲染任何引用区。报告页（`web/src/views/Reports.tsx`）检查项里 `evidence_quotes` 显示统计文案，悬停是完整 Detail（含未匹配引用原文）。
- 测试：`evidencecheck/extract_test.go`（模块仓）、`internal/verifier/quotes_test.go`、`internal/report/evidence_quotes_test.go`、`web/tests/report-stage1.test.ts`。

## 修复后复测（retest）

一条用途为 `retest` 的辅助运行：对一条 vuln/cred 事实按原断言重新执行最小复现，回答「修复之后还能不能复现」。

- **台账**：项目账本里的记录种类 `retest`（`internal/model/model.go` 的 `model.Retest`：id、fact_id、发起时断言版本、封闭状态、起止时间、run_id、note、assertion_changed；状态机运算在模块仓 `retest` 包的值对象上，本仓只存取与互转，`internal/store/retest.go`）。写路径 `flushNoRev`：复测是运维台账，不进 news、不参与内容指纹——复测本身不让报告过期。**账本 schema 版本随它 19→20**：只新增行种类，旧账本可读；反向才是版本戳的用途——不知道 retest 行的旧构建会按版本戳**拒绝打开整个账本**（named error），而不是在未知行上失败。
- **编排**（`internal/verifier/retest.go`，与复核同包）：发起资格与复核相同（`ReviewEligible`）；**与复核共享同一把运行互斥**，同一事实同一时间只有一个复核或复测在跑；同一事实已有进行中的复测由模块状态机拒绝（错误带进行中那条的编号）。流程与复核同构：用途 retest 的运行、`.retest/<fact>/<run>` 工作目录、只读凭据、事件日志、取消跟踪、围栏、注入锚点，提示词 `BuildRetestPrompt`（只写角色/可见面/判据/停手线/输出契约，授权范围逐字带入一次，边界段与复核共用同一段文字，注入防线同款）。产物 `retest.json`：`{"status":"reproduced|fixed|inconclusive","note":"…","proof":"…"}`，状态封闭、非 fixed 必须带 note。
- **并发闸门与成本**：复测与复核共用同一把辅助运行并发闸门（容量等待可被取消，不消耗执行超时）；run 行记录排队时长（QueueMS）、执行时长、观察到的模型与 token 用量——复测的 token 属于成本画像。
- **结论落账**：运行正常结束才读产物；`Conclude` 把当下观察到的断言版本交给状态机——发起后断言变了，结论仍记在发起时的版本上并标 `AssertionChanged`；随后写一条复核记录，verdict 按已定映射（仍可复现→pass、已修复→reject、无法确认→needs_evidence），绑定**结论时刻**的断言版本（store 本就拒绝绑定过版本的记录），备注带复测编号、发起时与结论时版本及变化标记。台账行的 note 落账前裁剪到 4000 rune。复测不联动漏洞库条目的任何处置状态。
- **取消/超时的收口**：复测被项目停止或跑满执行超时，运行行如实落败（canceled/failed），台账行按「无法确认」结案——备注含取消或超时原因，复核记录绑定本 run，之后同一事实可以再次发起。拨号失败、回合出错等同路径收口；只有控制面进程被杀才把进行中的行留给重启收口。
- **产物与证据的读取上限**：`retest.json` 按 1 MiB 上限读取，超限按坏产物处理（无法确认收口）；复核/报告比对证据文件按 4 MiB 上限读取，超限不比对（复核侧整批 not_checked，报告侧 Detail 注明「证据过大未比对」）。
- **重启收口**：`RestoreRetests` 把进行中的复测按「无法确认」结案（理由进备注，复核记录绑定行上的原运行）；项目装配时调用（`cmd/zrcin/hub.go`），失败只记日志不挡启动。
- **窗口与暂停的约束**：复测是对外执行——运行窗口关闭时在跑的复测随意图一起取消并按「无法确认」收口（备注带取消原因），窗口关闭与模型故障暂停期间发起复测回 409（窗口的带下一次开启时间，故障的带类别）；操作员自己的暂停不拦。发起接口答 202 之后、运行登记之前窗口恰好关闭的情况，由登记之后的第二次核对挡住（同一个判定，`Verifier.RetestGate`）：复测不执行，按无法确认收口。复测挂在 lifecycle 独立的 retest 登记处（`TrackRetestRun`），与复核的 D137 豁免互不影响。
- **接口**：`POST /api/facts/{id}/retest`——202 `{"queued":true,"fact_id":"…"}`，未知 id 404，资格不符／互斥／双发／窗口关闭／模型故障暂停 409 并带原因（双发错误点名进行中的复测编号），复测未启用 503；`GET /api/facts/{id}/retests`——该事实的复测历史（新在前），无历史回空数组。
- **界面**：`web/src/components/FactClaimDetail.tsx` 的「核验记录」标题行放唯一的「发起复测」按钮与最新状态徽标（复测中 info／仍可复现 danger／已修复 success／无法确认 muted，title 带结论语义与断言变化提示）；进行中禁用。台账由面板随详情拉取（`components/graph/GraphNodePanel.tsx`），发起后每 2 秒轮询直到出结论。
- 测试：`internal/store/retest_test.go`、`internal/verifier/retest_test.go`、`internal/verifier/prompt_retest_test.go`、`internal/api/retest_api_test.go`、`web/tests/report-stage1.test.ts`。

## 按证据补写（backfill）

一条用途为 `backfill` 的辅助运行：对旧漏洞事实只读其证据与账本内容，按声明侧同一套写作规则**重写标题、摘要、正文并写全 `profile` 与 `severity_note`**。背景：声明提示词在「用中文写清」改版前不约束语言与格式，线上条目存在英文技术描述式的摘要与缺漏剖面——界面排版已按骨架重排，正文本身的问题只能在源头修，读侧不做任何翻译、截断或改写。

- **编排**（`internal/verifier/backfill.go`，与复核/复测同构）：只读凭据、事件日志、取消跟踪、围栏、注入锚点与复核共用同一套钩子；工作目录 `.backfill/<fact>/<run>`；提示词 `BuildBackfillPrompt` 只写角色、可见面、写作规则（与 `writeHandoff` 共用 `contract.ChineseFactText`）、停手线与输出契约。它是**只读运行**——不碰目标、不重放请求，所以挂复核的运行通道（项目暂停不取消、不受运行窗口约束），与复测的对外通道不同。
- **互斥**：与复核/复测共享同一把运行互斥；同一事实同一时间只有一个辅助运行。补写没有台账行，运行状态就是账本 run 行本身（purpose=backfill，进 SupportPurpose 白名单：对指挥官/执行者会话不可见、不占意图用量）。
- **产物 `backfill.json`**：`{"title","summary","doc","severity_note","profile"}`。**没有 severity 字段**——补写只改写文字与结构，等级是执行者的判断。形状校验只查结构（沿用声明通道的同一条原则）：标题、摘要、正文、定级依据与剖面缺一不可（补写的全部意义就是写全），步骤有标题、步骤的证据引用能解析到本条事实的证据 id（补写者按 `/evidence/{id}` 只读取用，引用的就是这些 id）；不做任何内容判断。
- **长度检查与一轮重写**：展示槽位（标题、摘要、`severity_note`、剖面里的 `impact`、每条 `harms`/`fixes`、每步标题与上下文）有按 rune 计的长度上限，与声明通道共用同一份定义（`model.WritingLimit*`，只数字数不看内容，与「每步必须有标题」同类）；`doc`、步骤的 `request`/`result`、`sample`、`boundary`、`accounts` 承载原文，不设上限。产物形状校验不过时，**在同一轮运行里把不合格项原样反馈给模型重写，只一轮**：反馈是一份新任务书（原任务书前置机器检查结果，逐项列出「哪个槽位、多少字、上限多少」并重申这些槽位的写法），在同一个工作目录里跑——上一轮的 `backfill.json` 草稿、只读凭据与围栏都还在。辅助运行是一次性调用（aopexec 对非 commander 用途结束即关会话、不写续跑标记），重写轮是全新会话，完整任务书随反馈重发一遍，token 成本约为两次调用。第二轮仍不合格：这次补写**如实失败**，运行行落败（`ExitReason` 写「重写一轮后产物仍不合格：…」），账本一字不动；不做第三轮，不静默放行，不在落账时截断。两轮的 token 与事件用量合并记在运行行；一轮落账的运行行 `ExitReason` 缺省，重写后落账的写明「重写 1 轮（共 2 轮）」，两轮的过程在 run 的事件日志里各有一条 prompt 事件可查。
- **落账**：走与声明相同的身份（这条事实行）与同一语义（`UpdateFact`，内容变了才升断言版本）→ 断言版本 +1 → 已有核验记录不再覆盖 → 事实 hook 更新漏洞库镜像。发起后断言已被更正（ClaimHash 变了）的拒绝落账——覆盖一个已更新的断言会把新更正抹掉；重新发起即按最新断言补写。
- **失败语义**：运行没有正常结束（取消、超时、拨号失败、回合出错）或产物两轮重写后仍不合法时，run 行如实落败、**账本一字不动**——补写没有「无法确认」这种结论，失败就是失败，不留半成品；同一事实可以重新发起。
- **接口**：`POST /api/facts/{id}/backfill`——202 `{"queued":true,"fact_id":"…"}`，未知 id 404，资格不符（非 vuln、已撤回）或互斥 409 带原因，补写未启用 503。补写是只读运行，不受运行窗口与模型故障暂停约束（与复核同、与复测不同）。
- **界面**：`web/src/views/Vulns.tsx` 漏洞详情动作区的「按证据补写」按钮（outline，与「发起复测」同款形态），只对未撤回、未 orphaned 的条目出现；点击前确认框写明两次代价（一次真实模型运行；落账即新的断言版本、已有核验记录不再对它生效）。发起失败的原因就近显示。核验记录区按 `review.claim_version` 与条目 `claim_version` 的比对标注「证明 vX · 旧断言」——补写后条目回到未核验是预期结果，如实显示，不做自动复核。
- 测试：`internal/verifier/backfill_test.go`（资格、互斥、形状校验拒绝、落账与 hook、stale 拒绝、失败不动账本）、`internal/api/backfill_api_test.go`（202/404/409、手动暂停不拦、坏产物不动账本）、`cmd/zrcin/hub_vuln_backfill_test.go`（镜像带断言版本）、`internal/vulnlib/vulnlib_test.go`（版本往返与序列化字段名）、`web/tests/vuln-backfill.test.ts`（按钮资格、确认文案、接口形状、旧断言标注、失败可读）。
