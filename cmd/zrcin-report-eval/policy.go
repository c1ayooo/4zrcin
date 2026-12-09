package main

// defaultPolicy 与 zrcin-report 技能文档同源（internal/skills/assets/zrcin-report/SKILL.md：
// 每条漏洞固定四项、每条不超过 40 行）：技能文档改了行数或必含项，这里的常量要同笔改。
func defaultPolicySummary() string {
	return "整项目体例：每条漏洞一节且不超过 40 行；必含项：描述、复现方式、证据文件、核验记录"
}

func defaultPolicyRequired() []string {
	return []string{"描述", "复现方式", "证据文件", "核验记录"}
}

const evalBaseURLEnv = "ZRCIN_EVAL_BASE_URL"
const evalTokenEnv = "ZRCIN_EVAL_TOKEN"
