import { DisclosureCard } from '@cyber/ui'
import { MiniMarkdown } from '@/components/MiniMarkdown'

/**
 * Read-only preview of the report体例 the writer actually follows. The source
 * of truth is internal/skills/assets/zrcin-report/SKILL.md ("二、正文结构" and
 * "三、每条漏洞的十段骨架"), not the report-page copy: restating the outline in
 * prose here would be a second version that drifts. Keep this list to the
 * section names and their order; the skill decides wording and逐一槽位.
 *
 * This is a description of what will be written, not an empty report to fill
 * in — there is no form, no placeholder row and nothing here that edits data.
 */
const STRUCTURE = `报告正文一律简体中文，接口路径、报文、字段名保持原文。固定顺序：

1. **概况** — 标题取报告标题；测试对象、各等级结论数、漏洞清单（编号 / 等级 / 名称）。概况不用表格。
2. **每条漏洞一节** — 按入库顺序，固定十段骨架：`

const SECTIONS = [
  '等级与定级依据',
  '类型与 CWE',
  '影响资产',
  '漏洞 URL',
  '描述',
  '测试账号与会话上下文',
  '复现步骤',
  '危害',
  '修复建议',
  '核验记录',
]

const TAIL = `有内容的段都写，没有的段不写，不凑段、不换序。逐字槽位（URL、资产、等级、请求块、证据引用、核验记录、概况计数）原样转写，校验侧逐项核对。

3. **附录「复验说明」** — 登录方式、测试账号角色、凭证过期后的换取路径；只写剖面里有的内容，没有就如实说明。

产物固定两份：\`index.md\`（正文）与 \`findings.json\`（机器可读行）。已撤回的事实不写，报告不脱敏。`

export function ReportStructureCard() {
  return (
    <DisclosureCard
      bodyID="report-structure"
      header={<h3 className="zrcin-section-title">默认报告结构</h3>}
      title="展开查看体例"
      collapsedPreview={<span className="text-caption text-ink-3">概况 → 每条漏洞十段 → 附录复验说明</span>}
    >
      <div className="space-y-2">
        <MiniMarkdown text={STRUCTURE} />
        <ol className="zrcin-nums space-y-1 pl-5 text-caption leading-relaxed text-ink-2 [list-style:decimal]">
          {SECTIONS.map((s) => <li key={s}>{s}</li>)}
        </ol>
        <MiniMarkdown text={TAIL} />
      </div>
    </DisclosureCard>
  )
}
