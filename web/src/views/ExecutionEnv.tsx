// 执行环境 group (docs/34 §1.2): 节点 / 会话 / 终端 / REPL / 工具与能力 / 扫描作业
// share one page. A container, not a rewrite: each child keeps its own <Page>
// header and logic. The 节点 tab carries the Hub strip (HubCard) above the node
// list: the Hub is the host the nodes connect to, so its state and entry sit at
// the top of the same view.

import { PageTabsContext } from '@/components/Page'
import { TabBar, type TabItem } from '@/components/TabBar'
import { HubCard } from './HubCard'
import { HubSessions } from './HubSessions'
import { Nodes } from './Nodes'
import { ScanJobs } from './ScanJobs'
import { ReplView, TerminalView } from './Terminal'
import { Toolbox } from './Toolbox'

export type RuntimeTab = 'nodes' | 'sessions' | 'terminal' | 'repl' | 'toolbox' | 'scans'

const RUNTIME_TABS: readonly TabItem<RuntimeTab>[] = [
  { id: 'nodes', label: '节点' },
  { id: 'sessions', label: '会话' },
  { id: 'terminal', label: '终端' },
  { id: 'repl', label: 'REPL' },
  { id: 'toolbox', label: '工具与能力' },
  { id: 'scans', label: '扫描作业' },
]

export function ExecutionEnv({
  tab,
  onTab,
}: {
  tab: RuntimeTab
  onTab: (tab: RuntimeTab) => void
}) {
  return (
    <PageTabsContext.Provider value={<TabBar tabs={RUNTIME_TABS} tab={tab} onTab={onTab} ariaLabel="执行环境" panelId="runtime-panel" />}>
      <div id="runtime-panel" role="tabpanel" aria-labelledby={`runtime-panel-tab-${tab}`} className="isolate h-full min-h-0 min-w-0 overflow-hidden bg-background">
        {tab === 'nodes' ? (
          <div className="flex h-full min-h-0 min-w-0 flex-col">
            <HubCard />
            <div className="min-h-0 min-w-0 flex-1">
              <Nodes />
            </div>
          </div>
        ) : tab === 'sessions' ? (
          <HubSessions />
        ) : tab === 'terminal' ? (
          <TerminalView />
        ) : tab === 'repl' ? (
          <ReplView />
        ) : tab === 'scans' ? (
          <ScanJobs />
        ) : (
          <Toolbox />
        )}
      </div>
    </PageTabsContext.Provider>
  )
}
