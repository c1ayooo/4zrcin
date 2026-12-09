package main

// defaultPolicy 与 zrcin-report 技能文档同源（internal/skills/assets/zrcin-report/SKILL.md：
// 每洞按十段骨架出稿、每节不超过 200 行）：技能文档改了段名或行数，这里的
// 常量要同笔改。必含段不含「漏洞URL」与「测试账号与会话上下文」——这两段
// 没有内容时如实不写（非 HTTP 漏洞没有 URL 段）。
func defaultPolicySummary() string {
	return "整项目体例：每洞按十段骨架出稿，每节不超过 200 行；必含段：等级与定级依据、类型与 CWE、影响资产、描述、复现步骤、危害、修复建议、核验记录"
}

func defaultPolicyRequired() []string {
	return []string{"等级与定级依据", "类型与 CWE", "影响资产", "描述", "复现步骤", "危害", "修复建议", "核验记录"}
}

const defaultPolicyLines = 200

const evalBaseURLEnv = "ZRCIN_EVAL_BASE_URL"
const evalTokenEnv = "ZRCIN_EVAL_TOKEN"
