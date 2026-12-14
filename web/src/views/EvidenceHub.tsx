// 证据 group：证据 / 事实 / 流量 / 漏洞 share one page. A container, not a
// rewrite: each child keeps its own <Page> header and logic. 漏洞是与证据同源的
// 结论（每条都指回事实与原始材料），所以它在这里是一个 tab，而不是侧栏另一项。

import { PageTabsContext } from '@/components/Page'
import { TabBar, type TabItem } from '@/components/TabBar'
import { EvidenceView } from './Evidence'
import { Facts } from './Facts'
import { Traffic } from './Traffic'
import { Vulns } from './Vulns'

export type EvidenceTab = 'evidence' | 'facts' | 'traffic' | 'vulns'

const EVIDENCE_TABS: readonly TabItem<EvidenceTab>[] = [
  { id: 'evidence', label: '证据' },
  { id: 'facts', label: '事实' },
  { id: 'traffic', label: '流量' },
  { id: 'vulns', label: '漏洞' },
]

export function EvidenceHub({
  tab,
  onTab,
  projectID,
}: {
  tab: EvidenceTab
  onTab: (t: EvidenceTab) => void
  projectID?: string
}) {
  return (
    <PageTabsContext.Provider value={<TabBar tabs={EVIDENCE_TABS} tab={tab} onTab={onTab} ariaLabel="证据" panelId="evidence-panel" />}>
      <div id="evidence-panel" role="tabpanel" aria-labelledby={`evidence-panel-tab-${tab}`} className="isolate h-full min-h-0 min-w-0 overflow-hidden bg-background">
        {tab === 'evidence' ? <EvidenceView /> : tab === 'facts' ? <Facts /> : tab === 'traffic' ? <Traffic /> : <Vulns lockedProject={projectID ?? ''} />}
      </div>
    </PageTabsContext.Provider>
  )
}
