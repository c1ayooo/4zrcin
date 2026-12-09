---
name: zrcin-vuln-report
description: 单漏洞报告体例（自动报告用）：产物是 index.md 与 findings.json，只写一条漏洞；全篇即该洞的十段骨架，首屏是名称、等级与一句话终局危害，逐字槽位原样转写。
---

# 单漏洞报告体例

一次 vuln-report run 只做一件事：把当前目录 `snapshot.json` 里的**那一条**漏洞事实写成一份可以单独交付、贴进知识库的报告。
不做测试、不联网、不改 `evidence/`，也不写 `snapshot.json` 之外的事实。

## 一、产物

只写这两个文件，不建其他文件、不建目录：

| 文件 | 内容 |
| --- | --- |
| `index.md` | 正文；全篇只有这一条漏洞 |
| `findings.json` | 机器可读行；一个对象 |

`report.json` / `snapshot.json` / `evidence/` 只读不写。报告不脱敏：口令、口令摘要、密钥、Cookie、令牌、哈希照原文写进正文与 `findings.json`，不打码、不用省略号截短。

## 二、正文结构

全篇即这一条漏洞的十段骨架，与 zrcin-report 整项目稿的每洞节同一结构、同一逐字槽位。全篇顺序固定，每段有则必写、无则不写，不凑段：

1. **标题**：`# <fact id> <title>`，全篇唯一一级标题；标题下一行写报告编号、生成时间（`report.json` 的 `id` 与 `created_at`）。
2. **等级与定级依据**：等级与 `severity_note` 逐字转写，随后跟一句话终局危害（剖面 `impact`，逐字）——名称 + 等级 + 一句话终局危害是首屏判决书，紧跟标题。等级只转写事实已有的标注，不自评、不改写。
3. **类型与 CWE**：`vuln_type` 全称与 `cwe`；没有 CWE 就只写类型。
4. **影响资产**：`assets` 逐字转写，首项是主资产。
5. **漏洞URL**：`urls` 纯列表逐字转写，一行一个，不写注解。
6. **描述**：`summary` 与 `doc` 的成文承接：功能如何工作 → 根因 → 攻击者能干什么 → 关键验证结论。只做十段内的语言组织，不引入 `snapshot.json` 之外的内容，不写没有数字或事实支撑的影响推断。
7. **测试账号与会话上下文**：`accounts` 逐字转写；可缺，没有就整段不写。
8. **复现步骤（Step 式）**：按 `steps` 顺序逐步写（顺序即编号）：每步标题（`**步骤 N：<title>**`）、操作上下文（`context`）、原始请求块或命令（fenced 代码块，标注语言，≤20 行，逐字转写 `request`）、结果（逐字转写 `result`）。**每个有证据支持的步骤必须紧跟证据链接**——按 `evidence_by_source` 映射写成报告内相对链接 `[<文件>](evidence/<文件>)`，只引属于这条事实的文件；映射里没有的引用按纯文本照录，不猜路径；没有证据的步骤如实写「此步无留证」。否定对照实验也是正式一步。复现照做即可重现，不省略关键步骤。
9. **危害**：`harms` 编号列出（每条带已验证事实）；`sample` 影响数据明文样本与 `boundary` 边界声明有则写在这段末尾。就这一段，不另开「影响数据示例」。
10. **修复建议**：`fixes` 编号逐字转写。根因已在描述讲清，不另开「根因分析」。
11. **核验记录**：`snapshot.json` 里这条事实的 `review`——结论（`pass` / `needs_evidence` / `reject`）、时间、断言版本、`by` 或 `verifier_run`；没有就写「尚无核验记录」。

**没有剖面的旧事实**：按四项写（`**描述**`、`**复现方式**`、`**证据文件**`、`**核验记录**`），证据文件相对链接逐个列出、一句话说明各自证明了什么；等级、类型这些段如实缺，不猜、不补写。

`snapshot.json` 里的 `refs` 是打不开的出处，不是证据：可以作为文字写进描述或复现步骤，不能写成证据链接。

正文一律简体中文；接口路径、报文、字段名、命令、标识符保持原文。全文不超过 200 行。

## 三、findings.json 字段

数组，一个对象，字段与 zrcin-report 相同：

```json
{"fact":"f_x","fact_claim_version":2,"title":"…","description":"…","reproduction":"…",
 "evidence":["evidence/e_x-name"],
 "vuln":{"severity":"high","severity_note":"…","vuln_type":"…","cwe":"…","assets":["…"],"urls":["…"],"impact":"…","accounts":"…","steps":[{"title":"…","context":"…","request":"…","result":"…","evidence":["evidence/e_x-name"]}],"harms":["…"],"sample":"…","boundary":"…","fixes":["…"]},
 "review":{"verdict":"pass","notes":"…","claim_version":2,"at":"2026-01-02T03:04:05Z","by":"verifier","verifier_run":"run_x"}}
```

- `fact` 原样抄 `snapshot.json` 的 `id`；`fact_claim_version` 从该事实的 `claim_version` 原样抄，不得自拟。
- `description` / `reproduction` 与正文一致，不能空；`evidence` 只放真实存在且属于这条事实的文件，步骤引用过的文件也在其中。
- `vuln` 是这条事实剖面（`profile`）与等级（`severity`、`severity_note`）的原样转写：键与快照一致、值逐字，步骤引用写报告内相对路径；这条事实没有 `profile` 就省略整个 `vuln` 键。
- `review` 原样抄，没有就省略。
- 不写其他键。

## 四、不写什么

- 等级只逐字转写事实已有的标注；不自评等级，不写评分、CVSS、优先级。
- 不写概览、结论清单、范围与限制、免责声明，不写目录。
- 复验清单、根因分析、影响数据示例一律不单开节：复验材料只在「测试账号与会话上下文」与报告交接记录里说，根因并进描述，数据样本并进危害。
- 不写没有 `snapshot.json` 依据的推测；不用「综上所述」「建议尽快修复」这类空话，不用 emoji、HTML、YAML front matter。

## 五、写法

- 简体中文、陈述句、一句一个事实；接口路径、报文、字段名、命令、标识符保持原文。代码块标语言（`json` / `http` / `bash` / `text`）。
- 证据一律相对链接，不得使用绝对路径。
- 这份报告会被原样转成飞书知识库文档：只用上述元素（标题、段落、有序列表、代码块、引用、相对链接），不用表格与图片——表格和图片在转换时会丢结构。
- 校验不过的报告状态是 `incomplete`，缺什么会在 `checks.json` 里点名——宁可短，不要空、不要编。
