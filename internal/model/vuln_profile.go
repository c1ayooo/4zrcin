package model

import (
	"fmt"
	"slices"
	"strings"
)

// VulnDetails is the structured write-up of one vulnerability, mapped from the
// ten-section skeleton of github.com/v-yun/vuln-report-skill (MIT, see NOTICE).
// The writer fills the slots the evidence can answer and leaves the rest empty,
// so a read side renders only the sections that carry content. Shape validity
// is structural only and is judged where the write-up enters the ledger
// (ledger.VulnProfileReason): a step names a title, and its evidence citations
// resolve to the fact's own evidence. Content is never judged by the parse
// layer.
//
// The whole struct is part of the assertion fingerprint (store.claimHash):
// adding a URL, a step or a harm line changes what the claim rests on, which is
// exactly what a reviewer re-judges.
type VulnDetails struct {
	// VulnType is the vulnerability type in full words; CWE (e.g. "CWE-639")
	// is optional.
	VulnType string `json:"vuln_type,omitempty"`
	CWE      string `json:"cwe,omitempty"`
	// Assets are the affected assets, first entry = primary (domain/scope).
	// They coexist with Fact.EntityRef: EntityRef names the observed entity,
	// Assets name the affected surface.
	Assets []string `json:"assets,omitempty"`
	// URLs are the vulnerable URLs, a plain list.
	URLs []string `json:"urls,omitempty"`
	// Impact is the one-line end-state harm the list page shows.
	Impact string `json:"impact,omitempty"`
	// Accounts describes the test accounts and session context: roles, how
	// they were obtained, isolation, environment. It deliberately has no slot
	// for the credentials themselves — those never enter facts or evidence.
	Accounts string     `json:"accounts,omitempty"`
	Steps    []VulnStep `json:"steps,omitempty"`
	// Harms enumerate the harm lines, each carrying an already-verified fact.
	Harms []string `json:"harms,omitempty"`
	// Sample is a plaintext sample of the affected data (optional).
	Sample string `json:"sample,omitempty"`
	// Boundary states what was not done (optional).
	Boundary string `json:"boundary,omitempty"`
	// Fixes are the remediation suggestions, numbered entries.
	Fixes []string `json:"fixes,omitempty"`
}

// VulnStep is one reproduction step: a one-sentence title, the operating
// context, the raw request block, the verbatim result, and citations pointing
// at members of the fact's own evidence. A negative control (the experiment
// that ruled out the normal-feature explanation) is a step like any other.
type VulnStep struct {
	Title    string   `json:"title"`
	Context  string   `json:"context,omitempty"`
	Request  string   `json:"request,omitempty"`
	Result   string   `json:"result,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
}

// CloneProfile deep-copies a write-up so no two holders (the ledger and a
// detached row, the parse layer and a stored fact) share list backing.
func CloneProfile(in *VulnDetails) *VulnDetails {
	if in == nil {
		return nil
	}
	value := *in
	value.Assets = slices.Clone(in.Assets)
	value.URLs = slices.Clone(in.URLs)
	value.Harms = slices.Clone(in.Harms)
	value.Fixes = slices.Clone(in.Fixes)
	value.Steps = slices.Clone(in.Steps)
	for i := range value.Steps {
		value.Steps[i].Evidence = slices.Clone(value.Steps[i].Evidence)
	}
	return &value
}

// 展示槽位的长度上限：一份只数字数、不看内容的格式契约，与「每步必须有标题」
// 同一类——上限管的是展示槽位放不放得下，不管写得好不好。只有按证据补写的产物
// 受它约束（verifier：超限时原样反馈重写一轮）；执行者的声明通道与评测样本的
// 灌入通道都不设这道闸——超长的值照样可用，原样入账（样本语料是固定材料，改它
// 会让前后两份评测记录不可比）。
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
	add := func(slot, value string, limit int) {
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
