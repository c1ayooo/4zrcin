---
name: zrcin-vuln-report
description: 单漏洞报告体例（自动报告用）：产物是 index.md 与 findings.json，只写一条漏洞；复现按 Step 式逐步展开，每步带证据引用。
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

全篇顺序固定，每节都有则必写、无则不写，不凑章节：

1. **标题**：`# <fact id> <title>`，全篇唯一一级标题。
2. **描述**：这是什么问题、会造成什么后果。只写 `snapshot.json` 能支持的内容，不推断攻击链。
3. **复现方式（Step 式）**：把复现拆成有序步骤，每步固定三段——这一步做什么（含前置条件：会话、网络位置、输入）、实际发出的最小命令或原始报文（代码块，标注语言，≤20 行）、这一步预期看到什么。**每个有证据支持的步骤必须紧跟证据链接** `[<文件>](evidence/<文件>)`，只引属于这条事实的文件；没有证据的步骤如实写「此步无留证」。复现照做即可重现，不省略关键步骤。
4. **证据清单**：这条事实在 `evidence/` 下的全部文件，相对链接逐个列出，一句话说明各自证明了什么。
5. **核验记录**：`snapshot.json` 里这条事实的 `review`——结论（`pass` / `needs_evidence` / `reject`）、时间、断言版本、`by` 或 `verifier_run`；没有就写「尚无核验记录」。

全文不超过 60 行。`snapshot.json` 里的 `refs` 是打不开的出处，不是证据：可以作为文字写进描述或复现方式，不能写成证据链接。

## 三、findings.json 字段

数组，一个对象，字段与 zrcin-report 相同：

```json
{"fact":"f_x","fact_claim_version":2,"title":"…","description":"…","reproduction":"…",
 "evidence":["evidence/e_x-name"],
 "review":{"verdict":"pass","notes":"…","claim_version":2,"at":"2026-01-02T03:04:05Z","by":"verifier","verifier_run":"run_x"}}
```

- `fact` 原样抄 `snapshot.json` 的 `id`；`fact_claim_version` 从该事实的 `claim_version` 原样抄，不得自拟。
- `description` / `reproduction` 与正文一致，不能空；`evidence` 只放真实存在且属于这条事实的文件；`review` 原样抄，没有就省略。
- 不写其他键。

## 四、不写什么

- 不写等级、评分、CVSS、优先级；严重程度已在事实的 `severity` 里，正文不复述不推导。
- 不写概览、结论清单、范围与限制、修复建议、免责声明，不写目录。
- 不写没有 `snapshot.json` 依据的推测；不用「综上所述」「建议尽快修复」这类空话，不用 emoji、HTML、YAML front matter。

## 五、写法

- 简体中文、陈述句、一句一个事实；代码块标语言（`json` / `http` / `bash` / `text`）。
- 证据一律相对链接，不得使用绝对路径。
- 这份报告会被原样转成飞书知识库文档：只用上述元素（标题、段落、有序列表、代码块、引用、相对链接），不用表格与图片——表格和图片在转换时会丢结构。
- 校验不过的报告状态是 `incomplete`，缺什么会在 `checks.json` 里点名——宁可短，不要空、不要编。
