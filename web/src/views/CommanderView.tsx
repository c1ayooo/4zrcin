// 指挥 group (docs/34 §1.2): 决策 / 待你处理 / 记忆 / 审批记录 share one page. A
// container, not a rewrite: each child keeps its own <Page> header and logic, so
// the group only supplies the quiet tab strip and a stable scroll frame.

import { PageTabsContext } from '@/components/Page'
import { TabBar, type TabItem } from '@/components/TabBar'
import type { AsyncState } from '@/lib/hooks'
import type { BoardResponse, OperatorInbox } from '@/lib/types'
import { ApprovalRecords } from './ApprovalRecords'
import { CommanderInbox } from './CommanderInbox'
import { Decisions } from './Decisions'
import { Memory } from './Memory'

export type CommanderTab = 'decisions' | 'inbox' | 'memory' | 'approvals'

const COMMANDER_TABS: readonly TabItem<CommanderTab>[] = [
  { id: 'decisions', label: '决策' },
  { id: 'inbox', label: '待你处理' },
  { id: 'memory', label: '记忆' },
  { id: 'approvals', label: '审批记录' },
]

export function CommanderView({
  tab,
  onTab,
  board,
  inbox,
  onNavigate,
  onLocateGuardrail,
  onOpenIntent,
  onOpenRun,
  onOpenAuthorization,
  onOpenGoal,
}: {
  tab: CommanderTab
  onTab: (t: CommanderTab) => void
  board?: BoardResponse
  /** The shell's inbox poll: the rail badge, this tab and the access page share
   *  one read, so the page renders it instead of polling a second copy. */
  inbox: AsyncState<OperatorInbox>
  onNavigate: (view: string) => void
  onLocateGuardrail?: (target: { callID: string; sessionID: string }) => void
  onOpenIntent?: (intentID: string) => void
  onOpenRun?: (runID: string) => void
  onOpenAuthorization?: (requestID: string) => void
  onOpenGoal?: (goalID: string) => void
}) {
  return (
    <PageTabsContext.Provider value={<TabBar tabs={COMMANDER_TABS} tab={tab} onTab={onTab} ariaLabel="指挥" panelId="commander-panel" />}>
      <div id="commander-panel" role="tabpanel" aria-labelledby={`commander-panel-tab-${tab}`} className="isolate h-full min-h-0 min-w-0 overflow-hidden bg-background">
        {tab === 'decisions' ? (
          <Decisions board={board} />
        ) : tab === 'inbox' ? (
          <CommanderInbox
            inbox={inbox}
            onNavigate={onNavigate}
            onLocateGuardrail={onLocateGuardrail}
            onOpenIntent={onOpenIntent}
            onOpenRun={onOpenRun}
            onOpenAuthorization={onOpenAuthorization}
            onOpenGoal={onOpenGoal}
          />
        ) : tab === 'memory' ? (
          <Memory />
        ) : (
          <ApprovalRecords />
        )}
      </div>
    </PageTabsContext.Provider>
  )
}
