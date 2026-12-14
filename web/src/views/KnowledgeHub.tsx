// 知识 group：世界知识（资产/漏洞/打法模板）与规则库（范围规则表）同属实例级
// 知识资产——一个回答「能复用什么」，一个回答「这次允许做什么」。合并成两个
// tab 后，侧栏少一格，阅读时两者仍各自整页。容器不重写页面。

import { PageTabsContext } from '@/components/Page'
import { TabBar, type TabItem } from '@/components/TabBar'
import { Knowledge } from './Knowledge'
import { Rules } from './Rules'

export type KnowledgeTab = 'kb' | 'rules'

const KNOWLEDGE_TABS: readonly TabItem<KnowledgeTab>[] = [
  { id: 'kb', label: '世界知识' },
  { id: 'rules', label: '规则库' },
]

export function KnowledgeHub({
  tab,
  onTab,
}: {
  tab: KnowledgeTab
  onTab: (tab: KnowledgeTab) => void
}) {
  return (
    <PageTabsContext.Provider value={<TabBar tabs={KNOWLEDGE_TABS} tab={tab} onTab={onTab} ariaLabel="知识" panelId="knowledge-panel" />}>
      <div id="knowledge-panel" role="tabpanel" aria-labelledby={`knowledge-panel-tab-${tab}`} className="isolate h-full min-h-0 min-w-0 overflow-hidden bg-background">
        {tab === 'kb' ? <Knowledge /> : <Rules />}
      </div>
    </PageTabsContext.Provider>
  )
}
