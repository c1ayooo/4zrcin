// 执行环境 group: 执行器 / 会话 / 终端 / REPL / 工具调用 / 扫描作业 share one
// page. 执行器 is the single machine list (local host, registered executors and
// manually joined nodes such as cyber-audit); the Hub strip sits at its top.
// 工具与命令的目录属于实例，已移到应用目录；这里只留本项目的调用记录。

import { PageTabsContext } from '@/components/Page'
import { TabBar, type TabItem } from '@/components/TabBar'
import { Executors } from './Executors'
import { HubSessions } from './HubSessions'
import { ScanJobs } from './ScanJobs'
import { ReplView, TerminalView } from './Terminal'
import { TunnelView } from './Tunnel'
import { ToolCalls } from './ToolCalls'

export type RuntimeTab = 'sessions' | 'terminal' | 'repl' | 'calls' | 'scans' | 'tunnel' | 'executors'

const RUNTIME_TABS: readonly TabItem<RuntimeTab>[] = [
  { id: 'sessions', label: '会话' },
  { id: 'terminal', label: '终端' },
  { id: 'repl', label: 'REPL' },
  { id: 'calls', label: '工具调用' },
  { id: 'scans', label: '扫描作业' },
  { id: 'tunnel', label: '隧道' },
  { id: 'executors', label: '执行器' },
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
        {tab === 'sessions' ? (
          <HubSessions />
        ) : tab === 'terminal' ? (
          <TerminalView />
        ) : tab === 'repl' ? (
          <ReplView />
        ) : tab === 'scans' ? (
          <ScanJobs />
        ) : tab === 'tunnel' ? (
          <TunnelView />
        ) : tab === 'executors' ? (
          <Executors />
        ) : (
          <ToolCalls />
        )}
      </div>
    </PageTabsContext.Provider>
  )
}
