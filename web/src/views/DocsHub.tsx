// 项目文档 group：起点 / 终点 / 内置约束的原文，与授权交接同属「这次engagement
// 的边界」。合并前它们是两个侧栏项，但四份文档和一份待批列表读的是同一批
// 事实，来回切换只是把上下文拆开。容器不重写页面：每个子页保留自己的 <Page>。

import { PageTabsContext } from '@/components/Page'
import { TabBar, type TabItem } from '@/components/TabBar'
import type { AsyncState } from '@/lib/hooks'
import type { OperatorInbox } from '@/lib/types'
import { Access } from './Access'
import { Documents } from './Documents'

export type DocsTab = 'docs' | 'access'

const DOCS_TABS: readonly TabItem<DocsTab>[] = [
  { id: 'docs', label: '文档' },
  { id: 'access', label: '访问与交接' },
]

export function DocsHub({
  tab,
  onTab,
  inbox,
}: {
  tab: DocsTab
  onTab: (tab: DocsTab) => void
  inbox: AsyncState<OperatorInbox>
}) {
  return (
    <PageTabsContext.Provider value={<TabBar tabs={DOCS_TABS} tab={tab} onTab={onTab} ariaLabel="项目文档" panelId="docs-panel" />}>
      <div id="docs-panel" role="tabpanel" aria-labelledby={`docs-panel-tab-${tab}`} className="isolate h-full min-h-0 min-w-0 overflow-hidden bg-background">
        {tab === 'docs' ? <Documents /> : <Access inbox={inbox} />}
      </div>
    </PageTabsContext.Provider>
  )
}
