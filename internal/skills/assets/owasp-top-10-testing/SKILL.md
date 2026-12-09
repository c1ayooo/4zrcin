---
name: owasp-top-10-testing
description: 按 OWASP Top 10 组织授权安全评估、分类报告或合规映射时用：分类名、逐类覆盖记录方式与必须如实标注的评估边界。
---

# OWASP Top 10 覆盖评估

只对已授权且在约定范围内的目标进行。OWASP 是风险分类，不是覆盖承诺：每一类是否测过，由本轮实际做的事决定。用户要求旧版或特定合规版本时，先确认版本并在结果里准确标注。

## 分类参照

OWASP Top 10:2025：

| 类别 | 分类名称 |
| --- | --- |
| A01 | Broken Access Control（包含 SSRF） |
| A02 | Security Misconfiguration |
| A03 | Software Supply Chain Failures |
| A04 | Cryptographic Failures |
| A05 | Injection |
| A06 | Insecure Design |
| A07 | Authentication Failures |
| A08 | Software or Data Integrity Failures |
| A09 | Security Logging & Alerting Failures |
| A10 | Mishandling of Exceptional Conditions |

API 专项对照 OWASP API Security Top 10:2023（API1 对象级授权、API3 对象属性级授权、API5 功能级授权等），测试边界与 api-security-testing 一致。

## 逐类记录

- 每类单独记录：是否尝试、依据的证据、结论、限制与未评估原因。
- 结论状态只有四种：已确认、有线索待验证、未发现已确认问题、未评估。
- 只要求把已有结果映射到类别时，用现有证据，不启动新测试。

## 必须如实标注的边界

- 供应链、构建与发布链的评估需要依赖与流水线材料，没有就标未评估或部分评估。
- 存储加密与密钥管理需要源代码或基础设施证据，外部黑盒测试不足以判定。
- 设计意图、构建信任边界、日志告警管线可能整体超出本轮可见范围；看不见的不标「通过」。
- 访问控制结论需要合适的测试身份与授权数据，缺少时写明限制。
- 有限的异常输入测试不等于覆盖全部内部异常路径，写清具体测试面。

最终摘要先列确认的问题，再列待验证线索与未评估类别；不得因没有发现问题或提前结束而声称「已通过全项评估」。

## 来源

改写自 ARTEX-Pro 的同名技能（原作者 Autumn-27，AGPL-3.0），上游改写自 usestrix/strix（Apache-2.0）；分类名来自 OWASP Top 10:2025（CC BY 3.0）与 OWASP API Security Top 10:2023（CC BY-SA 4.0）。本仓随 4zrcin 以 AGPL-3.0 发布；上游许可见其各自声明。
