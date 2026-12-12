import { Fragment, type ReactNode } from 'react'
import { Badge } from '@cyber/ui'
import { severityLabel, severityVariant } from '@/lib/format'
import type { VulnDetails } from '@/lib/types'

/** 详情里一个自然标题的分节：数据里缺的段整段不渲染，不摆空标题。 */
export function DetailSection({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-2 border-t border-hairline pt-4 first:border-t-0 first:pt-0">
      <h3 className="zrcin-section-title">{title}</h3>
      {children}
    </section>
  )
}

/**
 * 十段剖面里由结构化字段直接承载的段，漏洞详情抽屉与报告预览共用同一套呈现：
 * 等级与依据 → 类型 → 影响资产 → URL → 描述 → 测试账号与会话上下文 → 复现步骤
 * → 危害 → 修复建议（名称在两页各自的标题位）。写全哪些槽位由executor按现场
 * 判断，读侧只渲染有内容的段——缺省是「还没有写」，不是「没有危害」。
 *
 * 两页各有一处来源不同，由槽位交给调用方：
 * - 描述段：详情用 summary/doc，报告用 findings.json 的 description，从
 *   `description` 传入（传了才渲染该段，插在 URL 与测试账号之间）。
 * - 复现步骤的证据引用：详情按 evidence_by_source 映射开库内预览，报告按
 *   报告内相对路径开 EvidencePreview，从 `renderStepEvidence` 传入；不传按
 *   纯文本照录（映射不中的引用不猜路径）。
 *
 * `impactLine` 是报告体例的「首屏判决书」（名称 + 等级 + 一句话终局危害）：
 * 漏洞详情的影响行在列表行上，详情不传它。
 */
export function VulnProfileSections({
  profile,
  severity,
  severityNote,
  impactLine = false,
  description,
  renderStepEvidence,
}: {
  profile: VulnDetails
  severity?: string
  severityNote?: string
  impactLine?: boolean
  description?: ReactNode
  renderStepEvidence?: (cite: string) => ReactNode
}) {
  return (
    <>
      {(severity || severityNote || (impactLine && profile.impact)) && (
        <DetailSection title="等级与依据">
          <div className="flex flex-wrap items-center gap-2">
            {severity && (
              <Badge size="sm" variant={severityVariant(severity)}>
                {severityLabel(severity)}
              </Badge>
            )}
            {severityNote && (
              <p className="zrcin-break text-caption text-ink-2">{severityNote}</p>
            )}
          </div>
          {impactLine && profile.impact && (
            <p className="zrcin-break text-body text-ink-2">{profile.impact}</p>
          )}
        </DetailSection>
      )}
      {(profile.vuln_type || profile.cwe) && (
        <DetailSection title="类型">
          <p className="text-body text-ink-2">
            {profile.vuln_type}
            {profile.cwe && (
              <span className="zrcin-mono ml-2 text-caption text-ink-3">{profile.cwe}</span>
            )}
          </p>
        </DetailSection>
      )}
      {(profile.assets ?? []).length > 0 && (
        <DetailSection title="影响资产">
          <ul className="space-y-1" role="list">
            {profile.assets!.map((a, i) => (
              <li key={`${a}-${i}`} className="zrcin-break text-body text-ink-2">
                {a}
                {i === 0 && profile.assets!.length > 1 && (
                  <span className="ml-2 text-meta text-ink-3">主资产</span>
                )}
              </li>
            ))}
          </ul>
        </DetailSection>
      )}
      {(profile.urls ?? []).length > 0 && (
        <DetailSection title="URL">
          <ul className="space-y-1" role="list">
            {profile.urls!.map((u, i) => (
              <li key={`${u}-${i}`} className="zrcin-break font-mono text-caption text-ink-2">
                {u}
              </li>
            ))}
          </ul>
        </DetailSection>
      )}
      {description && <DetailSection title="描述">{description}</DetailSection>}
      {profile.accounts && (
        <DetailSection title="测试账号与会话上下文">
          <p className="zrcin-break whitespace-pre-wrap text-caption leading-relaxed text-ink-2">
            {profile.accounts}
          </p>
        </DetailSection>
      )}
      {(profile.steps ?? []).length > 0 && (
        <DetailSection title="复现步骤">
          <ol className="space-y-3" role="list">
            {profile.steps!.map((s, i) => (
              <li
                key={`${s.title}-${i}`}
                className="space-y-1.5 rounded-lg border border-hairline bg-surface-2/40 p-3"
              >
                <div className="flex items-baseline gap-2">
                  <span className="zrcin-nums font-mono text-meta text-ink-3">{i + 1}</span>
                  <span className="text-ui font-medium text-ink">{s.title}</span>
                </div>
                {s.context && <p className="zrcin-break text-caption text-ink-2">{s.context}</p>}
                {s.request && (
                  <pre className="zrcin-inset zrcin-break whitespace-pre-wrap rounded p-2 font-mono text-meta leading-4 text-ink-2">
                    {s.request}
                  </pre>
                )}
                {s.result && (
                  <p className="zrcin-break text-caption text-ink-2">
                    <span className="text-ink-3">结果：</span>
                    {s.result}
                  </p>
                )}
                {(s.evidence ?? []).length > 0 && (
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                    {s.evidence!.map((cite) =>
                      renderStepEvidence ? (
                        <Fragment key={cite}>{renderStepEvidence(cite)}</Fragment>
                      ) : (
                        <span key={cite} className="zrcin-break font-mono text-meta text-ink-3">
                          {cite}
                        </span>
                      ),
                    )}
                  </div>
                )}
              </li>
            ))}
          </ol>
        </DetailSection>
      )}
      {((profile.harms ?? []).length > 0 || profile.sample || profile.boundary) && (
        <DetailSection title="危害">
          {(profile.harms ?? []).length > 0 && (
            <ul className="space-y-1" role="list">
              {profile.harms!.map((h, i) => (
                <li key={`${h}-${i}`} className="zrcin-break text-body text-ink-2">
                  {i + 1}. {h}
                </li>
              ))}
            </ul>
          )}
          {profile.sample && (
            <div className="zrcin-inset zrcin-break whitespace-pre-wrap rounded p-2 font-mono text-meta leading-4 text-ink-2">
              {profile.sample}
            </div>
          )}
          {profile.boundary && (
            <p className="zrcin-break text-caption text-ink-3">
              <span>边界：</span>
              {profile.boundary}
            </p>
          )}
        </DetailSection>
      )}
      {(profile.fixes ?? []).length > 0 && (
        <DetailSection title="修复建议">
          <ol className="space-y-1" role="list">
            {profile.fixes!.map((f, i) => (
              <li key={`${f}-${i}`} className="zrcin-break text-body text-ink-2">
                {i + 1}. {f}
              </li>
            ))}
          </ol>
        </DetailSection>
      )}
    </>
  )
}
