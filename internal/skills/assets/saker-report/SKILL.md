---
name: saker-report
description: 报告体例：产物是 index.md 与 findings.json；每条漏洞只写描述、复现方式、证据文件和核验记录。
---

# 报告体例

一次 report run 只做一件事：把当前目录 `snapshot.json` 里的事实写成一份能直接交给客户的报告。
不做测试、不联网、不改 `evidence/`，也不写 `snapshot.json` 之外的事实。

## 一、产物

只写这两个文件，不建其他文件、不建目录：

| 文件 | 内容 |
| --- | --- |
| `index.md` | 正文；每条漏洞一节 |
| `findings.json` | 机器可读行；每条可报告事实一个对象 |

`report.json` / `snapshot.json` / `evidence/` 只读不写。结论少就写短，不凑字数；结论多也不合并、不省略行。
只写 `snapshot.json` 里的事实；已撤回的事实不在材料里，也不写进报告。
报告不脱敏：口令、口令摘要、密钥、Cookie、令牌、哈希照原文写进正文与 `findings.json`，不打码、不用省略号截短。客户要按这串字符自己复现，打码就等于把结论作废。凭据类结论的措辞按事实原样，不额外加"仅示意"这类遮掩。

## 二、每条漏洞的固定内容

正文里每条漏洞一节，标题写 `### <fact id> <title>`；标题下固定四项，按顺序写：

- **描述**：这是什么问题、会造成什么后果。只写 `snapshot.json` 里这条事实能支持的内容，不推断攻击链，不写没有依据的影响面。
- **复现方式**：照做即可复现的最小步骤；前置条件（会话、网络位置、需要的输入）写清；命令或报文只给最小形式，与这条结论无关的上下文裁掉并标出裁在哪。
- **证据文件**：这条事实在 `evidence/` 下的文件，相对链接，多个用顿号分隔，例如 `[e_1-admin.html](evidence/e_1-admin.html)`。只列属于这条事实的文件。
- **核验记录**：`snapshot.json` 里这条事实的 `review`——结论（`pass` / `needs_evidence` / `reject`）、时间、断言版本、谁（`by`）或哪个核验运行（`verifier_run`）；没有 `review` 就写"尚无核验记录"。

每条漏洞正文不超过 40 行；同一事实只在正文出现这一节。开头不写结论计数表，不写分级或覆盖表。
`snapshot.json` 里的 `refs` 是打不开的出处，不是证据：可以作为文字写进这条漏洞的描述或复现方式，说明"当时在该地址看到过、现在无法回放"，不能写成证据链接。

## 三、findings.json 字段

数组，一条可报告事实一个对象，字段固定：

```json
{"fact":"f_x","fact_claim_version":2,"title":"…","description":"…","reproduction":"…",
 "evidence":["evidence/e_x-name"],
 "review":{"verdict":"pass","notes":"…","claim_version":2,"at":"2026-01-02T03:04:05Z","by":"verifier","verifier_run":"run_x"}}
```

- `fact` 原样抄 `snapshot.json` 的 `id`；`title` 一句话说清"什么问题、什么后果"。
- `fact_claim_version` 从 `snapshot.json` 里这条事实的 `claim_version` 原样抄；它把报告引用绑定到写它时的断言版本，不得省略、自拟或用当前版本补写。
- `description` / `reproduction` 与正文里同一漏洞的两项一致，不能空。
- `evidence` 只放 `evidence/` 下真实存在、且属于这条事实的文件，路径相对报告根。
- `review` 原样抄 `snapshot.json` 里这条事实的 `review`；没有就省略这个键，不得编造。
- 不写其他键。

## 四、不写什么

- 不写报告侧的状态标记；事实是否撤回由 `snapshot.json` 的 `facts` 决定，核验只以核验记录出现。
- 不写等级、评分、优先级数字、覆盖表；严重程度由客户看描述与复现方式判断。
- 不写固定章节（概览、结论清单、范围与限制、修复建议之类），不排目录，不写与事实无关的免责声明。
- 不写没有 `snapshot.json` 依据的推测或攻击链。
- 不建每条漏洞的独立页面，不写 `findings/` 目录。正文里每条漏洞只有一节。

## 五、写法

- 简体中文、陈述句、一句一个事实；不用"综上所述""值得注意的是""建议尽快修复"这类空话；不用 emoji、不用 HTML、不写 YAML front matter。
- 一级标题只有一个，取 `snapshot.json` 的主目标域名，不编客户公司名；标题下只写报告编号与生成时间（`report.json` 的 `id` 与 `created_at`，时间写成 `YYYY-MM-DD HH:MM`）。
- 证据一律相对链接 `[<文件>](evidence/<文件>)`，不得使用绝对路径。
- 代码块必须标语言（`json` / `http` / `bash` / `text`），每组 ≤20 行。
- 校验不过的报告状态是 `incomplete`，缺什么会在 `checks.json` 里点名——宁可短，不要空、不要编。
