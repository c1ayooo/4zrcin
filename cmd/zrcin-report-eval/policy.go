package main

// defaultPolicy 是评测内置的写作规则：十段骨架的必含段与每节行数上限。它
// 只描述「评测按什么规则打分」，不再声称与 zrcin-report 技能文档同源——本树
// 的报告生成是内核报告（internal/report，见 docs/report-eval.md 的受限形态），
// 技能文档不强制段名与行数；指标退为格式层检查，语义判断在人工审阅里。
// 必含段不含「漏洞URL」与「测试账号与会话上下文」——这两段没有内容时如实
// 不写（非 HTTP 漏洞没有 URL 段）。
func defaultPolicySummary() string {
	return "整项目体例：每洞按十段骨架出稿，每节不超过 200 行；必含段：等级与定级依据、类型与 CWE、影响资产、描述、复现步骤、危害、修复建议、核验记录"
}

func defaultPolicyRequired() []string {
	return []string{"等级与定级依据", "类型与 CWE", "影响资产", "描述", "复现步骤", "危害", "修复建议", "核验记录"}
}

const defaultPolicyLines = 200

const evalBaseURLEnv = "ZRCIN_EVAL_BASE_URL"
const evalTokenEnv = "ZRCIN_EVAL_TOKEN"
