import { useState } from 'react'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { provenanceMark, SILENT_COMPLETION_LABEL } from '@/lib/kalman'
import type { DoneProvenance, Fact } from '@/lib/types'

/**
 * 因运行完成而落 done 的意图的溯源卡：完成时那次运行的结算记录冻结了它落账的
 * 事实与断言版本（只有指针），这里逐条列出——「当时接受了什么」以冻结清单为准，
 * 之后被更正或撤回的条目带标记。结束类别是 completed_silent 时完成没有任何
 * 产出依据，整卡只给这一句标注。判定完成的意图有自己的回执徽章
 * （DoneDeclaredBadge），不经过这里；键缺席（旧运行、判定完成）时不渲染。
 */
export function DoneProvenanceCard({
  provenance,
  facts,
}: {
  provenance: DoneProvenance
  /** The intent's fact page, splitting 已变化 into 已更正/已撤回; may be truncated. */
  facts?: Fact[]
}) {
  const silent = provenance.outcome_category === 'completed_silent'
  const changed = provenance.changed ?? []
  const byID = new Map((facts ?? []).map((f) => [f.id, f]))
  const rows = provenance.facts ?? []
  // 长清单把过程推出首屏：先列前六条，其余收在页脚开关后面（登记的事实先例）。
  const [showAll, setShowAll] = useState(false)
  const rest = rows.slice(6)
  const line = (claim: { fact_id: string; claim_version: number }) => {
    const mark = provenanceMark(claim, changed, byID.get(claim.fact_id))
    return (
      <>
        <span className="zrcin-mono zrcin-break min-w-0 flex-1 text-caption text-ink-2">{claim.fact_id}</span>
        <span className="zrcin-mono flex-none text-meta text-ink-3">v{claim.claim_version}</span>
        {mark && (
          <span className={`flex-none text-eyebrow ${mark === '已更正' ? 'font-semibold text-warning' : 'italic text-ink-3'}`}>
            {mark}
          </span>
        )}
      </>
    )
  }
  return (
    <div className="overflow-hidden rounded-lg border border-hairline bg-card">
      <div className="flex flex-wrap items-baseline gap-x-2.5 px-3.5 pb-1.5 pt-2">
        <span className="zrcin-eyebrow">完成溯源</span>
        <span className="zrcin-mono text-meta text-ink-3">{provenance.run_id}</span>
        {changed.length > 0 && <span className="text-meta font-semibold text-warning">已变 {changed.length}</span>}
      </div>
      {silent ? (
        <div className="border-t border-hairline px-3.5 py-2 text-caption font-semibold text-warning">
          {SILENT_COMPLETION_LABEL}
        </div>
      ) : (
        rows.length > 0 && (
          <div className="border-t border-hairline">
            <div className="flex flex-col gap-0.5 px-2.5 py-2">
              {rows.slice(0, 6).map((claim) => (
                <div key={claim.fact_id} className="flex min-w-0 items-baseline gap-2 px-1 py-0.5">
                  {line(claim)}
                </div>
              ))}
            </div>
            {rest.length > 0 && (
              <>
                <div id="provenance-facts-rest" hidden={!showAll}>
                  {showAll && (
                    <div className="flex flex-col gap-0.5 border-t border-hairline px-2.5 py-2">
                      {rest.map((claim) => (
                        <div key={claim.fact_id} className="flex min-w-0 items-baseline gap-2 px-1 py-0.5">
                          {line(claim)}
                        </div>
                      ))}
                    </div>
                  )}
                </div>
                <button
                  type="button"
                  aria-expanded={showAll}
                  aria-controls="provenance-facts-rest"
                  className="flex w-full items-center gap-1.5 border-t border-hairline px-3.5 py-1.5 text-left text-caption text-ink-3 transition-colors hover:bg-surface-2/50"
                  onClick={() => setShowAll((v) => !v)}
                >
                  {showAll ? (
                    <ChevronDown className="size-3.5 flex-none" aria-hidden="true" />
                  ) : (
                    <ChevronRight className="size-3.5 flex-none" aria-hidden="true" />
                  )}
                  {showAll ? '收起' : `展开其余 ${rest.length} 条`}
                </button>
              </>
            )}
          </div>
        )
      )}
    </div>
  )
}
