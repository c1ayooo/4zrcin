// 指挥 group (docs/34 §1.2): 决策 / 记忆 / 审批记录 share one page. A container, not a
// rewrite: each child keeps its own <Page> header and logic, so the group only
// supplies the quiet tab strip and a stable scroll frame.

import { PageTabsContext } from '@/components/Page'
import { TabBar, type TabItem } from '@/components/TabBar'
import type { BoardResponse } from '@/lib/types'
import { ApprovalRecords } from './ApprovalRecords'
import { Decisions } from './Decisions'
import { Memory } from './Memory'

export type CommanderTab = 'decisions' | 'memory' | 'approvals'

const COMMANDER_TABS: readonly TabItem<CommanderTab>[] = [
  { id: 'decisions', label: '决策' },
  { id: 'memory', label: '记忆' },
  { id: 'approvals', label: '审批记录' },
]

export function CommanderView({
  tab,
  onTab,
  board,
}: {
  tab: CommanderTab
  onTab: (t: CommanderTab) => void
  board?: BoardResponse
}) {
  return (
    <PageTabsContext.Provider value={<TabBar tabs={COMMANDER_TABS} tab={tab} onTab={onTab} ariaLabel="指挥" panelId="commander-panel" />}>
      <div id="commander-panel" role="tabpanel" aria-labelledby={`commander-panel-tab-${tab}`} className="isolate h-full min-h-0 min-w-0 overflow-hidden bg-background">
        {tab === 'decisions' ? <Decisions board={board} /> : tab === 'memory' ? <Memory /> : <ApprovalRecords />}
      </div>
    </PageTabsContext.Provider>
  )
}
