package model

import (
	"fmt"
	"strings"
)

// 展示槽位的长度上限：一份只数字数、不看内容的格式契约，与「每步必须有标题」
// 同一类——上限管的是展示槽位放不放得下，不管写得好不好。措辞管不住长度
// （同一条提示词措辞三轮实测 64→81 字的标题），所以计数由机器做：按证据补写
// 的产物超限时原样反馈重写一轮（verifier），声明通道超限时原样入账并逐槽位
// 告警（ledger）。补写与声明两处共用这一份定义，不各写一份。
//
// doc、步骤的 request/result、sample、boundary、accounts 承载原文，不设上限：
// 原文没有「太长」的形状，截断它们等于改写证据。
const (
	WritingLimitTitle        = 48  // 标题：句式「<资产> 存在 <漏洞类型>，<终局危害>」的一行
	WritingLimitSummary      = 120 // 摘要：固定两句（问题一句、后果一句）
	WritingLimitImpact       = 80  // profile.impact：终局危害一句话
	WritingLimitHarm         = 100 // profile.harms 每条：一句已验证的结论
	WritingLimitFix          = 100 // profile.fixes 每条：一句可执行的建议
	WritingLimitSeverityNote = 200 // severity_note：一句定级依据
	WritingLimitStepTitle    = 40  // 复现步骤标题：一句话
	WritingLimitStepContext  = 200 // 复现步骤上下文：两行以内的说明
)

// TextViolation 是一处超限：哪个槽位、多少字、上限多少。Slot 用声明体里的
// 字段路径（title、profile.steps[1].context），报错可以直接照着重写。
type TextViolation struct {
	Slot  string
	Runes int
	Limit int
}

func (v TextViolation) String() string {
	return fmt.Sprintf("%s %d 字（上限 %d）", v.Slot, v.Runes, v.Limit)
}

// FormatTextViolations 把违规列表拼成一条可直接拿去反馈的报错。
func FormatTextViolations(vs []TextViolation) string {
	parts := make([]string, len(vs))
	for i, v := range vs {
		parts[i] = v.String()
	}
	return strings.Join(parts, "、")
}

// WritingLimitViolations 检查一条漏洞事实的展示槽位长度：标题、摘要、定级依据
// 与结构化剖面里的 impact、每条 harms/fixes、每步的标题与上下文。只数 rune，
// 不看内容、不按关键词；空槽位与 nil 剖面如实跳过（缺省不是超限）。返回的
// 列表为空表示全部合规。
func WritingLimitViolations(title, summary, severityNote string, p *VulnDetails) []TextViolation {
	var viols []TextViolation
	add := func(slot string, value string, limit int) {
		if n := len([]rune(value)); n > limit {
			viols = append(viols, TextViolation{Slot: slot, Runes: n, Limit: limit})
		}
	}
	add("title", title, WritingLimitTitle)
	add("summary", summary, WritingLimitSummary)
	add("severity_note", severityNote, WritingLimitSeverityNote)
	if p == nil {
		return viols
	}
	add("profile.impact", p.Impact, WritingLimitImpact)
	for i, h := range p.Harms {
		add(fmt.Sprintf("profile.harms[%d]", i), h, WritingLimitHarm)
	}
	for i, f := range p.Fixes {
		add(fmt.Sprintf("profile.fixes[%d]", i), f, WritingLimitFix)
	}
	for i, s := range p.Steps {
		add(fmt.Sprintf("profile.steps[%d].title", i), s.Title, WritingLimitStepTitle)
		add(fmt.Sprintf("profile.steps[%d].context", i), s.Context, WritingLimitStepContext)
	}
	return viols
}
