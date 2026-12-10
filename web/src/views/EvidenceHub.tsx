// 发现与证据 group (docs/34 §1.2): 证据 / 事实 / 流量 / 资产 share one page. A
// container, not a rewrite: each child keeps its own <Page> header and logic.

import { PageTabsContext } from '@/components/Page'
import { TabBar, type TabItem } from '@/components/TabBar'
import { Assets } from './Assets'
import { EvidenceView } from './Evidence'
import { Facts } from './Facts'
import { Traffic } from './Traffic'

export type EvidenceTab = 'evidence' | 'facts' | 'traffic' | 'assets'

const EVIDENCE_TABS: readonly TabItem<EvidenceTab>[] = [
  { id: 'evidence', label: '证据' },
  { id: 'facts', label: '事实' },
  { id: 'traffic', label: '流量' },
  { id: 'assets', label: '资产' },
]

export function EvidenceHub({
  tab,
  onTab,
}: {
  tab: EvidenceTab
  onTab: (t: EvidenceTab) => void
}) {
  return (
    <PageTabsContext.Provider value={<TabBar tabs={EVIDENCE_TABS} tab={tab} onTab={onTab} ariaLabel="证据" panelId="evidence-panel" />}>
      <div id="evidence-panel" role="tabpanel" aria-labelledby={`evidence-panel-tab-${tab}`} className="isolate h-full min-h-0 min-w-0 overflow-hidden bg-background">
        {tab === 'evidence' ? <EvidenceView /> : tab === 'facts' ? <Facts /> : tab === 'traffic' ? <Traffic /> : <Assets />}
      </div>
    </PageTabsContext.Provider>
  )
}
