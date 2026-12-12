# 能力模块：划分与现状

本文写当前实现：哪些能力在哪个仓、各自收到哪一层、本仓这一侧接了什么。机制细节不在这里重复，见各仓的 `docs/<仓名>.md` 与[核心架构](01-architecture.md)。新写工具与提示词按[工具契约与提示词声明规范](prompt-and-tool-contract.md)。

## 1. 仓与组合方式

| 仓 | 收什么 | 包 |
| --- | --- | --- |
| `4zassets` | 资产的身份：实体模型、归一化、层级、去重、覆盖度、查询语言、候选入库、单位归属 | `model`、`query`、`store` |
| `4zreport` | 结论能否被证据支持：引用核验、评分、评测样本、复现包、修复后复测 | `evidencecheck`、`cvss`、`eval`、`replay`、`retest` |
| `4zcontrol` | 什么时候必须停、什么时候要慢：运行窗口、模型失败分类、WAF 识别与出站减速 | `runwindow`、`llmfail`、`wafpolicy`、`extension/wafslowdown` |
| `4znotify` | IM 通知、投递引擎、飞书知识库发布、模型异常暂停事件 | `notify`、`feishudoc` |
| `4zherald` | 有没有新版本：版本检测、semver 比较、产物选择、SHA-256 校验 | `herald` |

- 模块路径都是 `github.com/c1ayooo/<仓名>`，远端在 `c1ayooo` 名下，本仓 `go.mod` 用 `replace => ../<仓名>` 组合，写法同 4zops、4zwebshell。各仓自带 `LICENSE`（AGPL-3.0）与 `NOTICE`。
- 三个新仓的纯库只依赖标准库与必要依赖，零引擎、零本仓依赖；本仓的 `internal` 也 import 不到它们。要在节点上生效的行为放该仓的 `extension/`，由引擎 fork 在 `pkg/assembly` 装配，目前只有 4zcontrol 的 `extension/wafslowdown`。
- 界面只在本仓 `web/`，模块仓不带界面。
- 引擎 fork 上的 4z 行为登记在它的 `FORK.md`：上游文件只带登记过的 hook 且受单文件行数预算约束，协议只加不改，4z 行为放在自有文件。现有两处：旁路提问（`exts/4zsidequestion`、`pkg/web/service/4zsidequestion.go`）与裁判输出严格解析（`exts/4zfence/policy`）。

## 2. 逐项现状

| 能力 | 模块仓 | 本仓这一侧 | 避免过的失败 |
| --- | --- | --- | --- |
| 资产库与覆盖三态 | `4zassets` | 项目所属库（`<项目目录>/assets/assets.db`）、事实镜像（`internal/assetsmirror`）、扫描结果导入、项目面资产接口与项目「证据 → 资产」页 | 同一资产重复登记；父子关系靠模型填；资产多了看不出范围内还有什么没测 |
| 资产查询语言 | `4zassets/query` | 「证据 → 资产」页搜索框，导出按当前查询 | 资产多了只能翻页 |
| 候选先评估再入队 | `4zassets/store` | 候选接口；登记前按范围规则表与实例红线复核，拦截原因带规则 id | 结果一多就盲目铺开 |
| 单位归属 | `4zassets/store`（schema v2） | 项目面单位的增删与指派，行上单位徽标，详情里指派 | 资产只到「实例 + 项目」，分不出子公司、部门 |
| 与 Hub 资产面板互通 | — | `GET /p/<id>/api/assets/export` 把查询到的服务资产导出成 gogo 形工件 | 两边各一套、手工搬运 |
| 引用核验 | `4zreport/evidencecheck` | 复核记录带 `quote_check`，报告校验带只提示不判负的 `evidence_quotes` | 模型编造或错引响应内容 |
| 报告过期提示 | — | 报告 `stale` 状态并列出哪几条结论的证据变了 | 证据变了，报告还在当现状用 |
| 复现包 | `4zreport/replay` | 报告列表的下载项 | 模型补造请求包 |
| 修复后复测 | `4zreport/retest` | 用途为 `retest` 的辅助运行，台账进项目账本（schema 20），结论落为复核记录 | 修没修好只能手工改状态 |
| 评分 | `4zreport/cvss` | 向量填在漏洞库条目上，报告结论明细读侧显示分数与等级 | 评分口径不一 |
| 报告评测 | `4zreport/eval` | `-report-eval` 隔离实例与 `zrcin-report-eval`，见[报告评测](report-eval.md) | 每改一次模板坏一处语义 |
| 运行窗口 | `4zcontrol/runwindow` | 项目设置面板、到点暂停（意图与复测，不动报告与复核）、暂停原因显示 | 在授权时间窗外执行 |
| 模型异常暂停 | `4zcontrol/llmfail`、4znotify | 分类表只有模块里一份；认证、额度、请求超时触发暂停并通知一次 | 模型短暂不可用，项目被记成失败或完成 |
| WAF 识别与定点暂停 | `4zcontrol/wafpolicy` | 外壳 `internal/wafwatch` 判定，确认时只停这一个意图 | 被 WAF 封禁；为一个目标暂停整个项目 |
| WAF 出站减速 | `4zcontrol/extension/wafslowdown` | 操作员继续后的那一轮按 `slowdown_ms` 放慢工具调用，运行摘要显示「出站减速中」 | 继续后立刻再被封 |
| 审批记录 | — | 决策页「审批记录」tab，审批日志事件带工具名与参数 | 审批过什么、为什么，事后查不到 |
| 冷节点折叠 | — | 图谱筛选面板的开关，纯视图 | 图谱随项目变密 |
| 旁路提问 | 引擎 fork | `internal/api/sidequestion.go`、会话页的提问面板，见[统一控制台](04-unified-console.md)第 8 节 | 想追问一句就得打断主线 |
| 技能库 | — | 实例技能库 `internal/skills`，逐个保留来源与许可 | 压过模型判断的步骤 |
| 版本检测与产物校验 | `4zherald` | `/api/version`、`/api/update/check`、`/api/update/prepare`；页头小标与设置 → 版本与更新，下载止于「已校验·待部署」 | 从源码运行显示有新版本；把没核对摘要的产物当可部署 |

各项在界面的落位见根目录 `UI DESIGN.md`。

## 3. 边界

- **资产库是项目所属的实体索引**。每个项目一份库（`<项目目录>/assets/assets.db`），只装本项目账本镜像出的事实；事实仍只在项目账本；事实写入时单向镜像进本项目库（标题形状，或自由文本标题下声明的 `profile.assets` / `profile.urls` / `entity_ref`）；撤回只更新来源状态，不移除资产。
- **辅助运行对会话不可见**：报告、复核与复测的运行及其产物对指挥官和执行者一律 404；按意图归集运行行的各处（提示词里的本意图历史与已探过表、意图用量、重派预算、交接上下文）同样不计它们。
- **减速是工具调用粒度**。引擎没有全局出站口，单次工具调用内部的并发出站（扫描引擎一批包）不在约束内。不自动规避、不换出口、不做指纹识别。
- **单位归属只由操作员显式指派**，不做规则自动归属，也不分层级。漏洞不加归属字段，经所挂资产归属。
- **导出只做外壳到 Hub 这一个方向**，且只导出服务资产；Hub 面板对没有 ip 的行的处理没有做真机验证。导入方向走现有的扫描结果导入，Hub 的 spray 形文件外壳吃不了。

## 4. 没有做的

- 合成靶场：没有接入。
- WAF 指纹识别（wafw00f 一类）：没有接，4zrcin 没有对应探测工具。
- 候选没有自动来源：目前只有接口与评估、登记流程，扫描作业拉回的候选接入是以后的事。
