# 能力模块：划分与现状

本文写当前实现：哪些能力在哪个仓、各自收到哪一层、本仓这一侧接了什么。机制细节不在这里重复，见各仓的 `docs/<仓名>.md` 与[核心架构](01-architecture.md)。新写工具与提示词按[工具契约与提示词声明规范](prompt-and-tool-contract.md)。

## 1. 仓与组合方式

控制面由两部分组合：内核（`kksty/saker` 的代码，改名后原样保留，见根目录 `FORK.md` 的登记）与本仓的产品文件；引擎与八个伴生模块是同级检出，`go.mod` 用 `replace => ../<仓名>` 组合，缺任何一个都编不过。

| 仓 | 本构建用到的包 | 收什么 |
| --- | --- | --- |
| `../cyber-harness` | `github.com/chainreactors/cyber`（Hub、scan、cyber-audit、AOP 协议、guardrail） | 引擎 fork：`kksty/cyber-harness` 的 `saker/fixes` 加产品的节点装配，构成与补丁登记见它的 `FORK.md` |
| `4zassets` | `model`、`query`、`store` | 资产的身份：实体模型、归一化、层级、去重、覆盖度、查询语言、候选入库、单位归属 |
| `4zreport` | `evidencecheck`、`cvss`、`replay`、`retest`、`eval` | 结论能否被证据支持：复核记录的引用核验、CVSS 4.0 算分；报告复现包的报文判定与打包；修复后复测的状态机；报告评测的样本、指标与比较规则 |
| `4zcontrol` | `llmfail`、`runwindow`、`wafpolicy` | 模型网关失败分类（账号链与模型异常暂停共用的那张判定表）；每日运行窗口的判定（时刻在不在窗口内、下一次开关在什么时候）；WAF 识别的证据归纳与停驻判定 |
| `4zfence` | `scoperules`、`globalfence` | 围栏的类型与判定：范围规则表、实例红线。只在控制台一侧使用（节点不再装配围栏扩展） |
| `4znotify` | `notify`、`feishudoc` | IM 通知、投递引擎、飞书知识库发布、自动报告的发布接口（`AutoReporter`） |
| `4zherald` | `herald` | 有没有新版本：版本检测、semver 比较、产物选择、SHA-256 校验 |
| `4zops` | `github`（含 `audit`、`quarantine`）、`ops`（含 `probe`、`transfer`）、`ops/tool`、`github/tool` | GitHub 情报的检索、规则、令牌池、隔离与审计门；远程操作的连接、探测、SSH 终端与文件传输的节点执行体和模型工具 |
| `4zwebshell` | `webshell` | 受管 webshell 的协议客户端、操作词表、凭据封存器 |

- 模块路径都是 `github.com/c1ayooo/<仓名>`，远端在 `c1ayooo` 名下。各仓自带 `LICENSE`（AGPL-3.0）与 `NOTICE`。
- 引擎模块一律解析到本项目的镜像（`c1ayooo/*`，见 `go.mod` 的 replace）：上游仓库消失不能影响构建。replace 不会穿过模块 replace 传递，所以每个编译引擎代码的模块（4zops、4zwebshell、4zcontrol）带同一份。
- 节点侧的 4z 适配在引擎 fork 上装配（patch 35，登记在 `../cyber-harness/FORK.md`）：受管 WebShell 与 `ops` 执行体无条件装配，GitHub 与远程连接两个模型工具由 `agent.tools` 选择；`ops` 命令带操作者标记，模型 shell 调不动它（patch 36）。WAF 出站减速的节点扩展在 `cyber-scan` 根无条件装配（patch 39）——请求里没有载荷时它不拦任何调用；本轮请求的控制面扩展由引擎挂到工具调用的运行上下文上（patch 38）。`4zfence` 已从引擎 fork 取出，节点侧没有围栏扩展。
- 界面只在本仓 `web/`，模块仓不带界面。

## 2. 逐项现状

| 能力 | 模块仓 | 本仓这一侧 | 避免过的失败 |
| --- | --- | --- | --- |
| 资产库与覆盖三态 | `4zassets` | 项目所属库（`<项目目录>/assets/assets.db`）、事实镜像（`internal/assetsmirror`）、扫描结果导入、项目面资产接口与「证据 → 资产」页 | 同一资产重复登记；资产多了看不出范围内还有什么没测 |
| 资产查询语言 | `4zassets/query` | 「证据 → 资产」页搜索框（项目面 `GET /api/assets/search`，`GET /api/assets` 是内核的导入列表），导出按当前查询 | 资产多了只能翻页 |
| 候选先评估再入队 | `4zassets/store` | 候选接口；登记前按范围规则表与实例红线复核（`internal/api/assets_review.go`），拦截原因带规则 id | 结果一多就盲目铺开 |
| 单位归属 | `4zassets/store` | 项目面单位的增删与指派，行上单位徽标，详情里指派 | 资产只到「实例 + 项目」，分不出子公司、部门 |
| 与 Hub 资产面板互通 | — | `GET /api/assets/export` 把查询到的服务资产导出成 gogo 形工件 | 两边各一套、手工搬运 |
| 引用核验 | `4zreport/evidencecheck` | 复核记录带 `quote_check`（`internal/verifier/quotes.go`）：结论里的引用能否在通过完整性校验的证据副本中逐字定位；只记录，不改裁决 | 模型编造或错引响应内容 |
| CVSS 评分 | `4zreport/cvss` | 向量填在漏洞库条目上（`PUT /api/vulns/{id}/vector`），报告结论明细读侧显示分数与等级 | 评分口径不一 |
| 复现包 | `4zreport/replay` | 报告行的下载项（`GET /api/reports/{id}/replay.zip`）；`has_replay` 在报告生成时按同一口径定死 | 证据里没有完整请求也给出一个空包 |
| 修复后复测 | `4zreport/retest` | 用途为 `retest` 的辅助运行，台账进项目账本（schema 20），结论落为复核记录；漏洞详情的「发起复测」 | 修没修好只能手工改状态；取消后台账行卡在进行中、不能再发起 |
| 模型失败分类与暂停 | `4zcontrol/llmfail` | `internal/api/route_failure.go`、`internal/api/provider_failure.go`：执行器结算钩子与指挥官回合失败先交账号链，链没接管且类别该停才暂停 | 模型短暂不可用，项目被记成失败或完成 |
| 账号链 | `4zcontrol/llmfail`、`internal/llmroute`、`cmd/zrcin/llm_route.go` | 多账号 Key 链的冷却、切换与钉选；网关失败先换账号，链上没有 Key 才暂停 | 一个 Key 烧完就停整个项目 |
| 运行窗口 | `4zcontrol/runwindow` | `internal/api/run_window.go`、`internal/project/run_window.go`：项目级的每日执行时段，窗口关闭按 `run_window` 暂停并取消对外执行，窗口打开只恢复窗口自己的暂停；项目设置页的运行窗口卡片与页头「窗口外」徽标 | 授权时段之外还在对外执行；窗口暂停后重启，停到下一个日界才恢复 |
| WAF 识别与定点暂停 | `4zcontrol/wafpolicy` | `internal/wafwatch`、`internal/api/wafwatch.go`、`/api/waf-policy`：保全的 HTTP 观察按项目策略判定，确认只停命中的那个意图并等操作员确认；项目设置页的「WAF 识别」卡与等人工卡的 WAF 徽标 | 撞上 WAF 还在同一道防护上反复打；一个意图的命中暂停了整个项目；模型伪造控制台的 WAF 徽标 |
| 自动报告推送 | `4znotify` | `internal/report/auto.go`、`cmd/zrcin/feishu_report.go`：单漏洞与目标达成两个触发点，报告推给第一个能接报告的通道（飞书知识库或 `AutoReporter` 机器人） | 达成触发的自动暂停杀掉正在写的交付报告 |
| 报告评测 | `4zreport/eval` | `--report-eval` 隔离实例与 `zrcin-report-eval`（`internal/api/eval_seed.go`、`cmd/zrcin-report-eval`），见[报告评测](report-eval.md)；触发走 `StartEvalReport` 的永不发布通道 | 每改一次报告体例坏一处语义 |
| 围栏（控制台侧） | `4zfence` | 范围规则表（`/api/scope-rules`）、实例红线（`/api/settings/redlines`）、出口代理记录（`/api/egress-proxy`）与资产入库前的规则复核 | 登记了范围却没有机器可读的形状可比对 |
| GitHub 情报 | `4zops/github` | `internal/ghmonitor` 巡检与线索账、`cmd/zrcin/github_api.go` 挂 `/api/github/*`，通知走 `github_finding` 事件 | 第三方内容没过审计门就进模型上下文 |
| 远程操作 | `4zops` | 连接台账（`internal/opsledger`）、项目面接口与 SSH 终端/文件传输 WS（`internal/api/ops_*.go`）、节点执行通道（`internal/opsprobe`） | 凭据明文进台账或命令绕过台账 |
| 受管 WebShell | `4zwebshell` | 台账（`internal/store/shell.go`）、两套 HTTP 面、命令通道执行（`internal/shelltask`、`cmd/zrcin/shell_cli.go`） | 凭据解封失败被静默兜底 |
| 技能库 | — | 实例技能库 `internal/skills`，逐个保留来源与许可 | 压过模型判断的步骤 |
| 版本检测与产物校验 | `4zherald` | `/api/version`、`/api/update/check`、`/api/update/prepare`；页头小标与设置 → 版本与更新，下载止于「已校验·待部署」 | 从源码运行显示有新版本；把没核对摘要的产物当可部署 |

各项在界面的落位见根目录 `UI DESIGN.md`。

## 3. 边界

- **资产库是项目所属的实体索引**。每个项目一份库，只装本项目账本镜像出的事实；事实仍只在项目账本；撤回只更新来源状态，不移除资产。其上有实例级全局资产图作身份层（同一实体跨项目一行，只放身份不放观测），不设接口与页面。存储、回填、重建与挂接见[资产库](assets.md)。
- **围栏只在控制台一侧**。范围规则表与实例红线是操作员维护的机器可读约束，用于资产入库前的登记复核与事后核对；节点不装配围栏扩展，执行不在这些表上做运行时拦截。
- **辅助运行对会话不可见**：报告、复核的运行及其产物对指挥官和执行者一律 404；按意图归集运行行的各处（提示词里的本意图历史、意图用量、交接摘要的尝试列表、探针表）同样不计它们。复测运行同属这一类。
- **单位归属只由操作员显式指派**，不做规则自动归属，也不分层级。漏洞不加归属字段，经所挂资产归属。
- **导出只做外壳到 Hub 这一个方向**，且只导出服务资产。导入方向走现有的扫描结果导入。

## 4. 没有做的

- 合成靶场：没有接入。
- 候选没有自动来源：目前只有接口与评估、登记流程，扫描作业拉回的候选由操作员显式导入（直接落事实）。
- 远程操作的凭据事实自动落地（cred fact → 连接台账）未实现：会话发现的连接由会话在参与者面显式登记，操作员在项目面手工登记，GitHub 线索解析为候选后由操作员确认登记。
